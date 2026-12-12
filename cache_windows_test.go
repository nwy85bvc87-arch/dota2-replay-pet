//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func writeTestFile(t *testing.T, name, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestClearLocalCacheScope(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "DotaReplayAnalyzer")
	cached := []string{
		filepath.Join(root, "1234", "replay.dem.bz2"),
		filepath.Join(root, "1234", "replay-v2.json"),
		filepath.Join(root, "1234", "opendota.json"),
		filepath.Join(root, "1234", "replay-request.json"),
		filepath.Join(root, "1234", "report.html"),
		filepath.Join(root, "art", "hero.png"),
		filepath.Join(root, lastResultName(42)),
	}
	preserved := []string{
		filepath.Join(dir, "exports", "report.html"),
		filepath.Join(dir, "steam", "1234.dem"),
		filepath.Join(root, "notes.txt"),
		filepath.Join(root, "last-result-notes.json"),
	}
	for _, file := range append(cached, preserved...) {
		writeTestFile(t, file, "test data")
	}
	n, err := clearLocalCache(root)
	if err != nil || n != 3 {
		t.Fatalf("cache clear: %d items, %v", n, err)
	}
	for _, file := range cached {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("cached file still exists: %s", file)
		}
	}
	for _, file := range preserved {
		if data, err := os.ReadFile(file); err != nil || string(data) != "test data" {
			t.Errorf("unrelated file changed: %s", file)
		}
	}
	if n, err := clearLocalCache(root); n != 0 || err != nil {
		t.Fatalf("second clear should find no cache: %d %v", n, err)
	}
}

func TestClearLocalCacheWaitsUntilCacheIsIdle(t *testing.T) {
	root := t.TempDir()
	record := filepath.Join(root, "1234", "record.json")
	writeTestFile(t, record, "record")
	first, err := lockApplicationCache(root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := lockApplicationCache(root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if _, err = clearLocalCache(root); issueCode(err) != "busy" {
		t.Fatalf("cleanup while an analysis is running: %v", err)
	}
	if _, err := os.Stat(record); err != nil {
		t.Fatal("busy cleanup removed the cached record")
	}
	_ = first.Close()
	_ = second.Close()
	if n, err := clearLocalCache(root); n != 1 || err != nil {
		t.Fatalf("idle cleanup: %d %v", n, err)
	}
}

func TestSteamReplayDiscoveryUsesTheExactMatch(t *testing.T) {
	host := t.TempDir()
	library := t.TempDir()
	vdf := fmt.Sprintf("\"libraryfolders\"\n{\n    \"1\"\n    {\n       \"path\" %s\n    }\n}", strconv.Quote(library))
	writeTestFile(t, filepath.Join(host, "steamapps", "libraryfolders.vdf"), vdf)
	replays := filepath.Join(library, "steamapps", "common", "dota 2 beta", "game", "dota", "replays")
	writeTestFile(t, filepath.Join(replays, "1234.dem"), "PBDEMS2\x00fixture-replay")
	writeTestFile(t, filepath.Join(replays, "4321.dem"), "incomplete")
	if got := steamReplayInLibraries(1234, steamLibraries(host)); got != filepath.Join(replays, "1234.dem") {
		t.Fatalf("exact replay was not found in the alternate Steam library: %s", got)
	}
	for _, missing := range []uint64{4321, 88} {
		if steamReplayInLibraries(missing, steamLibraries(host)) != "" {
			t.Fatalf("found an incomplete or unrelated Steam replay for %d", missing)
		}
	}
}
