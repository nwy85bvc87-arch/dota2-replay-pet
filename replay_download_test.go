package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestReplayDownloadAfterInterruptedBody(t *testing.T) {
	const original = "PBDEMS2\x00fixture for the replay download"
	const replacement = "PBDEMS2\x00replacement replay"
	const split = 13
	const etag = `"first-generation"`
	for _, scenario := range []string{"resume", "full response to range", "invalid range", "weak ETag"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			s := newServices(t.TempDir())
			attempt := 0
			full := func(body string) *http.Response {
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body))}
			}
			s.replayHTTP.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
				attempt++
				if req.Header.Get("Accept-Encoding") != "identity" {
					t.Error("replay range must refer to the stored bytes")
				}
				if attempt == 1 {
					resp := full(original[:split])
					resp.ContentLength = int64(len(original))
					tag := etag
					if scenario == "weak ETag" {
						tag = "W/" + tag
					}
					resp.Header.Set("ETag", tag)
					return resp, nil
				}
				rangeHeader := req.Header.Get("Range")
				if scenario == "weak ETag" || attempt == 3 {
					if rangeHeader != "" {
						t.Error("unsafe resume should restart from byte zero")
					}
					return full(replacement), nil
				}
				if rangeHeader != fmt.Sprintf("bytes=%d-", split) || req.Header.Get("If-Range") != etag {
					t.Error("retry did not request the confirmed byte offset and validator")
				}
				if scenario == "full response to range" {
					return full(replacement), nil
				}
				resp := full(original[split:])
				resp.StatusCode = http.StatusPartialContent
				offset := split
				if scenario == "invalid range" {
					offset--
				}
				resp.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, len(original)-1, len(original)))
				resp.Header.Set("ETag", etag)
				return resp, nil
			})
			m := &matchDetails{ID: 8, ReplayURL: "https://replay414.valve.net/570/8_12345.dem.bz2"}
			path := filepath.Join(s.cache, "replay.dem.bz2")
			if err := s.download(t.Context(), m, path, func(string) {}); err != nil {
				t.Fatal(err)
			}
			want, requests := replacement, 2
			if scenario == "resume" {
				want = original
			}
			if scenario == "invalid range" {
				requests = 3
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != want || attempt != requests {
				t.Fatalf("result=%q attempts=%d error=%v", got, attempt, err)
			}
		})
	}
}

func TestReplayDownloadDiskErrorsAreDistinct(t *testing.T) {
	s := newServices(t.TempDir())
	s.replayHTTP.Transport = roundTripper(func(*http.Request) (*http.Response, error) {
		t.Error("should detect unavailable cache directory before connecting")
		return nil, fmt.Errorf("unexpected request")
	})
	m := &matchDetails{ID: 8, ReplayURL: "https://replay414.valve.net/570/8_12345.dem.bz2"}
	err := s.download(t.Context(), m, filepath.Join(s.cache, "missing", "replay.dem.bz2"), func(string) {})
	if issueCode(err) != "disk" {
		t.Fatalf("new cache file: %v", err)
	}
	err = replayDiskError(&os.PathError{Op: "write", Err: syscall.Errno(112)})
	if issueCode(err) != "disk" || !strings.Contains(err.Error(), "空间不足") {
		t.Fatalf("disk-full response: %v", err)
	}
}

func TestReplayStallResumesOrChangesCDN(t *testing.T) {
	const content = "0123456789abcdefghijklmnopqrstuvwxyz"
	const offset = 10
	const tag = `"official-replay"`
	for _, changeCDN := range []bool{false, true} {
		t.Run(fmt.Sprint("fallback=", changeCDN), func(t *testing.T) {
			var primary, fallback atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", tag)
				if strings.HasSuffix(r.Host, ".valve.net") {
					fallback.Add(1)
					if r.Header.Get("Range") != "" {
						t.Error("resumed across different CDN origins")
					}
					_, _ = io.WriteString(w, content)
					return
				}
				attempt := primary.Add(1)
				if attempt == 1 {
					w.Header().Set("Content-Length", fmt.Sprint(len(content)))
					_, _ = io.WriteString(w, content[:offset])
				} else {
					if r.Header.Get("Range") != "bytes=10-" || r.Header.Get("If-Range") != tag {
						t.Error("retry did not reuse the received bytes and ETag")
					}
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, len(content)-1, len(content)))
					w.Header().Set("Content-Length", fmt.Sprint(len(content)-offset))
					w.WriteHeader(http.StatusPartialContent)
					if !changeCDN {
						_, _ = io.WriteString(w, content[offset:])
						return
					}
				}
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			}))
			defer server.Close()
			local, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			s := newServices(t.TempDir())
			s.replayIdle = 100 * time.Millisecond
			s.replayHTTP.Transport = roundTripper(func(r *http.Request) (*http.Response, error) {
				req := r.Clone(r.Context())
				req.Host = r.URL.Host
				req.URL.Scheme, req.URL.Host = local.Scheme, local.Host
				return server.Client().Transport.RoundTrip(req)
			})
			m := &matchDetails{ID: 8, ReplayURL: "https://replay417.dota2.com.cn/570/8_12345.dem.bz2"}
			path := filepath.Join(s.cache, "replay.dem.bz2")
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			if err := s.download(ctx, m, path, func(string) {}); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			wantPrimary, wantFallback := int32(2), int32(0)
			if changeCDN {
				wantPrimary, wantFallback = 3, 1
			}
			if err != nil || string(data) != content || primary.Load() != wantPrimary || fallback.Load() != wantFallback {
				t.Fatalf("body %q, primary %d, fallback %d, error %v", data, primary.Load(), fallback.Load(), err)
			}
		})
	}
}

func TestReplayRetrySelectsUnusedPublicEdge(t *testing.T) {
	known := netip.MustParseAddr("1.1.1.1")
	spare := netip.MustParseAddr("1.0.0.1")
	edges := replayEdges{candidates: []netip.Addr{
		netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.168.1.1"), netip.MustParseAddr("100.64.0.3"),
		netip.MustParseAddr("::ffff:1.1.1.1"), spare,
	}}
	edges.remember(known)
	if ip := edges.next(); ip != spare {
		t.Fatalf("selected %s instead of %s", ip, spare)
	}
	edges.remember(spare)
	if edges.next().IsValid() {
		t.Fatal("used an already attempted or non-public address")
	}
}
