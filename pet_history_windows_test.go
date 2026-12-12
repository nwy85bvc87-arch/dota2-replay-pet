//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func historyTestMatch(t *testing.T) (uint64, uint64, string) {
	t.Helper()
	cache := os.Getenv("DOTA_PET_JOB_CACHE")
	if cache == "" {
		t.Skip("opt-in test uses a real cached match")
	}
	id, err := matchInput(os.Getenv("DOTA_PET_JOB_MATCH"))
	if err != nil {
		t.Fatal(err)
	}
	account, err := accountInput(os.Getenv("DOTA_PET_JOB_ACCOUNT"))
	if err != nil {
		t.Fatal(err)
	}
	return id, account, filepath.Join(cache, strconv.FormatUint(id, 10))
}

func copyCachedAnalysis(t *testing.T, from, to string, include ...string) {
	t.Helper()
	if err := os.MkdirAll(to, 0700); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(from)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range entries {
		name := file.Name()
		if !file.IsDir() && (strings.HasPrefix(name, "score-") || strings.HasPrefix(name, "comments-")) {
			include = append(include, name)
		}
	}
	for _, name := range include {
		if err := copyLiveReplay(filepath.Join(from, name), filepath.Join(to, name)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPetLocalReplayBeforeOpenDota(t *testing.T) {
	id, account, from := historyTestMatch(t)
	service := newServices(t.TempDir())
	engine := petEngine{service: service, provider: blockedPetProvider{t}, timeout: time.Second}
	dir := engine.matchDir(id)
	copyCachedAnalysis(t, from, dir, "replay.dem.bz2")
	var lookups atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lookups.Add(1)
		var parsed replayData
		if r.URL.Path != fmt.Sprintf("/matches/%d", id) ||
			readJSON(replayCacheFile(dir), &parsed) != nil || parsed.Match != id || len(parsed.Players) != 10 {
			t.Error("OpenDota was contacted before the local replay finished parsing")
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	service.dataURL = server.URL
	config := modelConfig{Base: defaultBase, Model: defaultModel}
	result, err := engine.run(t.Context(), id, account, "", config, func(stageProgress) {})
	if err != nil || result == nil || !result.Cached || !completePetResult(result) || lookups.Load() != 1 {
		t.Fatalf("local match with unavailable OpenDota: result %t, lookups %d, error %v", result != nil, lookups.Load(), err)
	}
	var replay replayData
	if err := readJSON(replayCacheFile(dir), &replay); err != nil {
		t.Fatal(err)
	}
	localMeta := &matchDetails{ID: id}
	team, err := selectScoreRoster(localMeta, &replay, account)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := replayRoster(localMeta, &replay, team); err != nil {
		t.Fatalf("the replay alone could not prepare fresh scoring evidence: %v", err)
	}
	var snapshot petResult
	if err := readJSON(filepath.Join(service.cache, lastResultName(account)), &snapshot); err != nil || !completePetResult(&snapshot) {
		t.Fatalf("successful analysis did not persist the last result: %v", err)
	}
	last, err := engine.lastResult(t.Context(), account, modelConfig{})
	if err != nil || !reflect.DeepEqual(last.Score, result.Score) || !reflect.DeepEqual(last.Comments, result.Comments) ||
		!reflect.DeepEqual(last.Names, result.Names) || lookups.Load() != 1 {
		t.Fatalf("saved result did not reopen with its original names, model scores and reviews: %v", err)
	}
	t.Log("Parsed the real local archive before OpenDota, survived HTTP 503, and reopened the original cached result")
}

func TestPetChinaReplayBeforeOpenDota(t *testing.T) {
	id, account, from := historyTestMatch(t)
	var cached matchDetails
	if err := readJSON(filepath.Join(from, "opendota.json"), &cached); err != nil {
		t.Fatal(err)
	}
	origin, _, err := replayOrigins(&cached)
	if err != nil || !isChinaReplayHost(origin) || !isChinaCluster(cached.Cluster) {
		t.Skip("test match needs a known China CDN URL")
	}
	for _, label := range []string{"prior address", "pasted official link"} {
		t.Run(label, func(t *testing.T) {
			service := newServices(t.TempDir())
			engine := petEngine{service: service, provider: blockedPetProvider{t}, timeout: time.Second}
			dir := engine.matchDir(id)
			copyCachedAnalysis(t, from, dir)
			metaPath := filepath.Join(dir, "opendota.json")
			address := origin.String()
			if label == "prior address" {
				// An older metadata cache can contain a Valve URL for a China cluster.
				cached.ReplayURL = strings.Replace(address, "dota2.com.cn", "valve.net", 1)
				if err := saveJSON(metaPath, &cached); err != nil {
					t.Fatal(err)
				}
				address = ""
			}
			var apiCalls, cdnCalls int
			service.http.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
				apiCalls++
				return &http.Response{StatusCode: 521, Body: http.NoBody}, nil
			})
			direct := service.replayHTTP.Transport
			useLive := os.Getenv("DOTA_PET_REAL_CN_CDN") == "1" && label == "prior address"
			service.replayHTTP.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
				cdnCalls++
				if !isChinaReplayHost(req.URL) || req.URL.Path != origin.Path {
					t.Errorf("unexpected China replay request: %s", req.URL)
					return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
				}
				if useLive {
					return direct.RoundTrip(req)
				}
				f, err := os.Open(filepath.Join(from, "replay.dem.bz2"))
				if err != nil {
					return nil, err
				}
				info, err := f.Stat()
				if err != nil {
					f.Close()
					return nil, err
				}
				return &http.Response{StatusCode: http.StatusOK, Body: f, ContentLength: info.Size()}, nil
			})
			result, err := engine.run(t.Context(), id, account, address, modelConfig{Base: defaultBase, Model: defaultModel}, func(stageProgress) {})
			if err != nil || result == nil || !result.Cached || !completePetResult(result) || apiCalls != 0 || cdnCalls == 0 {
				t.Fatalf("China replay first: result %t, OpenDota calls %d, CDN calls %d, error %v", result != nil, apiCalls, cdnCalls, err)
			}
			var replay replayData
			if err := readJSON(replayCacheFile(dir), &replay); err != nil || replay.Match != id || len(replay.Players) != 10 {
				t.Fatalf("downloaded replay was not parsed: %v", err)
			}
			var saved matchDetails
			if err := readJSON(metaPath, &saved); err != nil || saved.ID != id || saved.ReplayURL == "" {
				t.Fatalf("official replay address was not kept for retry: %v", err)
			}
			t.Logf("China CDN first, real network=%t, OpenDota calls=%d, verified replay %d", useLive, apiCalls, replay.Match)
		})
	}
}

func TestPetMatchNumberFallsBackToValve(t *testing.T) {
	id, account, from := historyTestMatch(t)
	var meta matchDetails
	if err := readJSON(filepath.Join(from, "opendota.json"), &meta); err != nil {
		t.Fatal(err)
	}
	china, err := replayURLForMatch(meta.ReplayURL, id)
	if err != nil || !isChinaReplayHost(china) || china.Scheme != "http" || !isChinaCluster(meta.Cluster) {
		t.Skip("test match needs a known HTTP China CDN URL")
	}
	body, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	match, address, err := analysisInput(strconv.FormatUint(id, 10))
	if err != nil || match != id || address != "" {
		t.Fatalf("number-only input did not select the expected match: %v", err)
	}

	service := newServices(t.TempDir())
	engine := petEngine{service: service, provider: blockedPetProvider{t}, timeout: time.Second}
	copyCachedAnalysis(t, from, engine.matchDir(id))
	var attempted []string
	metadataPath := fmt.Sprintf("/api/matches/%d", id)
	service.http.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
		attempted = append(attempted, req.URL.Path)
		if req.Method != http.MethodGet || req.URL.Path != metadataPath {
			t.Errorf("unexpected metadata request: %s", req.URL)
			return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(body)))}, nil
	})
	valve := *china
	valve.Host = fmt.Sprintf("replay%d.valve.net", meta.Cluster)
	valve.RawQuery, valve.ForceQuery = "", false
	direct := service.replayHTTP.Transport
	useLiveValve := os.Getenv("DOTA_PET_REAL_VALVE_CDN") == "1"
	service.replayHTTP.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
		attempted = append(attempted, req.URL.String())
		if isChinaReplayHost(req.URL) {
			return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
		}
		if req.URL.String() != valve.String() {
			t.Errorf("Valve fallback changed the verified replay locator: %s", req.URL)
			return &http.Response{StatusCode: http.StatusBadRequest, Body: http.NoBody}, nil
		}
		if useLiveValve {
			return direct.RoundTrip(req)
		}
		f, err := os.Open(filepath.Join(from, "replay.dem.bz2"))
		if err != nil {
			return nil, err
		}
		info, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, err
		}
		return &http.Response{StatusCode: http.StatusOK, Body: f, ContentLength: info.Size()}, nil
	})
	result, err := engine.run(t.Context(), match, account, address, modelConfig{Base: defaultBase, Model: defaultModel}, func(stageProgress) {})
	if err != nil || result == nil || !result.Cached || !completePetResult(result) {
		t.Fatalf("number-only fallback could not analyze the replay: %v", err)
	}
	secure := *china
	secure.Scheme = "https"
	want := []string{metadataPath, china.String(), secure.String(), valve.String()}
	if !reflect.DeepEqual(attempted, want) {
		t.Fatalf("wrong number-only fallback order: %v", attempted)
	}
	t.Logf("Match-number input fetched only the China locator, tried Valve after CDN 404 (live Valve=%t), and verified replay %d", useLiveValve, id)
}

func TestNativeRecentAndLastResult(t *testing.T) {
	dir := os.Getenv("DOTA_PET_NATIVE")
	if dir == "" {
		t.Skip("opt-in tests require an interactive Windows desktop")
	}
	id, account, from := historyTestMatch(t)
	t.Setenv("LOCALAPPDATA", t.TempDir())
	var match matchDetails
	if err := readJSON(filepath.Join(from, "opendota.json"), &match); err != nil {
		t.Fatal(err)
	}
	want := recentMatch{ID: id, Start: match.Start, RadiantWin: match.RadiantWin}
	for _, row := range match.Players {
		if normalizeAccount(row.Account) == account {
			want.Hero, want.Slot, want.K, want.D, want.A = row.Hero, row.Slot, value(row.K), value(row.D), value(row.A)
			break
		}
	}
	var queries atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != fmt.Sprintf("/players/%d/recentMatches", account) {
			t.Error("recent selection or last result made an unexpected match lookup")
			http.NotFound(w, r)
			return
		}
		queries.Add(1)
		rows := []recentMatch{want, want, {}}
		for i := 1; i <= recentPageSize; i++ {
			rows = append(rows, recentMatch{ID: id + uint64(i), Start: want.Start + int64(i), Hero: want.Hero})
		}
		_ = json.NewEncoder(w).Encode(rows)
	}))
	defer server.Close()
	completed := false
	err := runDesktopPet(func(p *petWindow) {
		p.closePanel()
		p.cfg.Account, p.cfg.AIReady = account, true
		p.cfg.Sound = false
		p.engine.service.dataURL = server.URL
		p.engine.provider = blockedPetProvider{t}
		target := p.engine.matchDir(id)
		copyCachedAnalysis(t, from, target, "opendota.json", filepath.Base(replayCacheFile(target)))

		openMenu := func(action string) {
			t.Helper()
			w32("SendMessageW", p.hwnd, wmRightUp, 0, 0)
			for _, hit := range p.hits {
				if hit.Cmd == action {
					pressNativeHit(p, hit)
					return
				}
			}
			t.Errorf("menu action %q is missing", action)
			w32("DestroyWindow", p.hwnd)
		}
		press := func(id int) {
			w32("SendMessageW", p.panel.hwnd, wmCommand, uintptr(id), p.panel.fields[id])
		}
		step := 0
		deadline := time.Now().Add(15 * time.Second)
		var check func()
		schedule := func() {
			job := p.jobID
			time.AfterFunc(45*time.Millisecond, func() { p.send(petJob{id: job, done: check}) })
		}
		check = func() {
			if time.Now().After(deadline) {
				t.Errorf("recent/history test did not finish at step %d", step)
				w32("DestroyWindow", p.hwnd)
				return
			}
			switch {
			case step == 0 && !p.panelBusy:
				if p.panel.page != "recent" || len(p.panel.recent) != recentPageSize+1 || queries.Load() != 1 {
					t.Error("recent matches did not appear or contain invalid duplicates")
					w32("DestroyWindow", p.hwnd)
					return
				}
				if err := dumpSettingsWindow(p.panel.hwnd, filepath.Join(dir, "recent-matches.png")); err != nil {
					t.Error(err)
				}
				press(btnRecentNext)
				if p.panel.text(btnRecentRowBase) != recentMatchLabel(want) {
					t.Error("the second page did not show the requested match")
				}
				press(btnClose)
				openMenu("last-result")
				step++
			case step == 1 && !p.panelBusy:
				if p.machine.State != revealing || p.result == nil || p.result.Score.Match != id || p.reviewErr != nil ||
					time.Since(p.machine.Start) < revealDuration || p.revealCue != len(revealSoundCues) || queries.Load() != 1 {
					t.Errorf("legacy result did not open directly from cache: %s", p.line.text)
					w32("DestroyWindow", p.hwnd)
					return
				}
				if err := dumpQAImage(&p.surface, filepath.Join(dir, "last-result.png")); err != nil {
					t.Error(err)
				}
				for _, hit := range p.hits {
					if hit.Cmd == "pig" && hit.Slot != p.selected {
						pressNativeHit(p, hit)
						if p.selected != hit.Slot {
							t.Error("opening a different player's cached review did not change the selection")
						}
						break
					}
				}
				for _, hit := range p.hits {
					if hit.Cmd == "replay-reveal" {
						pressNativeHit(p, hit)
						break
					}
				}
				if time.Since(p.machine.Start) > 500*time.Millisecond || p.result.Score.Match != id {
					t.Error("replay did not restart the timeline with the cached result")
				}
				p.toIdle()
				openMenu("recent")
				step++
			case step == 2 && !p.panelBusy:
				press(btnRecentNext)
				press(btnRecentRowBase)
				if p.match != id || p.panel.hwnd != 0 || !p.busy {
					t.Error("selecting the second-page match did not start the same analysis")
					w32("DestroyWindow", p.hwnd)
					return
				}
				step++
			case step == 3 && p.result != nil:
				completed = p.result.Score.Match == id && p.result.Cached && p.reviewErr == nil && queries.Load() == 2
				p.toIdle()
				w32("DestroyWindow", p.hwnd)
				return
			}
			schedule()
		}
		openMenu("recent")
		schedule()
	})
	if err != nil {
		t.Fatal(err)
	}
	if !completed {
		t.Fatal("recent match selection did not reach the expected cached result")
	}
	t.Log("Checked the right-click menu, next page, legacy cached result, reveal replay and selecting a match")
}

func TestPetMatchNumberWithSteamGC(t *testing.T) {
	id, account, from := historyTestMatch(t)
	var meta matchDetails
	if err := readJSON(filepath.Join(from, "opendota.json"), &meta); err != nil {
		t.Fatal(err)
	}
	address, err := replayURLForMatch(meta.ReplayURL, id)
	if err != nil || meta.Cluster == 0 {
		t.Fatal("test needs a previously verified replay locator")
	}
	salt := cdnPath.FindStringSubmatch(address.EscapedPath())[2]
	var openDota, steamGC atomic.Int32
	lookup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case fmt.Sprintf("/matches/%d", id):
			openDota.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		case fmt.Sprintf("/match/%d", id):
			steamGC.Add(1)
			_, _ = fmt.Fprintf(w, `{"match":{"match_id":%q,"cluster":%d,"replay_salt":%s}}`, strconv.FormatUint(id, 10), meta.Cluster, salt)
		default:
			t.Errorf("unexpected lookup %s", req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer lookup.Close()
	base, err := steamGCBase(lookup.URL)
	if err != nil {
		t.Fatal(err)
	}
	service := newServices(t.TempDir())
	service.dataURL = lookup.URL
	service.steamGC = newSteamReplaySource(base, func() (string, error) { return "test-credential", nil })
	useLiveCDN := os.Getenv("DOTA_PET_REAL_VALVE_CDN") == "1"
	if !useLiveCDN {
		service.replayHTTP.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
			if req.URL.EscapedPath() != address.EscapedPath() || !allowedCDN(req.URL) {
				t.Errorf("incorrect replay request %s", req.URL)
			}
			file, err := os.Open(filepath.Join(from, "replay.dem.bz2"))
			if err != nil {
				return nil, err
			}
			info, err := file.Stat()
			if err != nil {
				file.Close()
				return nil, err
			}
			return &http.Response{StatusCode: http.StatusOK, Body: file, ContentLength: info.Size()}, nil
		})
	}
	engine := petEngine{service: service, provider: blockedPetProvider{t}, timeout: time.Second}
	dir := engine.matchDir(id)
	copyCachedAnalysis(t, from, dir)
	result, err := engine.run(t.Context(), id, account, "", modelConfig{Base: defaultBase, Model: defaultModel}, func(stageProgress) {})
	if err != nil || result == nil || !completePetResult(result) || openDota.Load() != 1 || steamGC.Load() != 1 {
		t.Fatalf("match-number recovery: OpenDota=%d GC=%d error=%v", openDota.Load(), steamGC.Load(), err)
	}
	if readJSON(filepath.Join(dir, "opendota.json"), &meta) != nil || meta.ReplayURL == "" {
		t.Fatal("resolved replay address was not cached")
	}
	t.Logf("OpenDota 500, Steam GC test double, official replay parsed (live CDN=%t), cached model result recovered", useLiveCDN)
}
