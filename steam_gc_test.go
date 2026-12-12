package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRecoverReplayFromSteamGC(t *testing.T) {
	for _, tc := range []struct {
		name, result, code string
		status             int
	}{
		{"valid", `{"match":{"match_id":"42","cluster":151,"replay_salt":3265432111}}`, "", 200},
		{"wrong match", `{"match":{"match_id":"43","cluster":151,"replay_salt":3265432111}}`, "gc-response", 200},
		{"expired", `{"match":{"match_id":"42","replay_state":2}}`, "expired", 200},
		{"not recorded", `{"match":{"match_id":42,"replay_state":1}}`, "unavailable", 200},
		{"missing salt", `{"match":{"match_id":"42","cluster":151}}`, "gc-replay", 200},
		{"authentication", `{"code":"unauthorized"}`, "gc-auth", 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newServices(t.TempDir())
			s.http.Transport = roundTripper(func(*http.Request) (*http.Response, error) {
				t.Error("OpenDota parse request was not needed")
				return nil, fmt.Errorf("unexpected request")
			})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/retriever/match/42" || r.Header.Get("Authorization") != "Bearer test-credential" {
					t.Error("invalid Steam GC match request")
				}
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprint(w, tc.result)
			}))
			defer server.Close()
			base, err := steamGCBase(server.URL + "/retriever/")
			if err != nil {
				t.Fatal(err)
			}
			s.steamGC = newSteamReplaySource(base, func() (string, error) { return "test-credential", nil })
			m := &matchDetails{ID: 42, Players: []apiPlayer{{Account: 123, Hero: 8}}}
			err = s.recoverReplayAddress(t.Context(), m, s.cache, func(string) {})
			if issueCode(err) != tc.code || (tc.code == "" && err != nil) || (tc.code != "" && m.ReplayURL != "") {
				t.Fatalf("unexpected result: %v, URL=%q", err, m.ReplayURL)
			}
			if tc.code == "" && m.ReplayURL != "http://replay151.valve.net/570/42_3265432111.dem.bz2" {
				t.Fatalf("wrong replay address: %q", m.ReplayURL)
			}
			if len(m.Players) != 1 || m.Players[0].Account != 123 {
				t.Fatal("Steam GC lookup replaced existing player data")
			}
		})
	}
}

func TestSteamGCRequiresSecureRemoteAndDisallowsRedirects(t *testing.T) {
	for _, raw := range []string{"http://example.com", "https://key@example.com", "https://example.com?key=bad"} {
		if _, err := steamGCBase(raw); err == nil {
			t.Errorf("accepted invalid endpoint %q", raw)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirected" {
			t.Error("followed an unexpected Steam GC redirect")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, "/redirected", http.StatusFound)
	}))
	defer server.Close()
	base, err := steamGCBase(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	s := newSteamReplaySource(base, func() (string, error) { return "test-credential", nil })
	if err := s.locate(t.Context(), &matchDetails{ID: 8}); issueCode(err) != "gc-unavailable" {
		t.Fatalf("unexpected redirect handling: %v", err)
	}
}
