package main

import (
	"bufio"
	"bytes"
	"compress/bzip2"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
)

type replayData struct {
	Schema         int
	Match          uint64
	Duration       int
	Winner         int
	Players        []player
	Samples        []sample
	Events         []event
	WinProbability []winSample
	LanePositions  map[int][]laneCell `json:",omitempty"`
}

type player struct {
	Account                                                 uint64
	Slot, Team, Hero                                        int
	HeroCode, Nickname                                      string
	Position                                                string
	PositionSource                                          string
	Level, K, D, A, LastHits, Denies, Net, GPM, XPM, Damage *int
	Earned                                                  *int `json:",omitempty"`
	Items                                                   []int
}

type sample struct {
	T         int
	Gold, XP  *int
	NetBySlot map[int]int
	XPBySlot  map[int]int
	LHBySlot  map[int]int
}

type event struct {
	T                           int
	Kind, Actor, Target, Detail string
	Team                        int
	ID                          int
}

type report struct {
	ID                               string
	Date                             string
	Duration                         int
	Winner                           int
	RadiantScore, DireScore          *int
	Players                          []player
	MySlot                           *int
	Identity, Notice, CoachingNotice string
	Replay                           bool
	Samples                          []sample
	WinProbability                   []winSample `json:",omitempty"`
	Events                           []event
	Review                           *review
	Party                            *partyReview `json:",omitempty"`
	HeroImages                       map[int]string
	ItemImages                       map[int]string
	ItemLabels                       map[int]string
}

func intPtr(v int) *int { return &v }
func value(v *int) int {
	if v == nil {
		return 0
	}
	return *v
}
func isCanceled(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled)
}

func (s *services) analyze(ctx context.Context, id, account uint64, update progress, partyIDs ...uint64) (*report, error) {
	update("正在读取 OpenDota 比赛详情…")
	match, apiErr := s.match(ctx, id)
	if isCanceled(ctx, apiErr) {
		return nil, ctx.Err()
	}
	cache := filepath.Join(s.cache, strconv.FormatUint(id, 10))
	if err := os.MkdirAll(cache, 0700); err != nil {
		return nil, problem("disk", "无法创建本机缓存目录。")
	}
	lock, err := lockMatch(cache)
	if err != nil {
		return nil, problem("busy", "另一个程序窗口正在处理这场比赛，请稍后重试。")
	}
	defer lock.Close()
	metadata := filepath.Join(cache, "opendota.json")
	var cached matchDetails
	hasCached := readJSON(metadata, &cached) == nil && cached.ID == id
	if hasCached {
		fillReplayAddress(&cached)
	}
	if apiErr != nil {
		if !hasCached {
			return nil, apiErr
		}
		match = &cached
	} else {
		if hasCached && match.ReplayURL == "" && (match.ReplayState == nil || *match.ReplayState == 0) {
			if _, err := replayURLForMatch(cached.ReplayURL, id); err == nil {
				match.ReplayURL = cached.ReplayURL
			}
		}
		_ = saveJSON(metadata, match)
	}
	address := match.ReplayURL
	replay, replayErr := s.obtainReplay(ctx, match, cache, update)
	if match.ReplayURL != address {
		_ = saveJSON(metadata, match)
	}
	if isCanceled(ctx, replayErr) {
		return nil, ctx.Err()
	}
	if replayErr != nil && len(match.Players) == 0 {
		return nil, replayErr
	}
	out := assembleReport(match, replay, account)
	if slots := partySlots(match, replay, out, partyIDs); len(slots) >= 2 {
		out.Party = &partyReview{Slots: slots}
		update(fmt.Sprintf("已核对 %d 名开黑成员。", len(slots)))
	}
	if apiErr != nil {
		out.Notice = "OpenDota 当前不可用，使用本机缓存的赛后数据。"
	}
	if replayErr != nil {
		out.Notice = strings.TrimSpace(out.Notice + " " + replayErr.Error() + " 本报告保留可用的 OpenDota 计分板。")
	}
	switch {
	case !out.Replay:
		out.CoachingNotice = "缺少本地录像证据，无法生成操作点评。"
	case out.MySlot == nil:
		out.CoachingNotice = "确认该场比赛的玩家身份后才能生成点评。"
	default:
		out.CoachingNotice = "在程序中填写 AI 设置，再点「生成／重试 AI 点评」。"
	}
	if out.Party != nil {
		switch {
		case !out.Replay:
			out.CoachingNotice = "已匹配多人，取得录像后才能进行开黑评分。"
		default:
			out.CoachingNotice = "已核对开黑成员。请配置 AI 后生成分数和对照点评。"
		}
	}
	return out, nil
}

const replaySchema = 3

func replayCacheFile(cache string) string {
	return filepath.Join(cache, fmt.Sprintf("replay-v%d.json", replaySchema))
}

func (s *services) obtainReplay(ctx context.Context, m *matchDetails, cache string, update progress) (data *replayData, err error) {
	parsed := replayCacheFile(cache)
	var out replayData
	cached := readJSON(parsed, &out) == nil && out.Match == m.ID && out.Schema == replaySchema && len(out.Players) > 0
	if cached && out.WinProbability != nil {
		update("使用本机已解析的录像…")
		return &out, nil
	}
	if cached {
		defer func() {
			if err != nil && ctx.Err() == nil {
				update("原始录像暂无法重新解析，正在使用本机已有结果…")
				data, err = &out, nil
			}
		}()
	}
	compressed := filepath.Join(cache, "replay.dem.bz2")
	if _, err := os.Stat(compressed); os.IsNotExist(err) {
		var localErr error
		if name := s.localDemo(m.ID); name != "" {
			update("找到 Dota 2 客户端已下载的录像…")
			data, err := parseDemo(ctx, name, parsed, m.ID, update)
			if err == nil || ctx.Err() != nil {
				return data, err
			}
			localErr = err
		}
		if cached {
			update("使用本机已解析的录像…")
			return &out, nil
		}
		if err := s.recoverReplayAddress(ctx, m, cache, update); err != nil {
			if localErr != nil && ctx.Err() == nil {
				return nil, problem("parse", "找到本机 Dota 2 录像，但暂时无法解析。请确认客户端下载完成后重试。 "+err.Error())
			}
			return nil, err
		}
		if err := s.download(ctx, m, compressed, update); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, problem("disk", "无法访问本机缓存的录像。")
	}
	return parseCompressedReplay(ctx, cache, m.ID, update)
}

// A nil result and nil error mean neither local source has this match.
func (s *services) localReplay(ctx context.Context, cache string, id uint64, update progress) (*replayData, error) {
	var localErr error
	info, err := os.Stat(filepath.Join(cache, "replay.dem.bz2"))
	switch {
	case err == nil && info.Mode().IsRegular():
		replay, err := parseCompressedReplay(ctx, cache, id, update)
		if err == nil || ctx.Err() != nil {
			return replay, err
		}
		localErr = err
	case !os.IsNotExist(err):
		localErr = problem("disk", "无法访问本机缓存的录像。")
	}
	if s.localDemo != nil {
		if name := s.localDemo(id); name != "" {
			update("找到 Dota 2 客户端已下载的录像…")
			return parseDemo(ctx, name, replayCacheFile(cache), id, update)
		}
	}
	return nil, localErr
}

func parseCompressedReplay(ctx context.Context, cache string, id uint64, update progress) (*replayData, error) {
	compressed := filepath.Join(cache, "replay.dem.bz2")
	temp, err := os.CreateTemp(cache, "work-*.dem")
	if err != nil {
		return nil, problem("disk", "无法在缓存目录创建临时录像。")
	}
	name := temp.Name()
	defer os.Remove(name)
	emitPetStage(ctx, watching, -1)
	update("正在解压 Valve 录像…")
	err = decompress(ctx, compressed, temp)
	closeErr := temp.Close()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		var replayErr *issue
		if errors.As(err, &replayErr) && replayErr.Code == "corrupt" {
			_ = os.Remove(compressed)
		}
		return nil, err
	}
	if closeErr != nil {
		return nil, problem("disk", "录像写入磁盘失败。")
	}
	return parseDemo(ctx, name, replayCacheFile(cache), id, update)
}

func parseDemo(ctx context.Context, name, parsed string, id uint64, update progress) (*replayData, error) {
	emitPetStage(ctx, watching, -1)
	update("正在本机解析录像、读取玩家和游戏时钟…")
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	parseCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(parseCtx, exe, "--parse", name, parsed, strconv.FormatUint(id, 10))
	hideProcess(cmd)
	if err = cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if parseCtx.Err() != nil {
			return nil, problem("parse", "本地录像解析超时。")
		}
		return nil, problem("parse", "本地录像解析失败。录像可能损坏，或当前解析器尚不支持该格式。")
	}
	var out replayData
	if err = readJSON(parsed, &out); err != nil || out.Match != id || out.Schema != replaySchema || len(out.Players) == 0 {
		return nil, problem("parse", "录像解析结果缺失或与比赛编号不一致。")
	}
	return &out, nil
}

type cancelReader struct {
	ctx context.Context
	r   io.Reader
}

func (r cancelReader) Read(buf []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(buf)
}

func decompress(ctx context.Context, src string, dst io.Writer) error {
	f, err := os.Open(src)
	if err != nil {
		return problem("disk", "无法读取缓存的录像文件。")
	}
	defer f.Close()
	buffer := bufio.NewReader(cancelReader{ctx, f})
	magic, err := buffer.Peek(8)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return problem("corrupt", "录像文件头损坏。请重试下载。")
	}
	var decoder io.Reader
	switch {
	case bytes.HasPrefix(magic, []byte("BZh")):
		decoder = bzip2.NewReader(buffer)
	case bytes.HasPrefix(magic, []byte{0x28, 0xb5, 0x2f, 0xfd}):
		z, err := zstd.NewReader(buffer, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(128<<20))
		if err != nil {
			return problem("corrupt", "Zstandard 录像无法解压。")
		}
		defer z.Close()
		decoder = z
	case bytes.Equal(magic, []byte("PBDEMS2\x00")):
		decoder = buffer
	default:
		return problem("corrupt", "Valve 返回的录像文件头无法识别。请重试下载。")
	}
	r := cancelReader{ctx, decoder}
	const maxDemo = 1 << 30
	n, err := io.Copy(dst, io.LimitReader(r, maxDemo+1))
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return problem("disk", "录像解压时发生磁盘读写错误。")
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if err != nil || n < 16 || n > maxDemo {
		return problem("corrupt", "录像压缩文件损坏或大小异常。请重试下载。")
	}
	return nil
}

func laneLabel(role int) string {
	switch role {
	case 1:
		return "优势路"
	case 2:
		return "中路"
	case 3:
		return "劣势路"
	case 4:
		return "打野"
	}
	return ""
}

func matchIdentity(m *matchDetails, replay *replayData, account uint64) (*int, string) {
	if account == 0 {
		return nil, "未输入好友码，当前显示整场比赛。填写好友码后重新分析可查看个人表现。"
	}
	slots := map[int]bool{}
	for _, p := range m.Players {
		if normalizeAccount(p.Account) == account {
			slots[p.Slot] = true
		}
	}
	apiMatch := len(slots) == 1
	if replay != nil {
		for _, p := range replay.Players {
			if normalizeAccount(p.Account) == account {
				slots[p.Slot] = true
			}
		}
	}
	if len(slots) != 1 {
		if len(slots) > 1 {
			return nil, "录像和赛后数据的账号席位存在冲突，无法确认该玩家。"
		}
		return nil, "账号 ID 未匹配到本场任何公开或录像玩家，请核对好友码。"
	}
	for slot := range slots {
		var a *apiPlayer
		for i := range m.Players {
			if m.Players[i].Slot == slot {
				a = &m.Players[i]
				break
			}
		}
		if replay != nil {
			for _, p := range replay.Players {
				if p.Slot != slot {
					continue
				}
				if (p.Account != 0 && normalizeAccount(p.Account) != account) ||
					(a != nil && normalizeAccount(a.Account) != 0 && normalizeAccount(a.Account) != account) ||
					(a != nil && p.Hero > 0 && a.Hero > 0 && p.Hero != a.Hero) ||
					(p.Team != 0 && p.Team != slotTeam(slot)) {
					return nil, "录像和赛后数据的账号、英雄或阵营存在冲突，无法确认该玩家。"
				}
				if p.Account != 0 {
					return intPtr(slot), "身份依据 · 录像 Steam 账号字段"
				}
			}
		}
		if apiMatch {
			return intPtr(slot), "身份依据 · OpenDota 的比赛账号字段"
		}
	}
	return nil, "无法确认个人身份。"
}

func assembleReport(m *matchDetails, replay *replayData, account uint64) *report {
	r := &report{
		ID: strconv.FormatUint(m.ID, 10), Date: matchDate(m.Start), Duration: m.Duration,
		RadiantScore: m.RadiantScore, DireScore: m.DireScore, Replay: replay != nil,
	}
	players := make(map[int]player)
	if replay != nil {
		r.Events, r.Samples, r.Winner = replay.Events, replay.Samples, replay.Winner
		if r.Duration <= 0 {
			r.Duration = replay.Duration
		}
		for _, point := range replay.WinProbability {
			if point.T >= 0 && point.T <= r.Duration && point.P > 0 && point.P <= 1 {
				r.WinProbability = append(r.WinProbability, point)
			}
		}
		for _, p := range replay.Players {
			players[p.Slot] = p
		}
	}
	if m.RadiantWin != nil {
		r.Winner = dire
		if *m.RadiantWin {
			r.Winner = radiant
		}
	}
	for _, p := range m.Players {
		current := players[p.Slot]
		current.Slot, current.Team = p.Slot, slotTeam(p.Slot)
		if p.Hero > 0 {
			current.Hero = p.Hero
		}
		if current.Nickname == "" {
			current.Nickname = p.Nickname
		}
		if p.PositionEstimate >= 1 && p.PositionEstimate <= 5 {
			current.Position = fmt.Sprintf("%d 号位", p.PositionEstimate)
			current.PositionSource = "OpenDota 根据分路和前期资源分配推定的位置"
		} else if lane := laneLabel(p.LaneRole); lane != "" {
			current.Position, current.PositionSource = lane, "OpenDota 分路推定"
		}
		for _, stat := range []struct {
			dest **int
			from *int
		}{
			{&current.Level, p.Level}, {&current.K, p.K}, {&current.D, p.D}, {&current.A, p.A},
			{&current.LastHits, p.LastHits}, {&current.Denies, p.Denies}, {&current.Net, p.Net},
			{&current.GPM, p.GPM}, {&current.XPM, p.XPM}, {&current.Damage, p.Damage},
		} {
			if stat.from != nil {
				*stat.dest = stat.from
			}
		}
		current.Items = []int{p.Item0, p.Item1, p.Item2, p.Item3, p.Item4, p.Item5, p.Backpack0, p.Backpack1, p.Backpack2, p.Neutral}
		players[p.Slot] = current
	}
	for _, p := range players {
		p.Account = 0
		r.Players = append(r.Players, p)
	}
	sort.Slice(r.Players, func(i, j int) bool { return r.Players[i].Slot < r.Players[j].Slot })
	r.MySlot, r.Identity = matchIdentity(m, replay, account)
	for i := range r.Events {
		r.Events[i].ID = i + 1
	}
	return r
}

func (r *report) me() *player {
	if r.MySlot != nil {
		return r.playerAt(*r.MySlot)
	}
	return nil
}

func (r *report) playerAt(slot int) *player {
	for i := range r.Players {
		if r.Players[i].Slot == slot {
			return &r.Players[i]
		}
	}
	return nil
}

func (r *report) canCoach() bool {
	return r != nil && r.Replay && (r.Party != nil || r.me() != nil)
}

func (r *report) participation(p player) *int {
	score := r.DireScore
	if p.Team == radiant {
		score = r.RadiantScore
	}
	if score == nil || *score <= 0 || p.K == nil || p.A == nil {
		return nil
	}
	return intPtr(((*p.K+*p.A)*100 + *score/2) / *score)
}
