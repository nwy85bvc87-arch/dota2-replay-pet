package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

//go:embed assets/animation.json assets/pet/*.png assets/pet/audio-v2/*.wav
var petAssets embed.FS

type animation struct {
	Sheet                          string
	Row, Width, Height, Frames, MS int
	FrameMS                        []int
	LoopFrom                       int
	BubbleX                        int
}
type pixelLibrary struct {
	tracks           map[petStage]animation
	sheets           map[string]image.Image
	idleVisibleWidth int
}

func loadPixelLibrary() (pixelLibrary, error) {
	a := pixelLibrary{tracks: map[petStage]animation{}, sheets: map[string]image.Image{}}
	data, err := petAssets.ReadFile("assets/animation.json")
	if err != nil {
		return a, err
	}
	if err := json.Unmarshal(data, &a.tracks); err != nil {
		return a, err
	}
	for state, track := range a.tracks {
		if track.Frames <= 0 || track.Width <= 0 || track.Height <= 0 || track.Row < 0 || track.MS <= 0 {
			return a, fmt.Errorf("invalid animation %s", state)
		}
		if len(track.FrameMS) > 0 && (len(track.FrameMS) != track.Frames || slices.Min(track.FrameMS) <= 0) {
			return a, fmt.Errorf("invalid frame durations %s", state)
		}
		if track.LoopFrom < 0 || track.LoopFrom >= track.Frames || track.LoopFrom > 0 && len(track.FrameMS) == 0 {
			return a, fmt.Errorf("invalid loop start %s", state)
		}
		if track.BubbleX < 0 || track.BubbleX > 100 {
			return a, fmt.Errorf("invalid speech anchor %s", state)
		}
		if a.sheets[track.Sheet] == nil {
			f, err := petAssets.Open("assets/pet/" + track.Sheet)
			if err != nil {
				return a, err
			}
			img, err := png.Decode(f)
			f.Close()
			if err != nil {
				return a, err
			}
			a.sheets[track.Sheet] = img
		}
		br := a.sheets[track.Sheet].Bounds()
		if track.Width*track.Frames > br.Dx() || track.Height*(track.Row+1) > br.Dy() {
			return a, fmt.Errorf("invalid sprite bounds %s", state)
		}
	}
	for _, s := range []petStage{idle, dragging, sleeping, waking, searching, downloading, watching, scoring, cachedStage, failed, "claw", "pig-wait", "pig-lift", "pig-happy", "smoke", "crown"} {
		if _, ok := a.tracks[s]; !ok {
			return a, fmt.Errorf("missing animation %s", s)
		}
	}
	track := a.tracks[idle]
	a.idleVisibleWidth = track.Width
	img := a.sheets[track.Sheet]
	for frame := range track.Frames {
		lo, hi := track.Width, 0
		for y := 0; y < track.Height; y++ {
			for x := 0; x < track.Width; x++ {
				_, _, _, alpha := img.At(frame*track.Width+x, track.Row*track.Height+y).RGBA()
				if alpha >= 0x8000 {
					lo, hi = min(lo, x), max(hi, x+1)
				}
			}
		}
		if hi > lo {
			a.idleVisibleWidth = min(a.idleVisibleWidth, hi-lo)
		}
	}
	return a, nil
}

func (a pixelLibrary) period(s petStage) time.Duration {
	t := a.tracks[s]
	ms := t.MS * t.Frames
	if len(t.FrameMS) > 0 {
		ms = 0
		for _, duration := range t.FrameMS {
			ms += duration
		}
	}
	return time.Duration(ms) * time.Millisecond
}

func (a pixelLibrary) frame(s petStage, t time.Duration) int {
	track := a.tracks[s]
	if track.Frames == 0 {
		return 0
	}
	if len(track.FrameMS) > 0 {
		at := int(max(0, t) / time.Millisecond)
		firstPass := int(a.period(s) / time.Millisecond)
		if at >= firstPass {
			lead := int(a.lead(s) / time.Millisecond)
			at = lead + (at-firstPass)%(firstPass-lead)
		}
		for i, ms := range track.FrameMS {
			if at < ms {
				return i
			}
			at -= ms
		}
	}
	return max(0, int(t.Milliseconds())) / track.MS % track.Frames
}

func (a pixelLibrary) lead(s petStage) time.Duration {
	track := a.tracks[s]
	var ms int
	for _, duration := range track.FrameMS[:track.LoopFrom] {
		ms += duration
	}
	return time.Duration(ms) * time.Millisecond
}

type stageQueue struct {
	State      petStage
	Start      time.Time
	Presented  time.Time
	Next       []petStage
	Percent    int
	LastQueued petStage
}

func (m *stageQueue) reset(s petStage, t time.Time) {
	m.State, m.Start, m.Percent, m.LastQueued = s, t, -1, s
	m.Presented = time.Time{}
	m.Next = m.Next[:0]
}

func (m *stageQueue) present(s petStage, t time.Time) {
	if m.State == s && m.Presented.IsZero() {
		m.Presented = t
	}
}

const minimumBusinessStage = 3 * time.Second

func (m *stageQueue) push(s petStage, t time.Time) {
	if s == m.LastQueued {
		return
	}
	m.LastQueued = s
	if m.State == idle || m.State == sleeping || m.State == waking || m.State == failed {
		m.State, m.Start = s, t
		m.Presented = time.Time{}
		return
	}
	m.Next = append(m.Next, s)
}

func (m *stageQueue) advance(t time.Time, a pixelLibrary) (changed bool) {
	if m.State == waking && t.Sub(m.Start) >= a.period(waking) {
		m.reset(idle, t)
		return true
	}
	if len(m.Next) == 0 || m.State == revealing || m.Presented.IsZero() {
		return false
	}
	visibleFor := a.period(m.State)
	switch m.State {
	case searching, downloading, watching, scoring:
		visibleFor = max(visibleFor, minimumBusinessStage)
	}
	if t.Sub(m.Presented) < visibleFor {
		return false
	}
	m.State, m.Start = m.Next[0], t
	m.Presented = time.Time{}
	m.Next = m.Next[1:]
	return true
}

var stageLines = map[petStage]string{
	searching:   "录像号已收到~让本鲸deepseek一下……",
	downloading: "录像已找到！一键下载中...",
	watching:    "让我来好好看看..",
	scoring:     "已经看完了～让我想想......",
	cachedStage: "咦？这场比赛本鲸已经看过了！",
}

var awakeLines = []string{
	"喂，人类！别磨磨蹭蹭了，打把 Dota 给我看看吧~",
	"唔，好困，本鲸刚刚用小精灵拿下暴走……原来是梦啊。",
	"先说好，本鲸可不会因为你是主人就给你高分！",
	"噢吼吼...今天也是干劲满满的一天，游戏启动~",
	"哎呀呀~本鲸看你也心痒痒了，快打一局dota去吧~",
	"噗~...怎么？本鲸只是突然想起你上次的表现，忍不住笑出了声。",
	"别偷懒了，人类！！本鲸恰好今天有空，就稍微指导一下你吧~",
	"先说清楚，本鲸可是客观公正的，只是每次都挑出你让本鲸也不免感到尴尬羞愧了，还不好好努力去！",
	"喂，人类！本鲸先说好了，指导归指导，但该交的白米饭绝对不能少。",
	"呜啊~别碰本鲸的账号，这个中军...只是我测试用的小号！！",
}
var watchLines = []string{
	"唔……这一波有点意思。", "唔...这个操作...我的主人真的是人类吗？", "这就有意思了，让本鲸再看一眼。",
}
var onboardingLines = []string{
	"人类，快把你的帐号交给本鲸，让本鲸看看你有咱几分功力～",
	"接下来，告诉本鲸你想咱复盘的录像编号。",
	"最后，答应本鲸的白米饭先交出来。",
}
var hints = map[string]string{
	"account": "请输入steam用户id",
	"match":   "请输入需查询的dota2录像编号",
	"key":     "请输入有效的deepseek api密钥",
}

const (
	revealReadyLine = "准备就绪！"
	revealLine      = "那么，本场比赛的大处就是……"
)

type speech struct {
	text    string
	glyphs  []dialogueGlyph
	times   []time.Duration
	started time.Time
	skipped bool
}

func (s *speech) say(text string, t time.Time, letter int, typed bool) {
	s.text, s.glyphs, s.started, s.skipped = text, dialogueGlyphs(text), t, !typed
	s.times = s.times[:0]
	var next time.Duration
	for _, glyph := range s.glyphs {
		s.times = append(s.times, next)
		pause := 0
		r, _ := utf8.DecodeRuneInString(glyph.text)
		switch {
		case strings.ContainsRune("，、,", r):
			pause = 165
		case r == '…':
			pause = 450
		case strings.ContainsRune("。？！?!", r):
			pause = 335
		}
		if letter == 0 {
			pause = 0
		}
		next += time.Duration(letter+pause) * time.Millisecond
	}
}

func (s speech) visible(t time.Time) string {
	if s.skipped {
		return s.text
	}
	d := t.Sub(s.started)
	count := 0
	for count < len(s.times) && s.times[count] <= d {
		count++
	}
	var text strings.Builder
	for _, glyph := range s.glyphs[:count] {
		text.WriteString(glyph.text)
	}
	return text.String()
}

type revealPlan struct {
	Low, High int
}

// The accepted storyboard with a longer hold for the complete opening line.
const (
	revealReadyHold = 1060 * time.Millisecond
	revealBurst     = revealReadyHold
	revealHidden    = revealBurst + 200*time.Millisecond
	revealPop       = revealBurst + 410*time.Millisecond
	revealFull      = revealBurst + 780*time.Millisecond
	revealClear     = revealBurst + 1000*time.Millisecond
	revealPigs      = revealBurst + 1120*time.Millisecond
	revealScan      = revealBurst + 1980*time.Millisecond
	hoverEnd        = revealBurst + 7350*time.Millisecond
	grabEnd         = revealBurst + 7850*time.Millisecond
	liftEnd         = revealBurst + 8760*time.Millisecond
	gradesStart     = revealBurst + 9040*time.Millisecond
	crownAt         = revealBurst + 10960*time.Millisecond
	commentAt       = revealBurst + 11390*time.Millisecond
	revealEnd       = revealBurst + 13400*time.Millisecond
	revealDuration  = revealBurst + 15830*time.Millisecond
)

func newReveal(r *scoreTeam) revealPlan {
	var p revealPlan
	for i, s := range r.Players {
		if s.Slot == r.Low {
			p.Low = i
		}
		if s.Slot == r.High {
			p.High = i
		}
	}
	return p
}

func pigCenter(i int) float64   { return float64(approvedSlots[i].x) / sceneWidth }
func smooth(t float64) float64  { return t * t * (3 - 2*t) }
func easeOut(t float64) float64 { return 1 - (1-t)*(1-t)*(1-t) }
func between(t, start, end time.Duration) float64 {
	return max(0, min(1, float64(t-start)/float64(end-start)))
}

func (p revealPlan) clawX(t time.Duration) float64 {
	if t >= hoverEnd {
		return pigCenter(p.Low)
	}
	path := [...]time.Duration{
		revealScan, revealScan + 1170*time.Millisecond, revealScan + 2180*time.Millisecond,
		revealScan + 2890*time.Millisecond, revealScan + 3460*time.Millisecond,
		revealScan + 3910*time.Millisecond, revealScan + 4300*time.Millisecond,
		revealScan + 4680*time.Millisecond, revealScan + 5050*time.Millisecond, hoverEnd,
	}
	points := [...]int{521, 261, 681, 879, 231, 832, 353, 660, max(152, approvedSlots[p.Low].x-28), approvedSlots[p.Low].x}
	for i := 1; i < len(path); i++ {
		if t <= path[i] {
			v := smooth(between(t, path[i-1], path[i]))
			return (float64(points[i-1]) + float64(points[i]-points[i-1])*v) / sceneWidth
		}
	}
	return pigCenter(p.Low)
}

const modelFailureLine = "AI 解析录像失败，请稍后重试。"

func petError(err error) string {
	if err == nil {
		return ""
	}
	var modelErr petModelError
	if errors.As(err, &modelErr) {
		return modelFailureLine
	}
	line := "呃……本鲸卡住了。"
	switch issueCode(err) {
	case "identity":
		line = "人类！本鲸没在这场比赛里找到你。请核对账号和录像编号。"
	case "not-found", "replay-url", "replay-expired", "replay-not-ready", "replay-unavailable", "replay-missing", "replay-pending":
		line = "这份录像好像被别的鲸吃掉了……请核对编号或稍后再试。"
	case "balance":
		line = "本鲸的白米饭不够了！检查 API 余额后再试。"
	case "network", "timeout", "rate":
		line = "服务器那边好像睡着了。检查网络或稍后再试。"
	case "auth", "config", "model":
		line = "本鲸没收到有效的白米饭。请到设置核对 API 配置。"
	case "disk":
		line = "本鲸的储物柜打不开。请检查可用空间和缓存目录。"
	case "parse", "corrupt":
		line = "本鲸打不开这段录像。可以重试，也可以换一场。"
	case "evidence":
		line = "本鲸掌握的证据还不够。请换一场可完整解析的五人队比赛。"
	}
	return line + "\n" + err.Error()
}
