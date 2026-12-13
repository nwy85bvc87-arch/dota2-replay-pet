package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const steamBase uint64 = 76561197960265728
const maxAccount uint64 = 4294967294 // 0xffffffff is Valve's anonymous account sentinel.

func normalizeAccount(id uint64) uint64 {
	if id > steamBase && id-steamBase <= maxAccount {
		return id - steamBase
	}
	if id <= maxAccount {
		return id
	}
	return 0
}

func accountInput(text string) (uint64, error) {
	id, _ := strconv.ParseUint(strings.TrimSpace(text), 10, 64)
	if account := normalizeAccount(id); account != 0 {
		return account, nil
	}
	return 0, errors.New("请输入有效的数字好友码或个人 SteamID64。")
}

type recentMatch struct {
	ID         uint64 `json:"match_id"`
	Start      int64  `json:"start_time"`
	Hero       int    `json:"hero_id"`
	GameMode   int    `json:"game_mode"`
	LobbyType  int    `json:"lobby_type"`
	Slot       int    `json:"player_slot"`
	RadiantWin *bool  `json:"radiant_win"`
	K          int    `json:"kills"`
	D          int    `json:"deaths"`
	A          int    `json:"assists"`
}

type matchDetails struct {
	ID           uint64      `json:"match_id"`
	Start        int64       `json:"start_time"`
	Duration     int         `json:"duration"`
	ReplayURL    string      `json:"replay_url"`
	Cluster      uint32      `json:"cluster"`
	ReplaySalt   uint32      `json:"replay_salt"`
	ReplayState  *int        `json:"replay_state"`
	RadiantWin   *bool       `json:"radiant_win"`
	RadiantScore *int        `json:"radiant_score"`
	DireScore    *int        `json:"dire_score"`
	Players      []apiPlayer `json:"players"`
}

type apiPlayer struct {
	Account          uint64 `json:"account_id"`
	Slot             int    `json:"player_slot"`
	Hero             int    `json:"hero_id"`
	Nickname         string `json:"personaname"`
	Level            *int   `json:"level"`
	K                *int   `json:"kills"`
	D                *int   `json:"deaths"`
	A                *int   `json:"assists"`
	LastHits         *int   `json:"last_hits"`
	Denies           *int   `json:"denies"`
	Net              *int   `json:"net_worth"`
	GPM              *int   `json:"gold_per_min"`
	XPM              *int   `json:"xp_per_min"`
	Damage           *int   `json:"hero_damage"`
	LaneRole         int    `json:"lane_role"`
	Wards            *int   `json:"obs_placed"`
	Sentries         *int   `json:"sen_placed"`
	TowerDamage      *int   `json:"tower_damage"`
	Healing          *int   `json:"hero_healing"`
	TotalGold        *int   `json:"total_gold"`
	PositionEstimate int    `json:"position_est,omitempty"`
	Item0            int    `json:"item_0"`
	Item1            int    `json:"item_1"`
	Item2            int    `json:"item_2"`
	Item3            int    `json:"item_3"`
	Item4            int    `json:"item_4"`
	Item5            int    `json:"item_5"`
	Backpack0        int    `json:"backpack_0"`
	Backpack1        int    `json:"backpack_1"`
	Backpack2        int    `json:"backpack_2"`
	Neutral          int    `json:"item_neutral"`
}

const (
	radiant = 2
	dire    = 3
)

func slotTeam(slot int) int {
	if slot >= 128 {
		return dire
	}
	return radiant
}

func teamName(team int) string {
	switch team {
	case radiant:
		return "天辉"
	case dire:
		return "夜魇"
	default:
		return "未确认"
	}
}

func resultText(win *bool, team int) string {
	if win == nil || team == 0 {
		return "未知"
	}
	if *win == (team == radiant) {
		return "胜利"
	}
	return "失利"
}

type heroInfo struct {
	ID         int
	Code, Name string
}
type itemInfo struct {
	ID         int
	Code, Name string
}

//go:embed assets/catalog.json
var catalogJSON []byte

var heroes = map[int]heroInfo{}
var heroIDs = map[string]int{}
var items = map[int]itemInfo{}
var itemNames = map[string]string{}
var abilityNames map[string]string

func init() {
	var list struct {
		Heroes    []heroInfo
		Items     []itemInfo
		Abilities map[string]string
	}
	if err := json.Unmarshal(catalogJSON, &list); err != nil {
		panic(err)
	}
	for _, h := range list.Heroes {
		heroes[h.ID], heroIDs[h.Code] = h, h.ID
	}
	for _, item := range list.Items {
		items[item.ID], itemNames[item.Code] = item, item.Name
	}
	abilityNames = list.Abilities
}

func heroName(id int, code string) string {
	if hero, ok := heroes[id]; ok {
		return hero.Name
	}
	if code != "" {
		return labelCode(code)
	}
	return fmt.Sprintf("英雄 #%d", id)
}

func labelCode(code string) string {
	if id := heroIDs[code]; id != 0 {
		return heroes[id].Name
	}
	if name := itemNames[strings.TrimPrefix(code, "item_")]; name != "" && strings.HasPrefix(code, "item_") {
		return name
	}
	if name := abilityNames[code]; name != "" {
		return name
	}
	switch {
	case code == "npc_dota_roshan":
		return "肉山"
	case strings.HasPrefix(code, "npc_dota_miniboss"):
		return "魔方"
	case strings.HasPrefix(code, "npc_dota_goodguys_"), strings.HasPrefix(code, "npc_dota_badguys_"):
		unit := strings.TrimPrefix(strings.TrimPrefix(code, "npc_dota_goodguys_"), "npc_dota_badguys_")
		team := "天辉"
		if strings.HasPrefix(code, "npc_dota_badguys_") {
			team = "夜魇"
		}
		if unit == "fort" {
			return team + "遗迹"
		}
		lane := ""
		switch {
		case strings.HasSuffix(unit, "_top"):
			lane = "上路"
		case strings.HasSuffix(unit, "_mid"):
			lane = "中路"
		case strings.HasSuffix(unit, "_bot"):
			lane = "下路"
		}
		if strings.HasPrefix(unit, "tower") && len(unit) >= 6 {
			return team + lane + " " + unit[5:6] + " 塔"
		}
		if strings.HasPrefix(unit, "melee_rax") {
			return team + lane + "近战兵营"
		}
		if strings.HasPrefix(unit, "range_rax") {
			return team + lane + "远程兵营"
		}
	}
	return strings.ReplaceAll(strings.TrimPrefix(strings.TrimPrefix(code, "npc_dota_"), "item_"), "_", " ")
}

func matchDate(unix int64) string {
	if unix <= 0 {
		return "日期缺失"
	}
	return time.Unix(unix, 0).Local().Format("2006-01-02 15:04")
}
