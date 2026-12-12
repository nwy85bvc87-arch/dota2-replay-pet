package main

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed assets/artwork.zip
var artworkZIP []byte

var artworkArchive = sync.OnceValue(func() *zip.Reader {
	archive, _ := zip.NewReader(bytes.NewReader(artworkZIP), int64(len(artworkZIP)))
	return archive
})

var assetCode = regexp.MustCompile("^[a-z0-9_]+$")

const assetLimit = 240 << 10

type artworkRequest struct {
	ID          int
	Group, Code string
}

func (a artworkRequest) assetPath() string {
	return a.Group + "/" + a.Code + ".png"
}

func bundledArtwork(a artworkRequest) []byte {
	archive := artworkArchive()
	if archive == nil {
		return nil
	}
	f, err := archive.Open(a.assetPath())
	if err != nil {
		return nil
	}
	defer f.Close()
	return readArtwork(f)
}

func (s *services) addArtwork(ctx context.Context, r *report, update progress) {
	update("正在嵌入报告图标…")
	pending := map[artworkRequest]struct{}{}
	r.HeroImages, r.ItemImages, r.ItemLabels = map[int]string{}, map[int]string{}, map[int]string{}
	for _, p := range r.Players {
		code := heroes[p.Hero].Code
		if code == "" {
			code = p.HeroCode
		}
		if code != "" {
			pending[artworkRequest{p.Hero, "heroes", strings.TrimPrefix(code, "npc_dota_hero_")}] = struct{}{}
		}
		for _, id := range p.Items {
			if item, ok := items[id]; ok {
				r.ItemLabels[id] = item.Name
				code := item.Code
				if strings.HasPrefix(code, "recipe_") {
					code = "recipe"
				}
				pending[artworkRequest{id, "items", code}] = struct{}{}
			}
		}
	}
	setArtwork := func(a artworkRequest, data []byte) {
		encoded := "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
		if a.Group == "heroes" {
			r.HeroImages[a.ID] = encoded
		} else {
			r.ItemImages[a.ID] = encoded
		}
	}
	if len(pending) == 0 {
		return
	}

	online, cancel := context.WithTimeout(ctx, 24*time.Second)
	defer cancel()
	cache := filepath.Join(s.cache, "art")
	_ = os.MkdirAll(cache, 0700)
	jobs := make(chan artworkRequest, len(pending))
	for a := range pending {
		if assetCode.MatchString(a.Code) {
			jobs <- a
		}
	}
	close(jobs)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i := 0; i < min(12, len(pending)); i++ {
		wg.Go(func() {
			for a := range jobs {
				if ctx.Err() != nil {
					return
				}
				data := s.reportArtwork(online, cache, a)
				if data != nil {
					mu.Lock()
					setArtwork(a, data)
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
}

func (s *services) reportArtwork(ctx context.Context, cache string, a artworkRequest) []byte {
	path := filepath.Join(cache, a.Group+"-"+a.Code+".png")
	cached, _ := os.ReadFile(path)
	if !validPNG(cached) {
		cached = nil
	}
	if cached != nil {
		if info, err := os.Stat(path); err == nil && s.now().Sub(info.ModTime()) < 24*time.Hour {
			return cached
		}
	}
	if live := getArtwork(ctx, a, s.http); live != nil {
		_ = atomicFile(path, func(f *os.File) error { _, err := f.Write(live); return err })
		return live
	}
	if cached != nil {
		return cached
	}
	return bundledArtwork(a)
}

func getArtwork(ctx context.Context, a artworkRequest, client *http.Client) []byte {
	const cloudflare = "https://cdn.cloudflare.steamstatic.com/apps/dota2/images/"
	const akamai = "https://cdn.akamai.steamstatic.com/apps/dota2/images/"
	suffix := "_lg"
	if a.Group == "heroes" {
		suffix = "_sb"
	}
	for _, address := range []string{
		cloudflare + "dota_react/" + a.assetPath(),
		akamai + "dota_react/" + a.assetPath(),
		cloudflare + a.Group + "/" + a.Code + suffix + ".png",
	} {
		if ctx.Err() != nil {
			return nil
		}
		attempt, cancel := context.WithTimeout(ctx, 15*time.Second)
		data := fetchArtwork(attempt, address, client)
		cancel()
		if data != nil {
			return data
		}
	}
	return nil
}

func fetchArtwork(ctx context.Context, address string, client *http.Client) []byte {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil
	}
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil
	}
	return readArtwork(res.Body)
}

func readArtwork(r io.Reader) []byte {
	data, err := io.ReadAll(io.LimitReader(r, assetLimit+1))
	if err != nil || !validPNG(data) {
		return nil
	}
	return data
}

func validPNG(b []byte) bool {
	if len(b) <= 8 || len(b) > assetLimit {
		return false
	}
	config, err := png.DecodeConfig(bytes.NewReader(b))
	return err == nil && config.Width > 0 && config.Height > 0 && config.Width <= 2048 && config.Height <= 2048
}
