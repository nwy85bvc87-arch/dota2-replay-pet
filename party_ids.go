package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	unicodeUTF16 "unicode/utf16"
	"unicode/utf8"
)

const partyFileName = "开黑id.txt"
const partyFileLimit = 64 << 10

func ensurePartyFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return file.Close()
}

func readPartyFile(path string) ([]uint64, error) {
	if err := ensurePartyFile(path); err != nil {
		return nil, problem("party-file", "无法创建开黑id.txt，请检查解压目录是否可写。")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, problem("party-file", "无法读取开黑id.txt，请检查文件权限。")
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, partyFileLimit+1))
	if err != nil || len(b) > partyFileLimit {
		return nil, problem("party-file", "无法读取开黑id.txt，或文件超过 64 KB。")
	}
	return parsePartyIDs(b)
}

func parsePartyIDs(raw []byte) ([]uint64, error) {
	text := string(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf}))
	if len(raw) >= 2 && (string(raw[:2]) == "\xff\xfe" || string(raw[:2]) == "\xfe\xff") {
		var order binary.ByteOrder = binary.LittleEndian
		if raw[0] == 0xfe {
			order = binary.BigEndian
		}
		if len(raw)%2 != 0 {
			return nil, problem("party-file", "开黑id.txt 的 UTF-16 编码不完整。")
		}
		units := make([]uint16, (len(raw)-2)/2)
		for i := range units {
			units[i] = order.Uint16(raw[2+i*2:])
		}
		text = string(unicodeUTF16.Decode(units))
	}
	if !utf8.ValidString(text) {
		return nil, problem("party-file", "请用记事本将开黑id.txt 保存为 UTF-8。")
	}
	var ids []uint64
	seen := make(map[uint64]bool)
	for n, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		id, err := strconv.ParseUint(line, 10, 32)
		if err != nil || id == 0 || id > maxAccount || strings.HasPrefix(line, "+") {
			return nil, problem("party-file", fmt.Sprintf("开黑id.txt 第 %d 行不是有效的数字好友码。请修改后重试。", n+1))
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func partySlots(m *matchDetails, replay *replayData, r *report, ids []uint64) []int {
	registered := make(map[uint64]bool, len(ids))
	for _, id := range ids {
		registered[id] = true
	}
	type identity struct {
		slot    int
		account uint64
	}
	var candidates []identity
	for _, p := range m.Players {
		if id := normalizeAccount(p.Account); registered[id] && id != 0 {
			candidates = append(candidates, identity{p.Slot, id})
		}
	}
	if replay != nil {
		for _, p := range replay.Players {
			if id := normalizeAccount(p.Account); registered[id] && id != 0 {
				candidates = append(candidates, identity{p.Slot, id})
			}
		}
	}
	eligible := make(map[int]bool)
	for _, candidate := range candidates {
		if slot, _ := matchIdentity(m, replay, candidate.account); slot != nil && *slot == candidate.slot {
			eligible[*slot] = true
		}
	}
	var slots []int
	for _, p := range r.Players {
		if eligible[p.Slot] {
			slots = append(slots, p.Slot)
		}
	}
	return slots
}
