package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dotabuff/manta/dota"
)

const openDotaURL = "https://api.opendota.com/api"
const openDotaEventLobby = 12 // lobby_type_event in OpenDota's lobby_type constants.

type progress func(string)

type issue struct{ Code, Message string }

func (x *issue) Error() string           { return x.Message }
func problem(code, message string) error { return &issue{code, message} }
func issueCode(err error) string {
	var detail *issue
	if errors.As(err, &detail) {
		return detail.Code
	}
	return ""
}

type services struct {
	dataURL    string
	http       *http.Client
	replayHTTP *http.Client
	replayIdle time.Duration
	steamGC    *steamReplaySource
	cache      string
	now        func() time.Time
	localDemo  func(uint64) string
}

func newServices(cache string) *services {
	replayTransport := http.DefaultTransport.(*http.Transport).Clone()
	replayTransport.ResponseHeaderTimeout = 25 * time.Second
	replayTransport.Proxy = func(req *http.Request) (*url.URL, error) {
		if isChinaReplayHost(req.URL) {
			return nil, nil
		}
		return http.ProxyFromEnvironment(req)
	}
	replays := &http.Client{
		Transport: replayTransport,
		CheckRedirect: func(req *http.Request, prev []*http.Request) error {
			if len(prev) >= 4 || !allowedCDN(req.URL) ||
				req.URL.EscapedPath() != prev[0].URL.EscapedPath() ||
				(prev[len(prev)-1].URL.Scheme == "https" && req.URL.Scheme != "https") {
				return errors.New("unexpected replay redirect")
			}
			return nil
		},
	}
	return &services{
		dataURL: openDotaURL, http: &http.Client{Timeout: 25 * time.Second},
		replayHTTP: replays, replayIdle: 15 * time.Second, cache: cache, now: time.Now, localDemo: findSteamReplay,
	}
}

func (s *services) api(ctx context.Context, path string, result any) error {
	return s.callAPI(ctx, http.MethodGet, path, result)
}

func (s *services) callAPI(ctx context.Context, method, path string, result any) error {
	req, err := http.NewRequestWithContext(ctx, method, s.dataURL+path, nil)
	if err != nil {
		return err
	}
	if method == http.MethodGet && strings.HasPrefix(path, "/matches/") {
		req.Header.Set("Cache-Control", "no-cache")
	}
	res, err := s.http.Do(req)
	if err != nil {
		return networkError(ctx, err, "OpenDota")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 200:
	case 404:
		return problem("not-found", "OpenDota 没有找到这条记录。")
	case 401, 403:
		return problem("private", "OpenDota 拒绝访问此记录，战绩可能未公开。")
	case 429:
		return problem("rate", "OpenDota 请求过于频繁，请稍后重试。")
	default:
		return problem("network", fmt.Sprintf("OpenDota 暂时无法返回数据（HTTP %d）。", res.StatusCode))
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, 20<<20)).Decode(result); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return problem("network", "OpenDota 返回的数据无法读取，请重试。")
	}
	return nil
}

func (s *services) recent(ctx context.Context, account uint64) ([]recentMatch, error) {
	var matches []recentMatch
	err := s.api(ctx, fmt.Sprintf("/players/%d/recentMatches", account), &matches)
	if issueCode(err) == "not-found" || (err == nil && len(matches) == 0) {
		return nil, problem("no-public", "OpenDota 没有该账号的近期公开记录。请核对好友码和 Dota 2 的「公开比赛数据」设置。")
	}
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(matches, recentMatch.isEvent), nil
}

func (m recentMatch) isEvent() bool {
	switch dota.DOTA_GameMode(m.GameMode) {
	case dota.DOTA_GameMode_DOTA_GAMEMODE_HW, dota.DOTA_GameMode_DOTA_GAMEMODE_XMAS,
		dota.DOTA_GameMode_DOTA_GAMEMODE_EVENT, dota.DOTA_GameMode_DOTA_GAMEMODE_MUTATION,
		dota.DOTA_GameMode_DOTA_GAMEMODE_BOT_CHALLENGE:
		return true
	}
	return m.LobbyType == openDotaEventLobby
}

func (s *services) match(ctx context.Context, id uint64) (*matchDetails, error) {
	var m matchDetails
	err := s.api(ctx, fmt.Sprintf("/matches/%d", id), &m)
	if issueCode(err) == "not-found" || (err == nil && m.ID == 0) {
		return nil, problem("not-found", "OpenDota 未找到该比赛。比赛编号可能有误，或比赛尚未收录。")
	}
	if err == nil && m.ID != id {
		return nil, problem("network", "数据源返回的比赛编号不一致。")
	}
	if err == nil {
		fillReplayAddress(&m)
	}
	return &m, err
}

func networkError(ctx context.Context, err error, subject string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var netError net.Error
	if errors.As(err, &netError) && netError.Timeout() {
		return problem("timeout", subject+"连接超时，请重试。")
	}
	return problem("network", subject+"网络连接失败，请检查网络后重试。")
}

var cdnHost = regexp.MustCompile("^replay[0-9]+[.](valve[.]net|dota2[.]com[.]cn)$")
var cdnPath = regexp.MustCompile("^/570/([0-9]+)_([0-9]+)[.]dem[.]bz2$")

const chinaReplayDomain = "dota2.com.cn"

func isChinaReplayHost(u *url.URL) bool {
	return strings.HasSuffix(strings.ToLower(u.Hostname()), "."+chinaReplayDomain)
}

func isChinaCluster(cluster uint32) bool {
	return cluster == 413 || cluster == 415 || cluster == 417
}

func allowedCDN(u *url.URL) bool {
	return u.User == nil && (u.Scheme == "https" || u.Scheme == "http") &&
		cdnHost.MatchString(strings.ToLower(u.Host)) && u.Fragment == ""
}

func parseReplayURL(raw string) (*url.URL, uint64, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err == nil && allowedCDN(u) {
		path := cdnPath.FindStringSubmatch(u.EscapedPath())
		if len(path) == 3 {
			id, _ := strconv.ParseUint(path[1], 10, 64)
			salt, saltErr := strconv.ParseUint(path[2], 10, 32)
			if id != 0 && saltErr == nil && salt != 0 && path[1] == strconv.FormatUint(id, 10) {
				return u, id, nil
			}
		}
	}
	return nil, 0, problem("replay-url", "无法确认该链接是官方录像地址。")
}

func replayURLForMatch(raw string, matchID uint64) (*url.URL, error) {
	u, id, err := parseReplayURL(raw)
	if err != nil || id != matchID {
		return nil, problem("replay-url", "无法确认该链接是这场比赛的官方录像地址。")
	}
	return u, nil
}

// For a verified China cluster, try Perfect World first and keep the same
// match, cluster, and salt when attempting Valve as a fallback.
func replayOrigins(m *matchDetails) (first, fallback *url.URL, err error) {
	u, err := replayURLForMatch(m.ReplayURL, m.ID)
	if err != nil {
		return nil, nil, err
	}
	hostPrefix, _, _ := strings.Cut(strings.ToLower(u.Hostname()), ".")
	cluster, clusterErr := strconv.ParseUint(strings.TrimPrefix(hostPrefix, "replay"), 10, 32)
	if clusterErr != nil || !isChinaCluster(uint32(cluster)) || (m.Cluster != 0 && m.Cluster != uint32(cluster)) {
		return u, nil, nil
	}
	path := cdnPath.FindStringSubmatch(u.EscapedPath())
	salt, _ := strconv.ParseUint(path[2], 10, 32)
	if m.ReplaySalt != 0 && m.ReplaySalt != uint32(salt) {
		return u, nil, nil
	}
	alternate := *u
	alternate.RawQuery, alternate.ForceQuery = "", false
	prefix := "replay" + strconv.FormatUint(cluster, 10) + "."
	if isChinaReplayHost(u) {
		alternate.Host = prefix + "valve.net"
		return u, &alternate, nil
	}
	alternate.Scheme = "http"
	alternate.Host = prefix + chinaReplayDomain
	return &alternate, u, nil
}

func fillReplayAddress(m *matchDetails) {
	if _, err := replayURLForMatch(m.ReplayURL, m.ID); err == nil {
		return
	}
	m.ReplayURL = ""
	// The cluster and salt must both come from a trusted match response.
	if m.ID == 0 || m.Cluster == 0 || m.ReplaySalt == 0 {
		return
	}
	domain := "valve.net"
	if isChinaCluster(m.Cluster) {
		domain = chinaReplayDomain
	}
	m.ReplayURL = fmt.Sprintf("http://replay%d.%s/570/%d_%d.dem.bz2", m.Cluster, domain, m.ID, m.ReplaySalt)
}

const steamReplayHint = "如能在 Dota 2 客户端下载该场录像，下载完成后可在本程序点「重试分析」。"

func (s *services) replayUnavailable(m *matchDetails, cdnStatus int) error {
	if m.ReplayState != nil {
		switch *m.ReplayState {
		case 2:
			return problem("expired", "数据源标记录像已过期。")
		case 1:
			return problem("unavailable", "Valve 标记这场比赛未录制录像。")
		}
	}
	if cdnStatus == http.StatusGone {
		return problem("expired", "官方录像服务器已移除该文件（HTTP 410）。 "+steamReplayHint)
	}
	if m.Start != 0 {
		age := s.now().Sub(time.Unix(m.Start+int64(m.Duration), 0))
		if age > 14*24*time.Hour {
			if cdnStatus == http.StatusNotFound {
				return problem("replay-missing", "官方录像服务器找不到该文件（HTTP 404），且已超出常见下载期限。 "+steamReplayHint)
			}
			return problem("replay-metadata", "比赛已超出常见录像下载期限，OpenDota 当前没有提供下载信息。 "+steamReplayHint)
		}
		if age < 2*time.Hour {
			if cdnStatus == http.StatusNotFound {
				return problem("pending", "官方录像服务器暂时找不到该文件（HTTP 404）。录像可能仍未就绪，请稍后重试。")
			}
			return problem("pending", "OpenDota 尚未提供下载信息。录像可能仍未就绪，请稍后重试。 "+steamReplayHint)
		}
	}
	if cdnStatus == http.StatusNotFound {
		return problem("replay-missing", "官方录像服务器找不到该录像（HTTP 404）。 "+steamReplayHint)
	}
	return problem("replay-metadata", "OpenDota 尚未提供本场录像的下载信息。 "+steamReplayHint)
}

func (s *services) recoverReplayAddress(ctx context.Context, m *matchDetails, cache string, update progress) error {
	fillReplayAddress(m)
	if m.ReplayURL != "" {
		return nil
	}
	if m.ReplayState != nil && (*m.ReplayState == 1 || *m.ReplayState == 2) {
		return s.replayUnavailable(m, 0)
	}
	var gcErr error
	if s.steamGC != nil {
		update("正在从 Steam GC 查询这场比赛的录像地址…")
		gcErr = s.steamGC.locate(ctx, m)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if gcErr == nil {
			if m.ReplayURL != "" {
				return nil
			}
			return s.replayUnavailable(m, 0)
		}
	}
	err := s.requestOpenDotaReplay(ctx, m, cache, update)
	if err != nil && gcErr != nil && ctx.Err() == nil && issueCode(err) != "expired" && issueCode(err) != "unavailable" {
		return problem(issueCode(gcErr), gcErr.Error()+" "+err.Error())
	}
	return err
}

func (s *services) requestOpenDotaReplay(ctx context.Context, m *matchDetails, cache string, update progress) error {
	age := s.now().Sub(time.Unix(m.Start+int64(m.Duration), 0))
	if m.Start == 0 || age < 10*time.Minute || age > 14*24*time.Hour || len(m.Players) == 0 {
		return s.replayUnavailable(m, 0)
	}

	requestStamp := filepath.Join(cache, "replay-request.json")
	var lastRequest time.Time
	if readJSON(requestStamp, &lastRequest) == nil && s.now().Sub(lastRequest) < 15*time.Minute {
		return problem("replay-metadata", "OpenDota 暂未返回录像地址，本场近期已请求补查。 "+steamReplayHint)
	}
	// The public parse endpoint costs ten requests. Record the attempt before
	// sending it so a cancellation or timeout does not immediately enqueue it again.
	if err := saveJSON(requestStamp, s.now()); err != nil {
		return s.replayUnavailable(m, 0)
	}
	update("OpenDota 尚无录像地址，正在补查…")
	lookup, cancel := context.WithTimeout(ctx, 32*time.Second)
	defer cancel()
	var response struct{ Job json.RawMessage }
	err := s.callAPI(lookup, http.MethodPost, fmt.Sprintf("/request/%d", m.ID), &response)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) || issueCode(err) == "timeout" {
		return problem("replay-metadata", "OpenDota 尚未提供下载信息，补查连接超时。 "+steamReplayHint)
	}
	if err != nil {
		return problem("replay-metadata", "OpenDota 尚未提供本场录像下载信息。"+err.Error()+" "+steamReplayHint)
	}
	if len(response.Job) == 0 || string(response.Job) == "null" {
		return s.replayUnavailable(m, 0)
	}

	for _, delay := range []time.Duration{0, 4 * time.Second, 8 * time.Second} {
		select {
		case <-lookup.Done():
		case <-time.After(delay):
			latest, err := s.match(lookup, m.ID)
			if err == nil {
				*m = *latest
				if m.ReplayURL != "" {
					return nil
				}
				if m.ReplayState != nil && (*m.ReplayState == 1 || *m.ReplayState == 2) {
					return s.replayUnavailable(m, 0)
				}
			}
		}
		if lookup.Err() != nil {
			break
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return problem("replay-metadata", "已请求 OpenDota 补查录像，暂未返回下载地址。请稍后重试。 "+steamReplayHint)
}

func atomicFile(path string, write func(*os.File) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".dota-part-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = write(f)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func readJSON(path string, dest any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewDecoder(io.LimitReader(f, 80<<20)).Decode(dest)
}

func saveJSON(path string, value any) error {
	return atomicFile(path, func(f *os.File) error { return json.NewEncoder(f).Encode(value) })
}
