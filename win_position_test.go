package main

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"testing"
)

func TestReplayWinProbabilityKeepsValveValues(t *testing.T) {
	parser := &replayParser{}
	parser.recordWinProbability(0, 0)
	parser.recordWinProbability(1, float32(math.NaN()))
	parser.recordWinProbability(2, 1.1)
	parser.recordWinProbability(3, 0.53)
	parser.recordWinProbability(3, 0.54)
	parser.recordWinProbability(7, 0.54)
	parser.recordWinProbability(15, 0.61)
	parser.recordWinProbability(14, 0.58)
	parser.recordWinProbability(45, 0.61)
	want := []winSample{{3, 0.54}, {15, 0.61}, {45, 0.61}}
	if !slices.Equal(parser.out.WinProbability, want) {
		t.Fatalf("unexpected win probability samples: %v", parser.out.WinProbability)
	}
}

func TestWinProbabilityAndPositionInReport(t *testing.T) {
	var m matchDetails
	if err := json.Unmarshal([]byte(`{"match_id":9,"duration":300,"players":[{"account_id":8,"player_slot":4,"hero_id":50,"lane_role":3,"position_est":4}]}`), &m); err != nil {
		t.Fatal(err)
	}
	replay := &replayData{WinProbability: []winSample{{0, 0}, {20, 0.48}, {30, 0.52}, {310, 0.9}}}
	r := assembleReport(&m, replay, 8)
	if r.me() == nil || r.me().Position != "4 号位" {
		t.Fatal("OpenDota POS was not applied to the matched player")
	}
	if want := []winSample{{20, 0.48}, {30, 0.52}}; !slices.Equal(r.WinProbability, want) {
		t.Fatalf("unexpected report win probability samples: %v", r.WinProbability)
	}
	m.Players[0].PositionEstimate = 6
	r = assembleReport(&m, nil, 8)
	if r.me().Position != "劣势路" || len(r.WinProbability) != 0 {
		t.Fatal("missing replay or an out-of-range position should use the existing report fallback")
	}
}

func TestKeepLegacyReplayCacheWithoutOriginalFile(t *testing.T) {
	s := newServices(t.TempDir())
	s.localDemo = func(uint64) string { return "" }
	cache := &replayData{Schema: replaySchema, Match: 9, Players: []player{{Hero: 50}}}
	if err := saveJSON(filepath.Join(s.cache, fmt.Sprintf("replay-v%d.json", replaySchema)), cache); err != nil {
		t.Fatal(err)
	}
	replay, err := s.obtainReplay(t.Context(), &matchDetails{ID: 9}, s.cache, func(string) {})
	if err != nil || replay == nil || replay.Players[0].Hero != 50 || len(replay.WinProbability) != 0 {
		t.Fatalf("the existing result was not reused: %v", err)
	}
}
