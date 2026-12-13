package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const petVersion = "3.0.2"
const parserVersion = "Manta v1.5.2"

// Public is also the default for builds made directly with go build.
// Only the local preview build opts into the previous on-machine profile.
var petEdition = "public"

func petProfileName() string {
	if petEdition == "preview" {
		return "DotaReplayPet3"
	}
	return "DotaReplayPet3Public"
}

type petConfig struct {
	Account, PendingMatch  uint64
	AIReady                bool
	Base, Model            string
	ReplayGCURL            string `json:",omitempty"`
	TimeoutSeconds         int
	Scale                  int
	Top                    bool
	LetterMS, SleepSeconds int
	Sound                  bool
	Volume                 int
	HasPosition            bool
	X, Y                   int
}

func defaultPetConfig() petConfig {
	return petConfig{Base: defaultBase, Model: defaultModel, TimeoutSeconds: 110, Scale: 3, Top: true, LetterMS: 48, SleepSeconds: 180, Volume: 28}
}

func loadPetConfig(path string) petConfig {
	c := defaultPetConfig()
	if readJSON(path, &c) != nil {
		return defaultPetConfig()
	}
	c.Account = normalizeAccount(c.Account)
	c.Scale = min(6, max(2, c.Scale))
	c.LetterMS = min(180, max(10, c.LetterMS))
	c.SleepSeconds = min(7200, max(15, c.SleepSeconds))
	c.TimeoutSeconds = min(300, max(10, c.TimeoutSeconds))
	c.Volume = min(100, max(0, c.Volume))
	return c
}

func petDataDir() (string, error) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		var err error
		base, err = os.UserConfigDir()
		if err != nil {
			return "", err
		}
	}
	dir := filepath.Join(base, petProfileName())
	return dir, os.MkdirAll(dir, 0700)
}

func petKeyTarget(base string) string {
	hash := sha256.Sum256([]byte(strings.TrimRight(strings.TrimSpace(base), "/")))
	return fmt.Sprintf("%s/model/%x", petProfileName(), hash[:12])
}

func replayGCKeyTarget(base string) string {
	hash := sha256.Sum256([]byte(base))
	return fmt.Sprintf("%s/replay-gc/%x", petProfileName(), hash[:12])
}

func petLoadKey(base string) (string, error) {
	return readPetModelKey(base, readCredential)
}

func readPetModelKey(base string, read func(string) (string, error)) (string, error) {
	key, err := read(petKeyTarget(base))
	if key != "" || err != nil || petEdition != "preview" || !isDeepSeekBase(base) {
		return key, err
	}
	key, _, err = loadDeepSeekKey(read)
	return key, err
}

func cacheSize(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.Type()&os.ModeSymlink != 0 || entry.IsDir() {
			return nil
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

type petLog struct {
	dir   string
	guard sync.Mutex
}

// Diagnostics only record fixed stage/status codes. No request, deck, or user data.
func (l *petLog) write(label string, code string) {
	if !safeLogTag(label) || !safeLogTag(code) {
		return
	}
	l.guard.Lock()
	defer l.guard.Unlock()
	_ = os.MkdirAll(l.dir, 0700)
	path := filepath.Join(l.dir, "diagnostic.log")
	if info, err := os.Stat(path); err == nil && info.Size() > 256<<10 {
		_ = os.Remove(filepath.Join(l.dir, "diagnostic.previous.log"))
		_ = os.Rename(path, filepath.Join(l.dir, "diagnostic.previous.log"))
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = fmt.Fprintf(f, "%s %s %s\n", time.Now().UTC().Format(time.RFC3339), label, code)
}

func safeLogTag(s string) bool {
	if len(s) > 40 {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && r != '-' {
			return false
		}
	}
	return true
}

func (l *petLog) export(path string) error {
	l.guard.Lock()
	defer l.guard.Unlock()
	return atomicFile(path, func(f *os.File) error {
		_, _ = fmt.Fprintf(f, "DotaReplayPet %s · %s\n", petVersion, parserVersion)
		src, err := os.Open(filepath.Join(l.dir, "diagnostic.log"))
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		defer src.Close()
		_, err = io.Copy(f, io.LimitReader(src, 256<<10))
		return err
	})
}
