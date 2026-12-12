package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const scoringVersion = 1

type scoreTeam struct {
	Version, Parser, Team, Winner, Duration int
	Match                                   uint64
	Players                                 []scoredPlayer
	High, Low                               int // Stable match slots, not list indices.
}

type scoredPlayer struct {
	Slot, Hero, Position, Total    int
	Account                        uint64
	HeroName, Band, PositionSource string
	K, D, A                        int
	Damage, Net, Earned            *int
	Points                         [5]int
	Reasons                        [5]string
	Events                         []scoreEvent
	ReviewData                     scoreReviewData
}

type scoreEvent struct {
	ID, T    int
	Fact     string
	Priority int
}

type scoreReviewData struct {
	FirstTenNet, FirstTenXP, FirstTenLH, Wards, Sentries, TowerDamage, Healing *int
	Lane                                                                       string
}

type measure struct {
	player       player
	api          apiPlayer
	s            *scoredPlayer
	gold, xp, lh *int
}

func inferScoreRoles(rows []measure, atTen *sample, locations map[int][]laneCell) {
	if atTen != nil {
		for i := range rows {
			m := &rows[i]
			if v, ok := atTen.NetBySlot[m.player.Slot]; ok {
				m.gold = intPtr(v)
			}
			if v, ok := atTen.XPBySlot[m.player.Slot]; ok {
				m.xp = intPtr(v)
			}
			if v, ok := atTen.LHBySlot[m.player.Slot]; ok {
				m.lh = intPtr(v)
			}
		}
	}
	order := []int{0, 1, 2, 3, 4}
	complete := true
	for i := range rows {
		complete = complete && rows[i].gold != nil
	}
	sort.SliceStable(order, func(i, j int) bool { return value(rows[order[i]].gold) > value(rows[order[j]].gold) })
	estimates := map[int]int{}
	for i := range rows {
		if p := rows[i].api.PositionEstimate; p >= 1 && p <= 5 {
			estimates[p]++
		}
	}
	for rank, i := range order {
		m := &rows[i]
		p := m.api.PositionEstimate
		switch {
		case p >= 1 && p <= 5 && estimates[p] == 1:
			m.s.Position, m.s.PositionSource = p, "OpenDota position_est"
			m.s.Band = "辅助"
			if p <= 3 {
				m.s.Band = "核心"
			}
		case complete:
			m.s.Band, m.s.PositionSource = "辅助", "录像 10:00 队内净资产后两名"
			if rank < 3 {
				m.s.Band, m.s.PositionSource = "核心", "录像 10:00 队内净资产前三名"
			}
		default:
			m.s.Band, m.s.PositionSource = "职责未知", "职责证据不足"
		}
		lane := laneLabel(m.api.LaneRole)
		if lane != "" {
			lane += "（OpenDota 分路）"
		}
		if lane == "" {
			lane = replayLane(locations[m.player.Slot], m.player.Team)
		}
		m.s.ReviewData = scoreReviewData{m.gold, m.xp, m.lh, m.api.Wards, m.api.Sentries, m.api.TowerDamage, m.api.Healing, lane}
	}
}

func selectScoreRoster(m *matchDetails, replay *replayData, account uint64) (int, error) {
	slot, note := matchIdentity(m, replay, account)
	if slot == nil {
		return 0, problem("identity", note)
	}
	return slotTeam(*slot), nil
}

// Prepare the confirmed roster and replay evidence independently of the provider.
func replayRoster(m *matchDetails, replay *replayData, team int) (*scoreTeam, *report, error) {
	r := assembleReport(m, replay, 0)
	if !r.Replay || r.Duration < 600 || len(r.Samples) < 5 || len(r.Events) == 0 {
		return nil, nil, problem("evidence", "录像数据不足。评分需要至少 10 分钟的比赛以及可核对的走势和事件。")
	}
	result := &scoreTeam{Version: scoringVersion, Parser: replaySchema, Match: m.ID, Team: team, Winner: r.Winner, Duration: r.Duration}
	var rows []measure
	var ten *sample
	for i := range r.Samples {
		s := &r.Samples[i]
		if s.T >= 540 && s.T <= 660 && (ten == nil || absInt(s.T-600) < absInt(ten.T-600)) {
			ten = s
		}
	}
	for _, p := range r.Players {
		if p.Team != team {
			continue
		}
		if p.Hero <= 0 || p.K == nil || p.D == nil || p.A == nil || !validPetSlot(p.Slot, team) {
			return nil, nil, problem("evidence", "有队员的英雄或 K/D/A 缺失，无法公平地排出五人名次。")
		}
		var api apiPlayer
		for _, row := range m.Players {
			if row.Slot == p.Slot {
				api = row
				break
			}
		}
		id := normalizeAccount(api.Account)
		for _, row := range replay.Players {
			if row.Slot == p.Slot {
				if row.Hero != 0 && row.Hero != p.Hero || id != 0 && row.Account != 0 && normalizeAccount(row.Account) != id {
					return nil, nil, problem("identity", "本场录像与赛后数据的队员席位冲突。请重试刷新。")
				}
				if row.Account != 0 {
					id = normalizeAccount(row.Account)
				}
				break
			}
		}
		var earned *int
		if api.TotalGold != nil {
			earned = api.TotalGold
		} else if p.Earned != nil {
			earned = p.Earned
		} else if p.GPM != nil {
			earned = intPtr((*p.GPM*r.Duration + 30) / 60)
		}
		s := &scoredPlayer{Slot: p.Slot, Hero: p.Hero, Account: id, HeroName: heroName(p.Hero, p.HeroCode), K: *p.K, D: *p.D, A: *p.A, Damage: p.Damage, Net: p.Net, Earned: earned}
		rows = append(rows, measure{player: p, api: api, s: s})
	}
	if len(rows) != 5 {
		return nil, nil, problem("evidence", "录像中没有足够的本方玩家数据。仅支持本方 5 人的比赛。")
	}
	inferScoreRoles(rows, ten, replay.LanePositions)
	for i := range rows {
		collectScoreFacts(&rows[i], r.Events, r.Duration)
		result.Players = append(result.Players, *rows[i].s)
	}
	allPositions := true
	seen := map[int]bool{}
	for _, p := range result.Players {
		allPositions = allPositions && p.Position > 0 && !seen[p.Position]
		seen[p.Position] = true
	}
	if allPositions {
		sort.Slice(result.Players, func(i, j int) bool { return result.Players[i].Position < result.Players[j].Position })
	}
	return result, r, nil
}

func absInt(n int) int { return max(n, -n) }

func replayLane(cells []laneCell, team int) string {
	var top, mid, bottom int
	for _, c := range cells {
		// Source 2 cells, conservative bands that avoid both base interiors.
		if c.X+c.Y < 213 || c.X+c.Y > 301 {
			continue
		}
		switch {
		case absInt(c.X-c.Y) <= 7:
			mid++
		case c.Y-c.X >= 37 && (c.X < 93 || c.Y > 153):
			top++
		case c.X-c.Y >= 37 && (c.Y < 93 || c.X > 153):
			bottom++
		}
	}
	peak := max(top, mid, bottom)
	if peak < 5 || peak*3 < 2*(top+mid+bottom) {
		return ""
	}
	if peak == mid {
		return "中路（录像坐标推断）"
	}
	if peak == top && team == dire || peak == bottom && team == radiant {
		return "优势路（录像坐标推断）"
	}
	return "劣势路（录像坐标推断）"
}
func validPetSlot(slot, team int) bool {
	return team == radiant && slot >= 0 && slot < 5 || team == dire && slot >= 128 && slot < 133
}

func collectScoreFacts(m *measure, events []event, duration int) {
	p, s := m.player, m.s
	code := p.HeroCode
	if code == "" {
		code = heroes[p.Hero].Code
	}
	if code == "" {
		return
	}
	add := func(e event, fact string, priority int) {
		s.Events = append(s.Events, scoreEvent{e.ID, e.T, fact, priority})
	}
	for _, e := range events {
		if e.T < 0 || e.T > duration || e.ID <= 0 {
			continue
		}
		actor, target := e.Actor == code, e.Target == code
		if !actor && !target {
			continue
		}
		switch {
		case e.Kind == "accolade" && actor:
			add(e, e.Detail, 5)
		case e.Kind == "kill" && target:
			add(e, "死亡（击杀来源："+labelCode(e.Actor)+"）", 2)
		case e.Kind == "kill" && actor && isHero(e.Target):
			add(e, "击杀 "+labelCode(e.Target), 2)
		case e.Kind == "objective" && actor:
			add(e, "目标事件 "+strings.TrimSpace(labelCode(e.Target)+" "+labelCode(e.Detail)), 4)
		case e.Kind == "item" && actor:
			ward := strings.Contains(e.Detail, "ward_observer") || strings.Contains(e.Detail, "ward_sentry") || strings.Contains(e.Detail, "ward_dispenser")
			if ward {
				add(e, "使用 "+labelCode(e.Detail), 3)
			}
			if !ward && isHero(e.Target) && !target {
				add(e, "使用 "+labelCode(e.Detail)+"，记录目标 "+labelCode(e.Target), 1)
			}
		case e.Kind == "skill" && actor && isHero(e.Target) && !target:
			add(e, "施放 "+labelCode(e.Detail)+"，记录目标 "+labelCode(e.Target), 1)
		case e.Kind == "buyback" && actor:
			add(e, "买活", 3)
		case e.Kind == "rune" && actor && e.T <= 1200:
			add(e, "拾取神符", 1)
		}
	}
	sort.SliceStable(s.Events, func(i, j int) bool { return s.Events[i].Priority > s.Events[j].Priority })
	s.Events = s.Events[:min(len(s.Events), 16)]
}

func rankScoreTeam(r *scoreTeam) {
	rank := append([]scoredPlayer(nil), r.Players...)
	sort.Slice(rank, func(i, j int) bool { return higherScore(rank[i], rank[j]) })
	r.High, r.Low = rank[0].Slot, rank[len(rank)-1].Slot
}

func (p scoredPlayer) reviewPrefix() string {
	return fmt.Sprintf("%d/%d/%d · %d分。", p.K, p.D, p.A, p.Total)
}

func higherScore(a, b scoredPlayer) bool {
	if a.Total != b.Total {
		return a.Total > b.Total
	}
	x, y := int64(a.K+a.A)*int64(max(b.D, 1)), int64(b.K+b.A)*int64(max(a.D, 1))
	if x != y {
		return x > y
	}
	if value(a.Damage) != value(b.Damage) {
		return value(a.Damage) > value(b.Damage)
	}
	if value(a.Earned) != value(b.Earned) {
		return value(a.Earned) > value(b.Earned)
	}
	if value(a.Net) != value(b.Net) {
		return value(a.Net) > value(b.Net)
	}
	return a.Slot < b.Slot
}

func (p scoredPlayer) idText() string {
	if p.Account == 0 {
		return "ID 未公开"
	}
	return strconv.FormatUint(p.Account, 10)
}
