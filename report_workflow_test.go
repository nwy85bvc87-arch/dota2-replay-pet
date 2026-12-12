package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAnalysisPublishesOnlyAfterAIFinishes(t *testing.T) {
	for _, scenario := range []string{"completed", "failed", "cancelled"} {
		t.Run(scenario, func(t *testing.T) {
			started, release := make(chan struct{}, 1), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				started <- struct{}{}
				select {
				case <-req.Context().Done():
					return
				case <-release:
				}
				if scenario == "failed" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				note := judgment{Text: "可回看这次击杀。", Evidence: []citation{{ID: 1}}}
				response := review{
					Summary: "已确认一次击杀。", Strengths: []judgment{note}, Next: []string{"优先查看进场前的小地图。"},
				}
				for _, weight := range weights {
					response.Sections = append(response.Sections, dimension{intPtr(weight), note})
				}
				content, _ := json.Marshal(response)
				_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(content)}}}})
			}))
			defer model.Close()
			defer unblock()
			s := newServices(t.TempDir())
			s.http.Transport = roundTripper(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
			})
			path := filepath.Join(s.cache, "report.html")
			r := &report{
				ID: "234", Replay: true, Duration: 900, MySlot: intPtr(0),
				Players: []player{{Slot: 0, Team: radiant, HeroCode: "npc_dota_hero_axe"}},
				Events:  []event{{ID: 7, T: 30, Kind: "kill", Actor: "npc_dota_hero_axe"}},
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := s.finishAnalysis(ctx, r, modelConfig{Base: model.URL, Model: "test-model", Key: "dummy-analysis-key"}, path, func(string) {})
				done <- err
			}()
			select {
			case <-started:
			case err := <-done:
				t.Fatalf("analysis ended before model call: %v", err)
			case <-time.After(3 * time.Second):
				t.Fatal("model request did not start")
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("report published while model request is still pending")
			}
			if scenario == "cancelled" {
				cancel()
			}
			unblock()
			var err error
			select {
			case err = <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("analysis did not complete after model response")
			}
			html, readErr := os.ReadFile(path)
			if scenario == "cancelled" {
				if !errors.Is(err, context.Canceled) || !errors.Is(readErr, os.ErrNotExist) {
					t.Fatalf("cancelled analysis published report: %v, %v", err, readErr)
				}
				return
			}
			if err != nil || readErr != nil {
				t.Fatalf("final report missing: %v, %v", err, readErr)
			}
			if scenario == "failed" {
				if r.Review != nil || !strings.Contains(string(html), "认证失败") {
					t.Fatal("final report did not keep the actual AI error")
				}
				return
			}
			if r.Review == nil || !strings.Contains(string(html), `"total":100`) {
				t.Fatal("final report did not contain the completed AI review")
			}
		})
	}
}
