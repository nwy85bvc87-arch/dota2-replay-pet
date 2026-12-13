package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestRecentFiltersEventGames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/players/42/recentMatches":
			fmt.Fprint(w, `[
				{"match_id":20,"game_mode":19,"lobby_type":0},
				{"match_id":19,"game_mode":22,"lobby_type":7},
				{"match_id":18,"game_mode":26,"lobby_type":0},
				{"match_id":17,"game_mode":23,"lobby_type":0},
				{"match_id":16,"game_mode":15,"lobby_type":12},
				{"match_id":15,"game_mode":18,"lobby_type":0},
				{"match_id":14,"game_mode":24},
				{"match_id":13,"game_mode":7},
				{"match_id":12,"game_mode":9},
				{"match_id":11},
				{"match_id":10,"game_mode":1,"lobby_type":0}
			]`)
		case "/players/43/recentMatches":
			fmt.Fprint(w, `[{"match_id":20,"game_mode":19},{"match_id":18,"lobby_type":12}]`)
		case "/matches/20":
			fmt.Fprint(w, `{"match_id":20,"game_mode":19}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	s := newServices(t.TempDir())
	s.dataURL = server.URL
	matches, err := s.recent(t.Context(), 42)
	if err != nil {
		t.Fatal(err)
	}
	var ids []uint64
	for _, match := range matches {
		ids = append(ids, match.ID)
	}
	if want := []uint64{19, 17, 15, 11, 10}; !slices.Equal(ids, want) {
		t.Fatalf("recent match IDs = %v, want %v", ids, want)
	}
	if matches, err := s.recent(t.Context(), 43); err != nil || len(matches) != 0 {
		t.Fatalf("event-only history = %v, %v; want empty successful response", matches, err)
	}
	if m, err := s.match(t.Context(), 20); err != nil || m.ID != 20 {
		t.Fatalf("direct event match lookup = %v, %v", m, err)
	}
}
