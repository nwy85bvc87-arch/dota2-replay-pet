package main

import (
	"image"
	"reflect"
	"testing"
	"time"
)

func TestRevealArtworkHasTransparentExterior(t *testing.T) {
	art, err := loadApprovedVisuals()
	if err != nil {
		t.Fatal(err)
	}
	for _, point := range []image.Point{{0, 0}, {100, 35}, {6, 300}, {1078, 575}, {700, 1100}} {
		if alpha := art.plate.RGBAAt(point.X, point.Y).A; alpha != 0 {
			t.Errorf("background or outer border still visible at %v (alpha %d)", point, alpha)
		}
	}
	for _, point := range []image.Point{{540, 45}, {540, 110}, {540, 250}, {540, 540}, {520, 870}} {
		if alpha := art.plate.RGBAAt(point.X, point.Y).A; alpha != 255 {
			t.Errorf("title, dialogue or cabinet artwork missing at %v (alpha %d)", point, alpha)
		}
	}
	if art.button.RGBAAt(0, 0).A != 0 || art.button.RGBAAt(235, 85).A != 0 || art.button.RGBAAt(108, 40).A != 255 {
		t.Error("end button should retain only its own outline and fill")
	}
}

func TestDialogueUsesWholeApprovedEmoji(t *testing.T) {
	glyphs := dialogueGlyphs("赞👍🏽，🐷👩‍💻🇭🇰1️⃣✨")
	var icons []int
	for _, g := range glyphs {
		if g.emoji >= 0 {
			icons = append(icons, g.emoji)
		}
	}
	if !reflect.DeepEqual(icons, []int{emojiThumb, emojiPig, emojiSmile, emojiSmile, emojiSmile, emojiStar}) {
		t.Fatalf("mixed emoji mapping: %v", icons)
	}
	start := time.Unix(100, 0)
	var s speech
	s.say("👍🏽赞", start, 34, true)
	if got := s.visible(start); got != "👍🏽" {
		t.Fatalf("typewriter exposes part of an emoji: %q", got)
	}
	if got := dialoguePrefix("在32:24阵亡", 2); got != "在32:24" {
		t.Fatalf("typewriter exposes part of a game time: %q", got)
	}
	art, err := loadApprovedVisuals()
	if err != nil || len(art.emoji) != 12 || len(art.maid) != 4 || len(art.caught) != 5 {
		t.Fatalf("approved layered art failed to load: %v", err)
	}
	for i, sprite := range art.emoji {
		hasClear := false
		for j := 3; j < len(sprite.Pix); j += 4 {
			if sprite.Pix[j] == 0 {
				hasClear = true
				break
			}
		}
		if !hasClear {
			t.Fatalf("emoji %d has no transparent background", i)
		}
	}
}

func TestRevealNamesKeepVerifiedSlotAndAccount(t *testing.T) {
	score := &scoreTeam{Players: []scoredPlayer{
		{Slot: 3, Hero: 41, Account: 123}, {Slot: 0, Hero: 11, Account: 56},
		{Slot: 4, Hero: 53, Account: 91},
	}}
	parsed := &replayData{Players: []player{
		{Slot: 0, Hero: 11, Account: 56, Nickname: "录像昵称"},
		{Slot: 3, Hero: 41, Account: 88, Nickname: "账号不匹配"},
		{Slot: 4, Hero: 74, Account: 91, Nickname: "英雄不匹配"},
	}}
	meta := &matchDetails{Players: []apiPlayer{
		{Slot: 3, Hero: 41, Account: 123, Nickname: "赛后昵称"},
		{Slot: 0, Hero: 11, Account: 56, Nickname: "备用昵称"},
	}}
	r := petResult{Score: score, Names: replayDisplayNames(score, parsed, meta)}
	if r.displayName(0) != "录像昵称" || r.displayName(3) != "赛后昵称" || r.displayName(4) != "昵称未公开" {
		t.Fatalf("nickname showed a different participant")
	}
}

func TestApprovedClawStopsAtEveryLowestSlot(t *testing.T) {
	r := &scoreTeam{High: 4}
	for i := range 5 {
		r.Players = append(r.Players, scoredPlayer{Slot: i})
	}
	for i := range 5 {
		r.Low = i
		p := newReveal(r)
		x, _, lift := p.ride(liftEnd)
		if p.Low != i || p.High != 4 || roundForTest(x) != approvedSlots[i].x || lift != 1 {
			t.Fatalf("claw and score misaligned at slot %d", i)
		}
	}
}

func roundForTest(n float64) int { return int(n + .5) }
