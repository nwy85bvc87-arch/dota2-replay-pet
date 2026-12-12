package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIdentityUsesPublishedAccount(t *testing.T) {
	account := uint64(123456)
	id, err := accountInput(fmt.Sprint(steamBase + account))
	if err != nil || id != account {
		t.Fatalf("SteamID64 normalization: %d %v", id, err)
	}
	if _, err = accountInput("4294967295"); err == nil {
		t.Fatal("accepted anonymous sentinel")
	}
	m := &matchDetails{Players: []apiPlayer{{Slot: 0, Account: 7, Hero: 2}, {Slot: 129, Account: account, Hero: 16}}}
	r := &replayData{Players: []player{{Slot: 129, Account: steamBase + account, Hero: 16, Team: dire}}}
	slot, _ := matchIdentity(m, r, account)
	if slot == nil || *slot != 129 {
		t.Fatalf("wrong identity: %v", slot)
	}
	if slot, _ := matchIdentity(m, r, 999); slot != nil {
		t.Fatal("unmatched player selected")
	}
	r.Players[0].Hero = 17
	if slot, _ := matchIdentity(m, r, account); slot != nil {
		t.Fatal("conflicting hero selected")
	}
	r.Players[0].Hero = 16
	m.Players[1].Account = 42
	if slot, _ := matchIdentity(m, r, account); slot != nil {
		t.Fatal("conflicting account selected")
	}
	m.Players[1].Account = 0
	if slot, _ := matchIdentity(m, r, account); slot == nil || *slot != 129 {
		t.Fatal("could not confirm account from replay")
	}
}

func TestScoreboardFallbackAndNotFound(t *testing.T) {
	now := time.Unix(1800000000, 0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/matches/8":
			fmt.Fprintf(w, `{"match_id":8,"start_time":%d,"duration":1920,"radiant_win":true,"radiant_score":20,"players":[{"account_id":4,"player_slot":0,"hero_id":2,"kills":4,"assists":9}]}`, now.Add(-30*24*time.Hour).Unix())
		case "/matches/9":
			fmt.Fprintf(w, `{"match_id":9,"start_time":%d,"duration":100,"players":[{"account_id":4,"player_slot":0}]}`, now.Add(-10*time.Minute).Unix())
		case "/players/4/recentMatches":
			fmt.Fprint(w, "[]")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	s := newServices(t.TempDir())
	s.dataURL, s.now = server.URL, func() time.Time { return now }
	if _, err := s.recent(t.Context(), 4); issueCode(err) != "no-public" {
		t.Fatalf("private/unlisted: %v", err)
	}
	if _, err := s.match(t.Context(), 100000000000); issueCode(err) != "not-found" {
		t.Fatalf("missing match: %v", err)
	}
	r, err := s.analyze(t.Context(), 8, 4, func(string) {})
	if err != nil || r.Replay || r.me() == nil || !strings.Contains(r.Notice, "期限") || len(r.Samples) != 0 {
		t.Fatalf("expired replay fallback: %+v %v", r, err)
	}
	r, err = s.analyze(t.Context(), 9, 7, func(string) {})
	if err != nil || r.me() != nil || !strings.Contains(r.Notice, "未就绪") {
		t.Fatalf("new replay fallback: %+v %v", r, err)
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDownloadCancelAndRetry(t *testing.T) {
	requests := 0
	const contents = "PBDEMS2\x00fixture"
	s := newServices(t.TempDir())
	s.replayHTTP.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
		requests++
		if req.URL.Host != "replay123.valve.net" || req.URL.Path != "/570/8_12345.dem.bz2" || req.URL.Scheme != "http" {
			t.Errorf("unexpected replay request %s", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(contents)), ContentLength: int64(len(contents))}, nil
	})
	found := &matchDetails{ID: 8, ReplayURL: "http://replay123.valve.net/570/8_12345.dem.bz2"}
	path := filepath.Join(s.cache, "replay")
	ctx, cancel := context.WithCancel(t.Context())
	err := s.download(ctx, found, path, func(update string) {
		if strings.Contains(update, "正在下载") {
			cancel()
		}
	})
	if err != context.Canceled {
		t.Fatalf("cancel: %v", err)
	}
	files, _ := os.ReadDir(s.cache)
	if len(files) != 0 {
		t.Fatalf("partial downloads left behind: %v", files)
	}
	if err = s.download(t.Context(), found, path, func(string) {}); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil || string(body) != contents || requests != 2 {
		t.Fatalf("retry: %q %v requests=%d", body, err, requests)
	}
}

func TestOfficialReplayURL(t *testing.T) {
	for _, url := range []string{
		"http://replay272.valve.net/570/1234_111.dem.bz2",
		" https://replay413.dota2.com.cn/570/1234_222.dem.bz2 ",
	} {
		if _, err := replayURLForMatch(url, 1234); err != nil {
			t.Errorf("official URL rejected: %v", err)
		}
	}
	for _, url := range []string{
		"http://replay413.dota2.com.cn/570/4321_222.dem.bz2",
		"http://replay413.dota2.com.cn/570/1234_222/other.dem.bz2",
		"http://replay413.dota2.com.cn/570/1234_%32.dem.bz2",
		"https://replay413.dota2.com.cn.example.org/570/1234_222.dem.bz2",
		"https://replay413.dota2.com.cn@other.example/570/1234_222.dem.bz2",
	} {
		if _, err := replayURLForMatch(url, 1234); issueCode(err) != "replay-url" {
			t.Errorf("invalid replay URL accepted: %s", url)
		}
	}
	s := newServices(t.TempDir())
	original, _ := http.NewRequest("GET", "http://replay413.dota2.com.cn/570/1234_222.dem.bz2", nil)
	sameMatch, _ := http.NewRequest("GET", "https://replay414.dota2.com.cn/570/1234_222.dem.bz2", nil)
	otherMatch, _ := http.NewRequest("GET", "https://replay414.dota2.com.cn/570/4321_222.dem.bz2", nil)
	if err := s.replayHTTP.CheckRedirect(sameMatch, []*http.Request{original}); err != nil {
		t.Fatal(err)
	}
	if err := s.replayHTTP.CheckRedirect(otherMatch, []*http.Request{original}); err == nil {
		t.Fatal("redirect accepted a different match")
	}
}

func TestChinaReplayHTTPSFallback(t *testing.T) {
	s := newServices(t.TempDir())
	var attempts []string
	s.replayHTTP.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
		attempts = append(attempts, req.URL.Scheme)
		if req.URL.Host != "replay413.dota2.com.cn" {
			t.Error("download used a different host than the China URL supplied by OpenDota")
		}
		if req.URL.Scheme == "http" {
			return &http.Response{StatusCode: http.StatusUpgradeRequired, Body: http.NoBody}, nil
		}
		const body = "PBDEMS2\x00fixture"
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}, nil
	})
	m := &matchDetails{ID: 1234, ReplayURL: "http://replay413.dota2.com.cn/570/1234_222.dem.bz2"}
	if err := s.download(t.Context(), m, filepath.Join(s.cache, "replay"), func(string) {}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(attempts, ",") != "http,https" {
		t.Fatalf("expected the supplied HTTP URL followed by HTTPS, got %v", attempts)
	}
}

func TestChinaReplayPreferredOverProviderURL(t *testing.T) {
	s := newServices(t.TempDir())
	m := &matchDetails{
		ID: 1234, Cluster: 417, ReplaySalt: 222,
		ReplayURL: "https://replay417.valve.net/570/1234_222.dem.bz2",
	}
	var visited []string
	const contents = "PBDEMS2\x00fixture"
	s.replayHTTP.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
		visited = append(visited, req.URL.String())
		if isChinaReplayHost(req.URL) {
			return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(contents)), ContentLength: int64(len(contents))}, nil
	})
	if err := s.download(t.Context(), m, filepath.Join(s.cache, "replay"), func(string) {}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"http://replay417.dota2.com.cn/570/1234_222.dem.bz2",
		"https://replay417.dota2.com.cn/570/1234_222.dem.bz2",
		m.ReplayURL,
	}
	if strings.Join(visited, ",") != strings.Join(want, ",") {
		t.Fatalf("wrong CDN order or fallback: %v", visited)
	}
	m.ReplaySalt = 223
	first, fallback, err := replayOrigins(m)
	if err != nil || fallback != nil || first.String() != m.ReplayURL {
		t.Fatalf("conflicting salt was used to infer a China CDN URL: %v %v %v", first, fallback, err)
	}
}

func TestAnalysisInputOfficialReplayURL(t *testing.T) {
	const replay = "http://replay417.dota2.com.cn/570/1234_222.dem.bz2"
	for _, input := range []string{"1234", " " + replay + " "} {
		id, address, err := analysisInput(input)
		if err != nil || id != 1234 || (input == "1234" && address != "") || (input != "1234" && address != replay) {
			t.Fatalf("input %q resulted in %d, %q, %v", input, id, address, err)
		}
	}
	for _, input := range []string{
		"http://replay417.dota2.com.cn:8181/570/1234_222.dem.bz2",
		"http://replay417.dota2.com.cn/570/1234_0.dem.bz2",
		replay + "?token=unsupported",
		"http://replay417.dota2.com.cn.example.org/570/1234_222.dem.bz2",
	} {
		if _, _, err := analysisInput(input); issueCode(err) != "input" {
			t.Fatalf("unexpected replay link accepted: %q", input)
		}
	}
}

func TestRecoverReplayAddressFromOpenDota(t *testing.T) {
	now := time.Unix(1800000000, 0)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.Method == http.MethodPost && req.URL.Path == "/request/1234":
			requests.Add(1)
			fmt.Fprint(w, `{"job":{"jobId":"123"}}`)
		case req.Method == http.MethodGet && req.URL.Path == "/matches/1234":
			salt := 0
			if requests.Load() != 0 {
				salt = 55
			}
			fmt.Fprintf(w, `{"match_id":1234,"start_time":%d,"duration":1200,"cluster":413,"replay_salt":%d,"players":[{"account_id":4,"player_slot":0}]}`, now.Add(-24*time.Hour).Unix(), salt)
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()
	s := newServices(t.TempDir())
	s.dataURL, s.now = server.URL, func() time.Time { return now }
	match, err := s.match(t.Context(), 1234)
	if err != nil || match.ReplayURL != "" {
		t.Fatalf("match should initially have no replay address: %v", err)
	}
	match.ReplayURL = "https://example.invalid/570/1234_55.dem.bz2"
	if err := s.recoverReplayAddress(t.Context(), match, s.cache, func(string) {}); err != nil {
		t.Fatal(err)
	}
	const want = "http://replay413.dota2.com.cn/570/1234_55.dem.bz2"
	if match.ReplayURL != want {
		t.Fatalf("got replay URL %q, want %q", match.ReplayURL, want)
	}
	match.ReplayURL = ""
	match.ReplaySalt = 0
	if err := s.recoverReplayAddress(t.Context(), match, s.cache, func(string) {}); issueCode(err) != "replay-metadata" || requests.Load() != 1 {
		t.Fatalf("rapid retry should not re-enqueue the request: %v", err)
	}
}

func TestMissingReplayStatuses(t *testing.T) {
	s := newServices(t.TempDir())
	match := &matchDetails{ID: 1234, Start: s.now().Add(-24 * time.Hour).Unix(), Duration: 1200}
	for status, want := range map[int]string{0: "replay-metadata", http.StatusNotFound: "replay-missing", http.StatusGone: "expired"} {
		if err := s.replayUnavailable(match, status); issueCode(err) != want {
			t.Errorf("CDN status %d: %v", status, err)
		}
	}
}

func TestSavedDeepSeekKeyIsScoped(t *testing.T) {
	const saved = "test-key-for-official-origin"
	for _, base := range []string{defaultBase, "https://API.DEEPSEEK.COM/v1/", "https://api.deepseek.com/v1/chat/completions"} {
		if (modelConfig{Base: base}).withDefaultKey(saved).Key != saved {
			t.Errorf("saved key not applied for %s", base)
		}
	}
	for _, base := range []string{"https://api.deepseek.com.example.org", "http://api.deepseek.com", "https://api.deepseek.com:444", "https://api.deepseek.com/custom", "https://user@api.deepseek.com", "https://127.0.0.1/v1"} {
		if (modelConfig{Base: base}).withDefaultKey(saved).Key != "" {
			t.Errorf("saved key applied to an unrelated endpoint: %s", base)
		}
	}
	if (modelConfig{Base: defaultBase, Key: "manual-override"}).withDefaultKey(saved).Key != "manual-override" {
		t.Fatal("saved key replaced a manually entered key")
	}
}

func TestAIChatAndReviewValidation(t *testing.T) {
	r := &report{Replay: true, Winner: dire, Duration: 900, MySlot: intPtr(128), Players: []player{
		{Slot: 128, Account: 77777, Nickname: "private-player-name", Team: dire, Hero: 16, HeroCode: "npc_dota_hero_sand_king"},
	}, Events: []event{{ID: 700, T: 10, Kind: "kill", Actor: "npc_dota_hero_sand_king", Target: "npc_dota_hero_axe"}}}
	for i := 1; i < 5; i++ {
		e := r.Events[0]
		e.ID, e.T = 700+i, 10+i
		r.Events = append(r.Events, e)
	}
	j := judgment{Text: "基于已观察的击杀记录。", Evidence: []citation{{ID: 1}}}
	mock := review{
		Total:     intPtr(99),
		Summary:   "前期可确认一项击杀。",
		Strengths: []judgment{j}, Next: []string{"先报进场目标。", "推线前检查地图。"},
	}
	for _, max := range weights {
		mock.Sections = append(mock.Sections, dimension{intPtr(max / 2), j})
	}
	mock.Sections[2].Score = intPtr(18)
	mock.Sections[1].Evidence = []citation{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}, {ID: 5}}
	mock.Sections[3].judgment = judgment{Text: "不能作为证据呈现的操作判断"}
	const fakeKey = "example-test-token"
	var repairs, authRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		if req.Header.Get("Authorization") != "Bearer "+fakeKey || req.URL.Path != "/v1/chat/completions" {
			t.Error("missing Bearer authorization or incorrect model path")
		}
		for _, private := range []string{fakeKey, "private-player-name", "77777"} {
			if strings.Contains(string(body), private) {
				t.Errorf("private field in model payload")
			}
		}
		switch {
		case strings.Contains(string(body), `"model":"auth"`):
			authRequests.Add(1)
			w.WriteHeader(401)
		case strings.Contains(string(body), `"model":"limit"`):
			w.WriteHeader(429)
		case strings.Contains(string(body), `"model":"timeout"`):
			w.WriteHeader(504)
		case strings.Contains(string(body), `"model":"missing"`):
			w.WriteHeader(404)
		default:
			result := mock
			if strings.Contains(string(body), `"model":"bad-score"`) {
				result.Sections = append([]dimension(nil), mock.Sections...)
				result.Sections[0].Score = intPtr(51)
			}
			if strings.Contains(string(body), `"model":"bad-citation"`) {
				result.Strengths = []judgment{{Text: j.Text, Evidence: []citation{{ID: 1, T: intPtr(901)}}}}
			}
			if strings.Contains(string(body), `"model":"repair"`) {
				if repairs.Add(1) == 1 {
					result.Strengths = []judgment{{Text: j.Text, Evidence: []citation{{ID: 999}}}}
				} else if !strings.Contains(string(body), "引用了不存在的事件编号") {
					t.Error("retry should pass the validation reason to the model")
				}
			}
			content, _ := json.Marshal(result)
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(content)}}}})
		}
	}))
	defer server.Close()
	cfg := modelConfig{Base: server.URL + "/v1", Model: "good", Key: fakeKey}
	if err := testModel(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	actual, err := generateReview(t.Context(), r, cfg, nil)
	if err != nil || actual.Total == nil || *actual.Total != 50 {
		t.Fatalf("mock coach: %+v %v", actual, err)
	}
	cited := actual.Sections[0].Evidence[0]
	if cited.ID != 700 || cited.T == nil || *cited.T != 10 {
		t.Fatal("report evidence should use the original replay ID and timestamp")
	}
	if len(actual.Sections[1].Evidence) != 5 || actual.Sections[1].Evidence[4].ID != 704 {
		t.Fatal("all verified event citations should be retained")
	}
	if len(actual.Weaknesses) != 0 || !strings.Contains(actual.Sections[3].Text, "证据不足") {
		t.Fatal("uncited content should be marked missing without rejecting valid review data")
	}
	cfg.Model = "repair"
	if fixed, err := generateReview(t.Context(), r, cfg, nil); err != nil || *fixed.Total != 50 || repairs.Load() != 2 {
		t.Fatalf("a single repair should recover from the invalid evidence: %v", err)
	}
	for model, problem := range map[string]string{"auth": "auth", "limit": "rate", "timeout": "timeout", "missing": "model", "bad-score": "response", "bad-citation": "response"} {
		cfg.Model = model
		_, err := generateReview(t.Context(), r, cfg, nil)
		if issueCode(err) != problem {
			t.Errorf("%s: %v", model, err)
		}
	}
	if authRequests.Load() != 1 {
		t.Fatal("authentication failures should not be retried as validation errors")
	}
}
