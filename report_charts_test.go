package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReportIncludesPerPlayerTimeline(t *testing.T) {
	r := &report{
		Duration: 90,
		Samples: []sample{
			{T: 0, Gold: intPtr(14), NetBySlot: map[int]int{0: 385, 128: 371}, XPBySlot: map[int]int{0: 0, 128: 0}},
			{T: 30, NetBySlot: map[int]int{128: 410}, XPBySlot: map[int]int{128: 112}},
			{T: 100, NetBySlot: map[int]int{0: 1800}},
		},
	}
	path := filepath.Join(t.TempDir(), "report.html")
	if err := writeReport(path, r); err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, script, ok := strings.Cut(string(html), `<script id="report-data" type="application/json">`)
	payload, _, closed := strings.Cut(script, "</script>")
	if !ok || !closed {
		t.Fatal("self-contained report payload is missing")
	}
	var exported struct {
		Samples []sample
	}
	if err := json.Unmarshal([]byte(payload), &exported); err != nil {
		t.Fatal(err)
	}
	if len(exported.Samples) != 2 {
		t.Fatalf("timeline contains samples outside the game duration: %v", exported.Samples)
	}
	if exported.Samples[0].NetBySlot[0] != 385 || value(exported.Samples[0].Gold) != 14 ||
		exported.Samples[1].XPBySlot[128] != 112 {
		t.Fatal("report is missing actual player or team samples")
	}
	startXP, hasStartXP := exported.Samples[0].XPBySlot[0]
	_, hasLaterXP := exported.Samples[1].XPBySlot[0]
	if !hasStartXP || startXP != 0 || hasLaterXP {
		t.Fatal("report did not distinguish zero XP from absent XP")
	}
}
