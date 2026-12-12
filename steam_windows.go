//go:build windows

package main

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

var steamLibraryPath = regexp.MustCompile(`(?im)^[^\S\r\n]*"path"[^\S\r\n]+"([^"\r\n]+)"`)

func registeredSteamPath() string {
	var key syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, utf16(`Software\Valve\Steam`), 0, syscall.KEY_QUERY_VALUE, &key) != nil {
		return ""
	}
	defer syscall.RegCloseKey(key)
	var encoding uint32
	buf := make([]uint16, 32768)
	size := uint32(2 * len(buf))
	if err := syscall.RegQueryValueEx(key, utf16("SteamPath"), nil, &encoding, (*byte)(unsafe.Pointer(&buf[0])), &size); err != nil ||
		encoding != syscall.REG_SZ || size < 2 {
		return ""
	}
	return syscall.UTF16ToString(buf[:size/2])
}

func steamLibraries(root string) []string {
	if !filepath.IsAbs(root) {
		return nil
	}
	root = filepath.Clean(root)
	paths := []string{root}
	file, err := os.Open(filepath.Join(root, "steamapps", "libraryfolders.vdf"))
	if err != nil {
		return paths
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 1<<20))
	if err != nil {
		return paths
	}
	for _, entry := range steamLibraryPath.FindAllStringSubmatch(string(data), -1) {
		path := strings.ReplaceAll(entry[1], `\\`, `\`)
		if filepath.IsAbs(path) {
			paths = append(paths, filepath.Clean(path))
		}
	}
	return paths
}

func steamReplayInLibraries(id uint64, libraries []string) string {
	filename := strconv.FormatUint(id, 10) + ".dem"
	for _, library := range libraries {
		folder := filepath.Join(library, "steamapps", "common", "dota 2 beta", "game", "dota", "replays")
		path := filepath.Join(folder, filename)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() >= 16 && info.Size() <= 1<<30 {
			return path
		}
	}
	return ""
}

func findSteamReplay(id uint64) string {
	roots := []string{registeredSteamPath()}
	for _, variable := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
		if path := os.Getenv(variable); path != "" {
			roots = append(roots, filepath.Join(path, "Steam"))
		}
	}
	for _, root := range roots {
		if path := steamReplayInLibraries(id, steamLibraries(root)); path != "" {
			return path
		}
	}
	return ""
}
