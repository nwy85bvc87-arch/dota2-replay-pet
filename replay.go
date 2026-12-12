package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"

	"github.com/dotabuff/manta"
	"github.com/dotabuff/manta/dota"
)

type replayParser struct {
	manta                      *manta.Parser
	rules, resource, rad, dire *manta.Entity
	spectator                  *manta.Entity
	out                        replayData
	tickInterval, start, end   float64
	lastSample                 int
	pending                    []timedEvent
	filePlayers                []*dota.CGameInfo_CDotaGameInfo_CPlayerInfo
	gamePlayers                []player
	lastState                  int
}
type timedEvent struct {
	event
	clock float64
}

type laneCell struct{ T, X, Y int }

type winSample struct {
	T int
	P float32
}

func parseReplay(path string, expected uint64) (*replayData, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	stream, err := manta.NewStreamParser(f)
	if err != nil {
		return nil, err
	}
	p := &replayParser{manta: stream, tickInterval: 1.0 / 30, lastSample: -30}
	p.out.Schema = replaySchema
	// A scanned empty series differs from a cache written before this field existed.
	p.out.WinProbability = []winSample{}
	stream.OnEntity(p.entity)
	stream.Callbacks.OnCSVCMsg_ServerInfo(func(m *dota.CSVCMsg_ServerInfo) error {
		if n := float64(m.GetTickInterval()); n > 0 && n < 0.2 {
			p.tickInterval = n
		}
		return nil
	})
	stream.Callbacks.OnCDemoFileInfo(func(m *dota.CDemoFileInfo) error {
		if d := m.GetGameInfo().GetDota(); d != nil {
			p.out.Match = d.GetMatchId()
			p.out.Winner = int(d.GetGameWinner())
			p.filePlayers = d.GetPlayerInfo()
		}
		return nil
	})
	stream.Callbacks.OnCSVCMsg_PacketEntities(func(_ *dota.CSVCMsg_PacketEntities) error {
		p.updateClock()
		return nil
	})
	stream.Callbacks.OnCMsgDOTACombatLogEntry(p.combat)
	stream.Callbacks.OnCDOTAUserMsg_ChatEvent(p.mapEvent)
	if err = stream.Start(); err != nil {
		return nil, fmt.Errorf("demo tick %d: %w", stream.Tick, err)
	}
	if p.out.Match != expected || p.start <= 0 || p.end <= p.start || p.end-p.start > 24*60*60 {
		return nil, errors.New("mismatched match or incomplete replay clock")
	}
	p.out.Duration = int(math.Round(p.end - p.start))
	p.out.Players = p.gamePlayers
	for i := range p.out.Players {
		player := &p.out.Players[i]
		// PlayerResource supplies the exact team slot. The file footer fills missing names and IDs
		// only when the hero uniquely identifies an entry on that team.
		if player.Account != 0 && player.Nickname != "" {
			continue
		}
		var matched *dota.CGameInfo_CDotaGameInfo_CPlayerInfo
		for _, row := range p.filePlayers {
			if int(row.GetGameTeam()) != player.Team || row.GetHeroName() != player.HeroCode {
				continue
			}
			if matched != nil {
				matched = nil
				break
			}
			matched = row
		}
		if matched != nil {
			if player.Account == 0 {
				player.Account = normalizeAccount(matched.GetSteamid())
			}
			if player.Nickname == "" {
				player.Nickname = matched.GetPlayerName()
			}
		}
	}
	if len(p.out.Players) == 0 {
		return nil, errors.New("replay contains no active players")
	}
	for _, e := range p.pending {
		t := int(math.Floor(e.clock - p.start + 0.015))
		if t < -120 || t > p.out.Duration {
			continue
		}
		e.event.T = t
		p.out.Events = append(p.out.Events, e.event)
	}
	sort.SliceStable(p.out.Events, func(i, j int) bool { return p.out.Events[i].T < p.out.Events[j].T })
	return &p.out, nil
}

func (p *replayParser) entity(e *manta.Entity, op manta.EntityOp) error {
	if op.Flag(manta.EntityOpDeleted) {
		if e == p.spectator {
			p.spectator = nil
		}
		return nil
	}
	switch e.GetClassName() {
	case "CDOTAGamerulesProxy":
		p.rules = e
	case "CDOTA_PlayerResource":
		p.resource = e
	case "CDOTA_DataRadiant":
		p.rad = e
	case "CDOTA_DataDire":
		p.dire = e
	case "CDOTA_DataSpectator":
		p.spectator = e
	}
	return nil
}

const rule = "m_pGameRules."

func entityInt(e *manta.Entity, key string) (int, bool) {
	if e == nil {
		return 0, false
	}
	switch v := e.Get(key).(type) {
	case int32:
		return int(v), true
	case uint32:
		return int(v), true
	case uint64:
		if v <= math.MaxUint32 {
			return int(v), true
		}
	case float32:
		if v >= 0 && v < 1e9 {
			return int(math.Round(float64(v))), true
		}
	}
	return 0, false
}

func entityStat(e *manta.Entity, key string) *int {
	if n, ok := entityInt(e, key); ok && n >= 0 && n < 1e9 {
		return intPtr(n)
	}
	return nil
}

func (p *replayParser) clock() float64 {
	paused, _ := entityInt(p.rules, rule+"m_nTotalPausedTicks")
	tick := int(p.manta.NetTick)
	if p.rules != nil {
		if active, _ := p.rules.GetBool(rule + "m_bGamePaused"); active {
			start, _ := entityInt(p.rules, rule+"m_nPauseStartTick")
			if start > 0 && start < tick {
				tick = start
			}
		}
	}
	return float64(tick-paused) * p.tickInterval
}

func (p *replayParser) updateClock() {
	if p.rules == nil {
		return
	}
	start, _ := p.rules.GetFloat32(rule + "m_flGameStartTime")
	if start > 0 {
		p.start = float64(start)
	}
	if p.start <= 0 {
		return
	}
	state, _ := entityInt(p.rules, rule+"m_nGameState")
	t := int(math.Floor(p.clock() - p.start + 0.03))
	end, _ := p.rules.GetFloat32(rule + "m_flGameEndTime")
	if float64(end) > p.start {
		p.end = float64(end)
	}
	if state == 5 && t >= 0 && t-p.lastSample >= 30 {
		p.snapshot(t)
	}
	if state == 5 && t >= 0 && p.spectator != nil {
		if probability, ok := p.spectator.GetFloat32("m_fRadiantWinProbability"); ok {
			p.recordWinProbability(t, probability)
		}
	}
	if p.lastState == 5 && state != 5 && t >= 0 {
		if p.end <= p.start {
			p.end = p.clock()
		}
		p.snapshot(int(math.Floor(p.end - p.start + 0.03)))
	}
	p.lastState = state
}

func (p *replayParser) recordWinProbability(t int, probability float32) {
	// Valve initializes this network field to zero before producing predictions.
	if !(probability > 0 && probability <= 1) {
		return
	}
	points := p.out.WinProbability
	if len(points) > 0 {
		last := &points[len(points)-1]
		if t < last.T || (probability == last.P && t-last.T < 30) {
			return
		}
		if t == last.T {
			last.P = probability
			return
		}
	}
	p.out.WinProbability = append(points, winSample{t, probability})
}

func (p *replayParser) snapshot(t int) {
	rows := p.scoreboard(t)
	if len(rows) == 0 {
		return
	}
	s := sample{T: t, NetBySlot: map[int]int{}, XPBySlot: map[int]int{}, LHBySlot: map[int]int{}}
	teams, gold, xp := map[int]int{}, map[int]int{}, map[int]int{}
	allGold, allXP := true, true
	p.gamePlayers = p.gamePlayers[:0]
	for _, row := range rows {
		a := row.player
		p.gamePlayers = append(p.gamePlayers, a)
		teams[a.Team]++
		if a.Net == nil {
			allGold = false
		} else {
			s.NetBySlot[a.Slot] = *a.Net
			gold[a.Team] += *a.Net
		}
		if row.xp == nil {
			allXP = false
		} else {
			s.XPBySlot[a.Slot] = *row.xp
			xp[a.Team] += *row.xp
		}
		if a.LastHits != nil {
			s.LHBySlot[a.Slot] = *a.LastHits
		}
		if t >= 90 && t <= 600 && row.handle > 0 {
			if e := p.manta.FindEntityByHandle(uint64(row.handle)); e != nil {
				x, xok := entityInt(e, "CBodyComponent.m_cellX")
				y, yok := entityInt(e, "CBodyComponent.m_cellY")
				if xok && yok && x > 0 && y > 0 {
					if p.out.LanePositions == nil {
						p.out.LanePositions = map[int][]laneCell{}
					}
					cells := p.out.LanePositions[a.Slot]
					cell := laneCell{T: t, X: x, Y: y}
					if len(cells) > 0 && cells[len(cells)-1].T == t {
						cells[len(cells)-1] = cell
					} else {
						cells = append(cells, cell)
					}
					p.out.LanePositions[a.Slot] = cells
				}
			}
		}
	}
	if teams[radiant] == 5 && teams[dire] == 5 {
		if allGold {
			s.Gold = intPtr(gold[radiant] - gold[dire])
		}
		if allXP {
			s.XP = intPtr(xp[radiant] - xp[dire])
		}
	}
	if len(p.out.Samples) == 0 || p.lastSample != t {
		p.out.Samples = append(p.out.Samples, s)
	} else {
		p.out.Samples[len(p.out.Samples)-1] = s
	}
	p.lastSample = t
}

type replayPlayer struct {
	player
	xp     *int
	handle int
}

func (p *replayParser) scoreboard(t int) []replayPlayer {
	if p.resource == nil {
		return nil
	}
	var rows []replayPlayer
	for id := 0; id < 24; id++ {
		info := fmt.Sprintf("m_vecPlayerData.%04d.", id)
		stats := fmt.Sprintf("m_vecPlayerTeamData.%04d.", id)
		team, _ := entityInt(p.resource, info+"m_iPlayerTeam")
		slot, ok := entityInt(p.resource, stats+"m_iTeamSlot")
		hero, _ := entityInt(p.resource, stats+"m_nSelectedHeroID")
		if !ok || slot < 0 || slot >= 24 || hero <= 0 || (team != radiant && team != dire) {
			continue
		}
		field := fmt.Sprintf("m_vecDataTeam.%04d.", slot)
		side := p.rad
		if team == dire {
			side = p.dire
			slot += 128
		}
		fullID, _ := p.resource.GetUint64(info + "m_iPlayerSteamID")
		handle, _ := entityInt(p.resource, stats+"m_hSelectedHero")
		nick, _ := p.resource.Get(info + "m_iszPlayerName").(string)
		r := replayPlayer{player: player{
			Account: normalizeAccount(fullID), Slot: slot, Team: team, Hero: hero, HeroCode: heroes[hero].Code, Nickname: nick,
			Level: entityStat(p.resource, stats+"m_iLevel"),
			K:     entityStat(p.resource, stats+"m_iKills"), D: entityStat(p.resource, stats+"m_iDeaths"), A: entityStat(p.resource, stats+"m_iAssists"),
			LastHits: entityStat(side, field+"m_iLastHitCount"), Denies: entityStat(side, field+"m_iDenyCount"),
			Net: entityStat(side, field+"m_iNetWorth"), Damage: entityStat(side, field+"m_flHeroDamage"),
		}, xp: entityStat(side, field+"m_iTotalEarnedXP"), handle: handle}
		if t > 0 {
			if earned := entityStat(side, field+"m_iTotalEarnedGold"); earned != nil {
				r.Earned = earned
				r.GPM = intPtr(*earned * 60 / t)
			}
			if r.xp != nil {
				r.XPM = intPtr(*r.xp * 60 / t)
			}
		}
		rows = append(rows, r)
	}
	return rows
}

func (p *replayParser) name(index uint32) string {
	v, _ := p.manta.LookupStringByIndex("CombatLogNames", int32(index))
	if v == "dota_unknown" {
		return ""
	}
	return v
}
func isHero(name string) bool { return strings.HasPrefix(name, "npc_dota_hero_") }
func isObjective(name string) bool {
	return strings.HasPrefix(name, "npc_dota_goodguys_tower") || strings.HasPrefix(name, "npc_dota_badguys_tower") ||
		strings.HasSuffix(name, "_rax_top") || strings.HasSuffix(name, "_rax_mid") || strings.HasSuffix(name, "_rax_bot") ||
		name == "npc_dota_roshan" || name == "npc_dota_goodguys_fort" || name == "npc_dota_badguys_fort" ||
		strings.HasPrefix(name, "npc_dota_miniboss")
}

func (p *replayParser) combat(m *dota.CMsgDOTACombatLogEntry) error {
	if m.Timestamp == nil || len(p.pending) > 30000 {
		return nil
	}
	a, target, detail := p.name(m.GetAttackerName()), p.name(m.GetTargetName()), p.name(m.GetInflictorName())
	e := event{Actor: a, Target: target, Detail: detail, Team: int(m.GetAttackerTeam())}
	switch m.GetType() {
	case dota.DOTA_COMBATLOG_TYPES_DOTA_COMBATLOG_MULTIKILL, dota.DOTA_COMBATLOG_TYPES_DOTA_COMBATLOG_KILLSTREAK:
		if !isHero(e.Actor) {
			e.Actor = e.Target
		}
		if !isHero(e.Actor) {
			return nil
		}
		e.Kind, e.Target = "accolade", ""
		switch {
		case m.GetType() == dota.DOTA_COMBATLOG_TYPES_DOTA_COMBATLOG_MULTIKILL && m.GetValue() >= 5:
			e.Detail = "录像暴走"
		case m.GetType() == dota.DOTA_COMBATLOG_TYPES_DOTA_COMBATLOG_KILLSTREAK && m.GetValue() >= 10:
			e.Detail = "录像超神"
		default:
			return nil
		}
	case dota.DOTA_COMBATLOG_TYPES_DOTA_COMBATLOG_DEATH:
		switch {
		case isHero(target) && !m.GetIsTargetIllusion():
			e.Kind = "kill"
			if m.GetWillReincarnate() {
				e.Kind = "reincarnate"
			}
		case isObjective(target):
			e.Kind = "objective"
		default:
			return nil
		}
	case dota.DOTA_COMBATLOG_TYPES_DOTA_COMBATLOG_ABILITY:
		if !isHero(a) || m.GetIsAttackerIllusion() || detail == "" {
			return nil
		}
		e.Kind = "skill"
	case dota.DOTA_COMBATLOG_TYPES_DOTA_COMBATLOG_ITEM:
		if !isHero(a) || m.GetIsAttackerIllusion() || detail == "" {
			return nil
		}
		e.Kind = "item"
	case dota.DOTA_COMBATLOG_TYPES_DOTA_COMBATLOG_PURCHASE:
		// Purchase records use the value field as a CombatLogNames index.
		purchased := p.name(m.GetValue())
		if !strings.HasPrefix(purchased, "item_") {
			purchased = detail
		}
		if !isHero(target) || !strings.HasPrefix(purchased, "item_") {
			return nil
		}
		e.Kind, e.Actor, e.Target, e.Detail = "purchase", target, "", purchased
	case dota.DOTA_COMBATLOG_TYPES_DOTA_COMBATLOG_BUYBACK:
		e.Kind = "buyback"
		if !isHero(a) {
			e.Actor = p.heroByPlayerID(int(m.GetValue()))
			if e.Actor == "" {
				return nil
			}
		}
		e.Target = ""
	default:
		return nil
	}
	at := float64(m.GetTimestamp())
	if !math.IsNaN(at) && !math.IsInf(at, 0) {
		p.pending = append(p.pending, timedEvent{e, at})
	}
	return nil
}

func (p *replayParser) heroByPlayerID(id int) string {
	if id < 0 || id >= 24 {
		return ""
	}
	h, _ := entityInt(p.resource, fmt.Sprintf("m_vecPlayerTeamData.%04d.m_nSelectedHeroID", id))
	return heroes[h].Code
}

func (p *replayParser) mapEvent(m *dota.CDOTAUserMsg_ChatEvent) error {
	if p.start <= 0 || len(p.pending) > 30000 {
		return nil
	}
	e := event{Kind: "objective"}
	switch m.GetType() {
	case dota.DOTA_CHAT_MESSAGE_CHAT_MESSAGE_AEGIS:
		e.Detail = "获得不朽之守护"
	case dota.DOTA_CHAT_MESSAGE_CHAT_MESSAGE_AEGIS_STOLEN:
		e.Detail = "抢到不朽之守护"
	case dota.DOTA_CHAT_MESSAGE_CHAT_MESSAGE_RUNE_PICKUP:
		e.Kind = "rune"
		e.Detail = "拾取神符"
	case dota.DOTA_CHAT_MESSAGE_CHAT_MESSAGE_MINIBOSS_KILL:
		// Combat log already records the unit death. Its entity name preserves the objective.
		return nil
	default:
		return nil
	}
	e.Actor = p.heroByPlayerID(int(m.GetPlayerid_1()))
	if e.Actor == "" {
		return nil
	}
	p.pending = append(p.pending, timedEvent{e, p.clock()})
	return nil
}
