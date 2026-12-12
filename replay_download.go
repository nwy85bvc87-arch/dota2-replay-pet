package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const replayLimit = 450 << 20

var errReplayStalled = errors.New("no replay bytes received before idle deadline")

type replayTransfer struct {
	written, total int64
	tag            string
}

func (t replayTransfer) resumable() bool {
	return t.written > 0 && t.written < t.total && t.tag != ""
}

func (s *services) download(ctx context.Context, m *matchDetails, path string, update progress) error {
	emitPetStage(ctx, downloading, -1)
	if m.ReplayURL == "" {
		return s.replayUnavailable(m, 0)
	}
	origin, fallback, err := replayOrigins(m)
	if err != nil {
		return err
	}
	downloadCtx, cancel := context.WithTimeout(ctx, 12*time.Minute)
	defer cancel()
	transfer := func(target *url.URL) error {
		return atomicFile(path, func(file *os.File) error {
			return s.transferReplay(downloadCtx, m, *target, file, update)
		})
	}
	err = transfer(origin)
	if fallback != nil && downloadCtx.Err() == nil && canRetryReplayOrigin(err) {
		emitPetStage(ctx, downloading, -1)
		update("完美世界录像服务器暂不可用，正在尝试同场录像的 Valve 地址…")
		err = transfer(fallback)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return problem("timeout", "录像下载超时，未收到完整文件。请重试。")
	}
	if err != nil && issueCode(err) == "" {
		return replayDiskError(err)
	}
	return err
}

func canRetryReplayOrigin(err error) bool {
	switch issueCode(err) {
	case "network", "timeout", "replay-stall", "replay-interrupted", "replay-http", "replay-missing", "expired", "pending", "unavailable", "rate":
		return true
	default:
		return false
	}
}

func (s *services) transferReplay(ctx context.Context, m *matchDetails, origin url.URL, file *os.File, update progress) error {
	target := origin
	edges := replayEdges{host: origin.Hostname()}
	var state replayTransfer
	var err error
	update(fmt.Sprintf("正在连接官方录像服务器 %s…", origin.Hostname()))
	retryDelays := []time.Duration{350 * time.Millisecond, time.Second}
	for attempt := 0; ; attempt++ {
		if attempt > 0 {
			action := "重新连接"
			if state.resumable() {
				action = "尝试断点续传"
			} else {
				emitPetStage(ctx, downloading, -1)
			}
			update(fmt.Sprintf("录像下载遇到网络问题，%s（%d/%d）…", action, attempt, len(retryDelays)))
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(retryDelays[attempt-1]):
			}
		}
		res, requestErr := s.requestReplay(ctx, target, state, &edges, attempt > 0)
		if attempt == 0 && origin.Scheme == "http" && ctx.Err() == nil &&
			(requestErr != nil || res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusNotFound ||
				res.StatusCode == http.StatusUpgradeRequired) {
			update("原始录像地址暂不可用，正在尝试同一地址的 HTTPS…")
			secure := origin
			secure.Scheme = "https"
			if secureResponse, secureErr := s.requestReplay(ctx, secure, state, &edges, false); secureErr == nil {
				if secureResponse.StatusCode == http.StatusOK {
					if requestErr == nil {
						res.Body.Close()
					}
					target, res, requestErr = secure, secureResponse, nil
				} else {
					secureResponse.Body.Close()
				}
			}
		}
		if requestErr != nil {
			err = networkError(ctx, requestErr, "Valve 录像服务器")
		} else {
			err = s.receiveReplay(ctx, m, res, file, &state, update)
			res.Body.Close()
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		code := issueCode(err)
		switch code {
		case "network", "timeout", "replay-stall", "replay-interrupted":
			if attempt == len(retryDelays) {
				return problem(code, fmt.Sprintf("%s 已自动重试 %d 次。", err.Error(), attempt))
			}
		default:
			return err
		}
	}
}

func (s *services) requestReplay(ctx context.Context, target url.URL, state replayTransfer, edges *replayEdges, retry bool) (*http.Response, error) {
	attempt, cancel := context.WithCancelCause(ctx)
	req, err := http.NewRequestWithContext(attempt, http.MethodGet, target.String(), nil)
	if err != nil {
		cancel(nil)
		return nil, err
	}
	req.Header.Set("Accept-Encoding", "identity")
	if state.resumable() {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", state.written))
		req.Header.Set("If-Range", state.tag)
	}
	client, req := edges.client(s.replayHTTP, req, retry)
	res, err := client.Do(req)
	if err != nil {
		cancel(nil)
		return nil, err
	}
	res.Body = &replayAttemptBody{ReadCloser: res.Body, cancel: cancel, idle: s.replayIdle}
	return res, nil
}

// The timer runs only while waiting for bytes. Slow disk writes or progress handling cannot trip it.
type replayAttemptBody struct {
	io.ReadCloser
	cancel context.CancelCauseFunc
	idle   time.Duration
}

func (b *replayAttemptBody) Read(p []byte) (int, error) {
	if b.idle <= 0 {
		return b.ReadCloser.Read(p)
	}
	timer := time.AfterFunc(b.idle, func() { b.cancel(errReplayStalled) })
	n, err := b.ReadCloser.Read(p)
	if !timer.Stop() {
		return n, errReplayStalled
	}
	return n, err
}

func (b *replayAttemptBody) Close() error {
	b.cancel(nil)
	return b.ReadCloser.Close()
}

func (s *services) receiveReplay(ctx context.Context, m *matchDetails, res *http.Response, file *os.File, state *replayTransfer, update progress) error {
	expected := res.ContentLength
	switch res.StatusCode {
	case http.StatusOK:
		if expected > replayLimit {
			return problem("download-size", "录像文件超过程序的大小上限。")
		}
		if state.written > 0 {
			if err := file.Truncate(0); err != nil {
				return replayDiskError(err)
			}
			if _, err := file.Seek(0, io.SeekStart); err != nil {
				return replayDiskError(err)
			}
		}
		*state = replayTransfer{total: expected, tag: strongETag(res.Header.Get("ETag"))}
	case http.StatusPartialContent:
		n, valid := state.rangeLength(res.Header.Get("Content-Range"), res.Header.Get("ETag"))
		if !valid || (expected >= 0 && expected != n) {
			state.tag = ""
			return problem("replay-interrupted", "录像服务器返回的续传范围不完整或不匹配。")
		}
		expected = n
	case http.StatusRequestedRangeNotSatisfiable:
		state.tag = ""
		return problem("replay-interrupted", "录像服务器拒绝续传范围。")
	case http.StatusNotFound, http.StatusGone:
		return s.replayUnavailable(m, res.StatusCode)
	case http.StatusTooManyRequests:
		return problem("rate", "Valve 录像服务器限流，请稍后重试。")
	default:
		code := "replay-http"
		if res.StatusCode >= 500 || res.StatusCode == http.StatusRequestTimeout {
			code = "network"
		}
		return problem(code, fmt.Sprintf("Valve 录像服务器返回 HTTP %d，请稍后重试。", res.StatusCode))
	}

	limit := int64(replayLimit) - state.written
	if expected >= 0 {
		limit = min(limit, expected)
	}
	reader := &downloadReader{reader: res.Body, bytes: state.written, total: state.total, update: update, ctx: ctx}
	n, err := io.Copy(replayDiskWriter{file}, io.LimitReader(reader, limit+1))
	state.written += n
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if issueCode(err) == "disk" {
		return err
	}
	if state.written > replayLimit {
		return problem("download-size", "录像文件超过程序的大小上限。")
	}
	if expected >= 0 && n > expected {
		state.tag = ""
		return problem("replay-interrupted", "录像服务器返回的文件长度与响应范围不一致。")
	}
	if errors.Is(err, errReplayStalled) {
		return problem("replay-stall", fmt.Sprintf("录像下载连续 %g 秒未收到新数据。", s.replayIdle.Seconds()))
	}
	if err != nil || (state.total >= 0 && state.written != state.total) || state.written < 8 {
		return problem("replay-interrupted", "录像传输中断，未收到完整文件。")
	}
	if err := file.Sync(); err != nil {
		return replayDiskError(err)
	}
	if state.total > 0 {
		emitPetStage(ctx, downloading, 100)
	}
	return nil
}

var byteRange = regexp.MustCompile("^bytes ([0-9]+)-([0-9]+)/([0-9]+)$")

func (t replayTransfer) rangeLength(header, tag string) (int64, bool) {
	if !t.resumable() || (tag != "" && tag != t.tag) {
		return 0, false
	}
	match := byteRange.FindStringSubmatch(strings.TrimSpace(header))
	if len(match) != 4 {
		return 0, false
	}
	start, err1 := strconv.ParseInt(match[1], 10, 64)
	end, err2 := strconv.ParseInt(match[2], 10, 64)
	total, err3 := strconv.ParseInt(match[3], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || start != t.written || total != t.total || end < start || end >= total {
		return 0, false
	}
	return end - start + 1, true
}

func strongETag(tag string) string {
	if len(tag) >= 2 && tag[0] == '"' && tag[len(tag)-1] == '"' {
		return tag
	}
	return ""
}

type replayDiskWriter struct{ io.Writer }

func (w replayDiskWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return n, replayDiskError(err)
	}
	return n, nil
}

func replayDiskError(err error) error {
	const handleDiskFull = syscall.Errno(39)
	const diskFull = syscall.Errno(112)
	switch {
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, diskFull), errors.Is(err, handleDiskFull):
		return problem("disk", "录像写入失败，本机缓存磁盘空间不足。")
	case errors.Is(err, os.ErrPermission):
		return problem("disk", "录像写入失败，本机缓存目录没有写入权限。")
	default:
		return problem("disk", "无法将录像写入本机缓存。请检查缓存目录是否可写及文件是否被占用。")
	}
}

type downloadReader struct {
	reader       io.Reader
	bytes, total int64
	last         time.Time
	update       progress
	ctx          context.Context
}

func (r *downloadReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.bytes += int64(n)
	if n > 0 && time.Since(r.last) >= 500*time.Millisecond {
		r.last = time.Now()
		if r.total > 0 {
			emitPetStage(r.ctx, downloading, min(100, int(100*r.bytes/r.total)))
			r.update(fmt.Sprintf("正在下载录像 · %.0f%%（%.1f MB）", 100*float64(r.bytes)/float64(r.total), float64(r.bytes)/(1<<20)))
		} else {
			emitPetStage(r.ctx, downloading, -1)
			r.update(fmt.Sprintf("正在下载录像 · %.1f MB", float64(r.bytes)/(1<<20)))
		}
	}
	return n, err
}
