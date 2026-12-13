package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestBexCatalog(t *testing.T) {
	const id, code, name = 150, "npc_dota_hero_bex", "贝格至友"
	if heroIDs[code] != id || heroes[id].Code != code || heroName(id, "英雄 #150") != name {
		t.Fatalf("unexpected catalog entry for %s: %+v", code, heroes[id])
	}
	for key, want := range map[string]string{
		code:                 name,
		"bex_cosmic_horrors": "寰宇魔物",
		"bex_tendril_strike": "触手猛击",
	} {
		if got := labelCode(key); got != want {
			t.Errorf("labelCode(%q) = %q, want %q", key, got, want)
		}
	}
}

func TestBexInReplayPetAndOfflineReport(t *testing.T) {
	const id = 150
	pet := petWindow{heroes: make(map[int]image.Image)}
	icon := pet.minimapHeroIcon(id)
	if icon == nil || icon.Bounds().Size() != image.Pt(32, 32) {
		t.Fatalf("pet card did not load the 32×32 minimap icon: %v", icon)
	}

	s := newServices(t.TempDir())
	s.http.Transport = roundTripper(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("image host unreachable")
	})
	r := &report{ID: "42", Players: []player{{Hero: id, Team: radiant}}}
	path := filepath.Join(s.cache, "report.html")
	if _, err := s.finishAnalysis(t.Context(), r, modelConfig{}, path, func(string) {}); err != nil {
		t.Fatal(err)
	}
	portrait := bundledArtwork(artworkRequest{ID: id, Group: "heroes", Code: "bex"})
	config, err := png.DecodeConfig(bytes.NewReader(portrait))
	if err != nil || config.Width != 128 || config.Height != 72 {
		t.Fatalf("unexpected report portrait: %+v, %v", config, err)
	}
	uri := "data:image/png;base64," + base64.StdEncoding.EncodeToString(portrait)
	html, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if r.HeroImages[id] != uri || !bytes.Contains(html, []byte(uri)) || !bytes.Contains(html, []byte("贝格至友")) {
		t.Fatal("offline report did not embed Bex's name and portrait")
	}
}
