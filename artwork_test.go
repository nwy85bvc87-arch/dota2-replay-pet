package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReportArtworkWithoutImageAccess(t *testing.T) {
	s := newServices(t.TempDir())
	s.http.Transport = roundTripper(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("image host unreachable")
	})
	r := &report{ID: "42", Players: []player{
		{Hero: 14, Team: radiant, Items: []int{1, 116, 119, 221}},
		{Hero: 64, Team: radiant}, {Hero: 23, Team: radiant},
		{Hero: 93, Team: radiant}, {Hero: 35, Team: radiant},
	}}
	path := filepath.Join(s.cache, "report.html")
	if _, err := s.finishAnalysis(t.Context(), r, modelConfig{}, path, func(string) {}); err != nil {
		t.Fatal(err)
	}
	if len(r.HeroImages) != 5 || len(r.ItemImages) != 4 {
		t.Fatalf("offline report has %d hero icons and %d item icons", len(r.HeroImages), len(r.ItemImages))
	}
	html, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, images := range []map[int]string{r.HeroImages, r.ItemImages} {
		for _, src := range images {
			payload, ok := strings.CutPrefix(src, "data:image/png;base64,")
			data, err := base64.StdEncoding.DecodeString(payload)
			if !ok || err != nil || !bytes.Contains(html, []byte(src)) {
				t.Fatal("report does not contain a self-contained image")
			}
			if _, err := png.Decode(bytes.NewReader(data)); err != nil {
				t.Fatalf("report contains an invalid PNG: %v", err)
			}
		}
	}
}

func TestReportArtworkPrefersOnlineMirror(t *testing.T) {
	s := newServices(t.TempDir())
	var fresh bytes.Buffer
	if err := png.Encode(&fresh, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	var hosts []string
	s.http.Transport = roundTripper(func(req *http.Request) (*http.Response, error) {
		hosts = append(hosts, req.URL.Hostname())
		if req.URL.Hostname() == "cdn.cloudflare.steamstatic.com" {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("<html>image unavailable</html>"))}, nil
		}
		if req.URL.Hostname() != "cdn.akamai.steamstatic.com" ||
			req.URL.Path != "/apps/dota2/images/dota_react/heroes/pudge.png" {
			t.Errorf("unexpected image request: %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(fresh.Bytes()))}, nil
	})
	r := &report{Players: []player{{Hero: 14}}}
	s.addArtwork(t.Context(), r, func(string) {})
	if len(hosts) != 2 || r.HeroImages[14] != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(fresh.Bytes()) {
		t.Fatal("report did not use the mirror's online image")
	}
	s.addArtwork(t.Context(), r, func(string) {})
	if len(hosts) != 2 {
		t.Fatal("recent online image was not reused")
	}
}

func TestBundledMinimapHeroes(t *testing.T) {
	for _, hero := range heroes {
		code := strings.TrimPrefix(hero.Code, "npc_dota_hero_")
		data := bundledArtwork(artworkRequest{Group: "minimap", Code: code})
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Errorf("minimap icon %s: %v", code, err)
			continue
		}
		if b := img.Bounds(); b.Dx() != 32 || b.Dy() < 31 || b.Dy() > 32 {
			t.Errorf("minimap icon %s has unexpected size %v", code, b.Size())
		}
	}
}
