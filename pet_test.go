//go:build windows

package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	// Manta is normally launched as the application's hidden child worker.
	if len(os.Args) == 5 && os.Args[1] == "--parse" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestPetAnimationSequencing(t *testing.T) {
	lib, err := loadPixelLibrary()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var q stageQueue
	q.reset(searching, now)
	for _, s := range []petStage{downloading, downloading, watching, scoring, revealing} {
		q.push(s, now)
	}
	if q.advance(now.Add(100*time.Millisecond), lib) {
		t.Fatal("searching ended before being presented")
	}
	for _, want := range []petStage{downloading, watching, scoring, revealing} {
		shown := now.Add(170 * time.Millisecond)
		q.present(dragging, shown)
		if !q.Presented.IsZero() {
			t.Fatal("a drag frame counted toward the business stage")
		}
		q.present(q.State, shown)
		q.present(q.State, shown.Add(50*time.Millisecond))
		hold := minimumBusinessStage
		if q.advance(shown.Add(hold-time.Millisecond), lib) {
			t.Fatalf("%s ended before its minimum screen time", q.State)
		}
		now = shown.Add(hold)
		if !q.advance(now, lib) || q.State != want {
			t.Fatalf("expected %s, got %s", want, q.State)
		}
	}
	q.reset(failed, now)
	if q.State != failed || len(q.Next) != 0 || !q.Presented.IsZero() {
		t.Fatal("an urgent reset must discard queued stages")
	}
	line := speech{}
	line.say("鲸，来。", now, 48, true)
	if line.visible(now) != "鲸" || line.visible(now.Add(100*time.Millisecond)) != "鲸，" || line.visible(now.Add(time.Second)) != "鲸，来。" {
		t.Fatal("punctuation timing is incorrect")
	}
	if got := lib.frame(sleeping, lib.period(sleeping)); got != lib.tracks[sleeping].LoopFrom {
		t.Fatalf("sleep repeated its entry transition, frame %d", got)
	}
}

func TestPetScorePresentationFields(t *testing.T) {
	raw := "依据 OpenDota `POSITION_EST`: 4，lane_pos 和 FirstTenNet；08:20 的团战贡献，KDA 可核对。"
	want := "依据 OpenDota 推定为 4 号位，分路记录 和 10:00 净资产；08:20 的团战贡献，KDA 可核对。"
	if got := publicScoreText(raw); got != want {
		t.Fatalf("score text = %q, want %q", got, want)
	}
	row := scoredPlayer{Position: 4, PositionSource: "OpenDota position_est"}
	if got := publicRoleSource(row); got != "OpenDota 推定为 4 号位" {
		t.Fatalf("position source = %q", got)
	}
	if row.PositionSource != "OpenDota position_est" || row.Position != 4 {
		t.Fatal("display formatting rewrote the source data")
	}
	if got := publicRoleSource(scoredPlayer{PositionSource: "unexpected_internal_field"}); got != "职责依据未记录" {
		t.Fatalf("unknown source leaked: %q", got)
	}
}

func TestPetSoundAssets(t *testing.T) {
	names := []string{"talk"}
	for i, cue := range revealSoundCues {
		names = append(names, cue.name)
		if i > 0 && cue.at <= revealSoundCues[i-1].at {
			t.Fatalf("sound cue %s is out of order", cue.name)
		}
	}
	for i, name := range names {
		data, err := petAssets.ReadFile("assets/pet/audio-v2/" + name + ".wav")
		if err != nil || len(data) <= 44 || string(data[:4]) != "RIFF" || string(data[36:40]) != "data" ||
			binary.LittleEndian.Uint16(data[20:]) != 1 || binary.LittleEndian.Uint16(data[34:]) != 16 ||
			binary.LittleEndian.Uint32(data[40:]) != uint32(len(data)-44) {
			t.Fatalf("%s is missing or does not use the Windows playback PCM format", name)
		}
		channels := binary.LittleEndian.Uint16(data[22:])
		rate := binary.LittleEndian.Uint32(data[24:])
		if channels < 1 || channels > 2 || (rate != 32000 && rate != 48000) {
			t.Fatalf("%s has an unsupported channel count or sample rate", name)
		}
		length := time.Duration(len(data)-44) * time.Second / (2 * time.Duration(channels) * time.Duration(rate))
		if i > 0 && i < len(revealSoundCues) && revealSoundCues[i-1].at+length > revealSoundCues[i].at {
			t.Errorf("%s would be cut off by the next cue", name)
		}
		if name == "awards-roll" && revealSoundCues[i-1].at+length != grabEnd {
			t.Error("the award drum must finish at the grab")
		}
	}
}

func TestPetScoreAndReviews(t *testing.T) {
	r := &scoreTeam{Version: scoringVersion, Parser: replaySchema, Match: 42, Team: dire, Duration: 1000}
	var payload []map[string]any
	for i := 0; i < 5; i++ {
		r.Players = append(r.Players, scoredPlayer{Slot: 128 + i, Hero: 5 + i, K: i, A: 4, D: 2, Events: []scoreEvent{{ID: i + 1, T: 237, Fact: "击杀"}}})
		payload = append(payload, map[string]any{"slot": 128 + i, "scores": []int{10, 12, 20, 8, 9}})
	}
	raw, _ := json.Marshal(map[string]any{"players": payload})
	if err := applyModelScores(r, string(raw)); err != nil {
		t.Fatal(err)
	}
	if !r.valid(42, dire) || r.High != 132 || r.Low != 128 {
		t.Fatalf("score rank mismatch: high=%d low=%d", r.High, r.Low)
	}
	for idx, p := range r.Players {
		if p.Slot != 128+idx || p.Total != 59 {
			t.Fatal("display order or total mutated")
		}
	}
	plan := newReveal(r)
	if plan.Low != 0 || plan.High != 4 || plan.clawX(hoverEnd) != pigCenter(0) {
		t.Fatal("reveal is not bound to the true result")
	}
	var list []petComment
	for _, p := range r.Players {
		list = append(list, petComment{Slot: p.Slot, Text: strings.Repeat("这波击杀，本鲸看到了。", 13), Expression: "snicker"})
	}
	if err := validatePetComments(r, list); err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{reviewMinRunes - 1, reviewMinRunes, reviewMaxRunes, reviewMaxRunes + 1} {
		list[0].Text = strings.Repeat("鲸", n)
		withinLimit := n >= reviewMinRunes && n <= reviewMaxRunes
		if err := validatePetComments(r, list); (err == nil) != withinLimit {
			t.Errorf("unexpected validation for %d characters: %v", n, err)
		}
	}
	list[0].Text = strings.Repeat("鲸", reviewMinRunes) + "本鲸看到一个暴走。"
	if issueCode(validatePetComments(r, list)) != "review-accolade" {
		t.Fatal("unsupported rampage was accepted")
	}
	r.Players[0].Events = append(r.Players[0].Events, scoreEvent{ID: 9, T: 450, Fact: "录像暴走", Priority: 5})
	if err := validatePetComments(r, list); err != nil {
		t.Fatalf("recorded feat should not require a citation ID: %v", err)
	}
	list[0].Text = strings.Repeat("鲸", reviewMinRunes) + "录像依据"
	if issueCode(validatePetComments(r, list)) != "review-format" {
		t.Fatal("review displayed evidence footer")
	}
	list[0].Text = strings.Repeat("鲸", reviewMinRunes)
	for _, selection := range []reviewExpression{"", "Praise", "joyful"} {
		list[0].Expression = selection
		if issueCode(validatePetComments(r, list)) != "review-expression" {
			t.Errorf("invalid expression %q was accepted", selection)
		}
	}
	payload[1]["scores"] = []int{21, 12, 20, 8, 9}
	raw, _ = json.Marshal(map[string]any{"players": payload})
	if applyModelScores(r, string(raw)) == nil {
		t.Fatal("out of range scores accepted")
	}
}

func TestReviewExpressionBandsAndClock(t *testing.T) {
	moment := scoreEvent{T: 1944, Fact: "死亡"}
	feat := scoreEvent{T: 2001, Fact: "录像超神", Priority: 5}
	p := scoredPlayer{Slot: 2, Events: []scoreEvent{moment}}
	text := strings.Repeat("鲸", reviewMinRunes) + "你在32:24阵亡。"
	for _, tc := range []struct {
		score int
		feat  bool
		mood  reviewExpression
		valid bool
	}{
		{59, false, "rice", true}, {59, false, "calm", false},
		{60, false, "calm", true}, {69, false, "praise", false},
		{70, false, "praise", true}, {70, false, "starstruck", false},
		{84, true, "starstruck", false}, {85, false, "starstruck", false},
		{85, false, "smile", true}, {85, true, "starstruck", true},
	} {
		p.Total, p.Events = tc.score, []scoreEvent{moment}
		if tc.feat {
			p.Events = append(p.Events, feat)
		}
		comment := petComment{Slot: p.Slot, Text: text, Expression: tc.mood}
		if err := validatePetComment(&p, 2050, &comment); (err == nil) != tc.valid {
			t.Errorf("score %d, feat %t, expression %s: %v", tc.score, tc.feat, tc.mood, err)
		}
	}
	p.Total = 65
	for _, tc := range []struct {
		phrase, code string
	}{
		{"你在32：24阵亡。", ""},
		{"你在32:25阵亡。", "review-time"},
		{"你在33:21阵亡。", "review-time"},
		{"你在32:60阵亡。", "review-number"},
		{"你在三十二分二十四秒阵亡。", "review-time"},
		{"你在九分半就阵亡。", "review-time"},
		{"你在三比零五放了眼。", "review-time"},
		{"你在32:24阵亡了1次。", "review-number"},
		{"人类你在32:24阵亡。", "review-address"},
	} {
		comment := petComment{Slot: p.Slot, Text: strings.Repeat("鲸", reviewMinRunes) + tc.phrase, Expression: "calm"}
		if code := issueCode(validatePetComment(&p, 1999, &comment)); code != tc.code {
			t.Errorf("%q: got %q, want %q", tc.phrase, code, tc.code)
		}
	}
	p.Total = 70
	comment := petComment{Slot: p.Slot, Text: text + "本鲸给你鼓两下掌。", Expression: "praise"}
	if issueCode(validatePetComment(&p, 2050, &comment)) != "review-gesture" {
		t.Error("double thumbs-up accepted an explicit applause cue")
	}
	comment.Expression = "smile"
	if err := validatePetComment(&p, 2050, &comment); err != nil {
		t.Errorf("applause rejected its own cue: %v", err)
	}
}

type blockedPetProvider struct{ t *testing.T }

func (p blockedPetProvider) Test(context.Context, modelConfig) error {
	p.t.Fatal("tested model on cache hit")
	return nil
}
func (p blockedPetProvider) Score(context.Context, modelConfig, *scoreTeam, *report) error {
	p.t.Fatal("scored on cache hit")
	return nil
}
func (p blockedPetProvider) Review(context.Context, modelConfig, *scoreTeam) ([]petComment, error) {
	p.t.Fatal("requested review on cache hit")
	return nil, nil
}

func TestPetLive(t *testing.T) {
	id, _ := strconv.ParseUint(os.Getenv("DOTA_PET_LIVE_MATCH"), 10, 64)
	if id == 0 {
		t.Skip("opt-in real Valve/OpenDota and DeepSeek processing")
	}
	account, err := accountInput(os.Getenv("DOTA_PET_LIVE_ACCOUNT"))
	if err != nil {
		t.Fatal(err)
	}
	key, err := petLoadKey(defaultBase)
	if err != nil || key == "" {
		t.Fatal("no previously authorized Windows DeepSeek credential available")
	}
	cache := os.Getenv("DOTA_PET_LIVE_CACHE")
	if cache == "" {
		cache = t.TempDir()
	}
	if source := os.Getenv("DOTA_PET_LIVE_LOCAL"); source != "" {
		dir := filepath.Join(cache, strconv.FormatUint(id, 10))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := copyLiveReplay(source, filepath.Join(dir, "replay.dem.bz2")); err != nil {
			t.Fatal(err)
		}
	}
	e := petEngine{service: newServices(cache), provider: compatibleProvider{}, timeout: 110 * time.Second}
	c := modelConfig{Base: defaultBase, Model: defaultModel, Key: key}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	var phases []petStage
	record := func(p stageProgress) {
		if len(phases) == 0 || phases[len(phases)-1] != p.State {
			phases = append(phases, p.State)
			t.Logf("%+v", p)
		}
	}
	result, err := e.run(ctx, id, account, "", c, record)
	if err != nil {
		t.Fatalf("real analysis (retained scores: %t): %v", result != nil, err)
	}
	if !result.Score.valid(id, result.Score.Team) || len(result.Comments) != 5 {
		t.Fatal("invalid five-player scoring or reviews")
	}
	var parsed replayData
	if err := readJSON(filepath.Join(e.matchDir(id), fmt.Sprintf("replay-v%d.json", replaySchema)), &parsed); err != nil {
		t.Fatal(err)
	}
	t.Logf("match %d: %s, %d players, %d events, %d slots with lane samples, high/low found", id, teamName(result.Score.Team), len(result.Score.Players), len(parsed.Events), len(parsed.LanePositions))
	if output := os.Getenv("DOTA_PET_LIVE_OUTPUT"); output != "" {
		if err := saveJSON(output, result); err != nil {
			t.Fatal(err)
		}
	}
	e.provider = blockedPetProvider{t}
	if second, err := e.run(ctx, id, account, "", c, record); err != nil || !second.Cached {
		t.Fatalf("repeat did not hit all caches: %v", err)
	}
	if _, err := e.run(ctx, id, maxAccount, "", c, record); issueCode(err) != "identity" {
		t.Fatalf("wrong account should fail before model scoring, got %v", err)
	}
	invalid := c
	invalid.Key = "invalid-test-credential"
	if err := testModel(ctx, invalid); issueCode(err) != "auth" {
		t.Fatalf("invalid key did not give the expected authentication error: %v", err)
	}
}

func copyLiveReplay(from, to string) error {
	if _, err := os.Stat(to); err == nil {
		return nil
	}
	f, err := os.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	return atomicFile(to, func(dest *os.File) error { _, err := io.Copy(dest, f); return err })
}
