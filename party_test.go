package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPartyFilePreservesEdits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Licenses", partyFileName)
	ids, err := readPartyFile(path)
	if err != nil || len(ids) != 0 {
		t.Fatalf("unable to initialize an empty list: %v", err)
	}
	edit := []byte("\xef\xbb\xbf17\r\n\r\n17\r\n900\r\n")
	if err := os.WriteFile(path, edit, 0600); err != nil {
		t.Fatal(err)
	}
	ids, err = readPartyFile(path)
	if err != nil || !slices.Equal(ids, []uint64{17, 900}) {
		t.Fatalf("saved IDs were not read correctly: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !slices.Equal(edit, got) {
		t.Fatal("reading overwrote user edits")
	}
	ids, err = parsePartyIDs([]byte{0xff, 0xfe, '4', 0, '\r', 0, '\n', 0})
	if err != nil || !slices.Equal(ids, []uint64{4}) {
		t.Fatalf("UTF-16 file was not accepted: %v", err)
	}
	if _, err := parsePartyIDs([]byte("17\nabc")); err == nil || !strings.Contains(err.Error(), "第 2 行") {
		t.Fatal("invalid line lacked a useful error")
	}
}

func TestPartyMatchesOnlyConfirmedIdentity(t *testing.T) {
	match := &matchDetails{Players: []apiPlayer{{Slot: 0, Account: 17, Hero: 2}, {Slot: 128, Hero: 50}, {Slot: 129, Account: 5, Hero: 1}}}
	replay := &replayData{Players: []player{{Slot: 0, Team: radiant, Account: steamBase + 17, Hero: 2}, {Slot: 128, Team: dire, Account: 31, Hero: 50}, {Slot: 129, Team: dire, Account: 75, Hero: 1}}}
	r := assembleReport(match, replay, 0)
	got := partySlots(match, replay, r, []uint64{17, 17, 31, 5, 75, 99})
	if !slices.Equal(got, []int{0, 128}) {
		t.Fatalf("unexpected confirmed party slots: %v", got)
	}
}

func TestPartyReviewScoresAllPlayersThenRetriesOnlyDetails(t *testing.T) {
	r := &report{Replay: true, Duration: 120, Party: &partyReview{Slots: []int{0, 2, 128}},
		Players: []player{
			{Slot: 0, Team: radiant, Hero: 1, HeroCode: "npc_dota_hero_antimage", Nickname: "private-test-name"},
			{Slot: 2, Team: radiant, Hero: 2, HeroCode: "npc_dota_hero_axe"},
			{Slot: 128, Team: dire, Hero: 50, HeroCode: "npc_dota_hero_dazzle"},
		},
		Events: []event{
			{ID: 11, T: 20, Kind: "kill", Actor: "npc_dota_hero_antimage"},
			{ID: 12, T: 40, Kind: "skill", Actor: "npc_dota_hero_axe"},
			{ID: 13, T: 60, Kind: "skill", Actor: "npc_dota_hero_dazzle"},
		}}
	var scoreCalls, detailCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var in struct {
			Messages []struct{ Content string }
		}
		if err := json.NewDecoder(req.Body).Decode(&in); err != nil || len(in.Messages) != 2 {
			t.Error("bad AI request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if strings.Contains(in.Messages[1].Content, "private-test-name") || strings.Contains(in.Messages[1].Content, "Account") {
			t.Error("AI input included player identity information")
		}
		var payload struct {
			Players           []partyEvidence
			HighSlot, LowSlot int
		}
		if err := json.Unmarshal([]byte(in.Messages[1].Content), &payload); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var answer any
		if strings.Contains(in.Messages[0].Content, "第一阶段") {
			if len(payload.Players) != 3 {
				t.Error("scoring omitted a participant")
			}
			if scoreCalls.Add(1) == 1 {
				answer = map[string]any{"players": []any{}}
			} else {
				answer = map[string]any{"players": []partyScore{
					{Slot: 0, Total: 99, Scores: []int{5, 5, 5, 5, 5}},
					{Slot: 128, Total: 0, Scores: []int{18, 18, 31, 9, 13}},
					{Slot: 2, Scores: []int{11, 11, 20, 5, 10}},
				}}
			}
		} else {
			if !strings.Contains(in.Messages[0].Content, "吹捧") || !strings.Contains(in.Messages[0].Content, "毒舌") {
				t.Error("the two critiques lost their specified tone")
			}
			if len(payload.Players) != 2 || payload.HighSlot != 128 || payload.LowSlot != 0 {
				t.Error("the second pass had the wrong players")
			}
			if detailCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			var result []partyDetail
			for _, entry := range payload.Players {
				if len(entry.Events) != 1 || !entry.Events[0].Personal || entry.Events[0].ID != 1 {
					t.Error("detailed review was given unrelated or nonlocal event references")
				}
				for _, e := range entry.Events {
					if e.Personal {
						result = append(result, partyDetail{Slot: entry.Slot, Summary: "本局复盘。", Next: []string{"回看这次交战。"},
							Moments: []judgment{{Text: "这次操作值得反复看。", Evidence: []citation{{ID: e.ID}}}}})
						break
					}
				}
			}
			answer = map[string]any{"players": result}
		}
		content, _ := json.Marshal(answer)
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(content)}}}})
	}))
	defer server.Close()
	config := modelConfig{Base: server.URL, Model: "test-model", Key: "mock-auth-for-groups"}
	update := func(string) {}
	err := applyCoaching(t.Context(), r, config, update)
	if issueCode(err) != "auth" || len(r.Party.Scores) != 3 || len(r.Party.Details) != 0 {
		t.Fatalf("scoring results were not preserved after detail error: %v", err)
	}
	if err := applyCoaching(t.Context(), r, config, update); err != nil {
		t.Fatal(err)
	}
	if scoreCalls.Load() != 2 || detailCalls.Load() != 2 {
		t.Fatalf("unexpected call counts %d, %d", scoreCalls.Load(), detailCalls.Load())
	}
	if r.Party.Scores[0].Total != 89 || r.Party.Scores[2].Total != 25 || len(r.Party.Details) != 2 {
		t.Fatal("rank did not use locally calculated totals")
	}
	for i, id := range []int{13, 11} {
		if got := r.Party.Details[i].Moments[0].Evidence[0]; got.ID != id || got.T == nil {
			t.Fatalf("invalid evidence in detail %d: %v", i, got)
		}
	}
}

func TestPartyRankingKeepsTwoPlayersInAFullTie(t *testing.T) {
	text := fmt.Sprintf(`{"players":[{"slot":%d,"scores":[1,1,1,1,1]},{"slot":%d,"scores":[1,1,1,1,1]}]}`, 128, 0)
	ranked, err := parsePartyScores(text, []int{0, 128})
	if err != nil || ranked[0].Slot != 0 || ranked[1].Slot != 128 {
		t.Fatalf("ties were not deterministic: %v / %v", ranked, err)
	}
}
