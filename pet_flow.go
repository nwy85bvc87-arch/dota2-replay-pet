package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	reviewVersion  = 10
	reviewMinRunes = 120
	reviewMaxRunes = 170
)

type petStage string

// Preserve the underlying status for diagnostics while telling the desktop
// whether the error came from a model request or a replay/data source.
type petModelError struct{ error }

func (e petModelError) Unwrap() error { return e.error }

const (
	idle        petStage = "idle"
	dragging    petStage = "dragging"
	sleeping    petStage = "sleep"
	waking      petStage = "wake"
	searching   petStage = "searching"
	downloading petStage = "downloading"
	watching    petStage = "watching"
	scoring     petStage = "scoring"
	cachedStage petStage = "cached"
	revealing   petStage = "revealing"
	failed      petStage = "error"
)

type stageProgress struct {
	State   petStage
	Percent int
}
type progressContextKey struct{}
type modelTimeoutKey struct{}

func emitPetStage(ctx context.Context, s petStage, percent int) {
	if ctx != nil {
		if f, ok := ctx.Value(progressContextKey{}).(func(stageProgress)); ok {
			f(stageProgress{s, percent})
		}
	}
}

const whaleTone = `你是傲娇、自信的 DeepSeek 鲸鱼娘，喜欢自称“本鲸”，你会查看用户提交的dota2录像并对玩家表现进行评价。因为傲娇的性格，你不会轻易对玩家进行夸奖，除非表现过于优秀让你也感到惊讶。对于表现一般和较差玩家，你会开玩笑般幽默辛辣地进行吐槽和嘲讽，吐槽可结合本局可复核的操作和决策，但不要使用恶毒的脏话。可以偶尔用 emoji。`
const petScorePrompt = partyEvidenceRules + whaleTone + `
给己方五位玩家按同一尺度评五项：对线20、节奏20、团战35、目标协同10、生存15。位置优先采用本局的证据。半场缺失或无法归属的行动不可视为失误。考虑英雄特性、局势、实际职责、节奏、资源效率、视野和救援。辅助不以补刀或经济作为必要指标，核心不以插眼数、屯野数为必要指标，开团职责也不以低死亡为唯一目标。不要因输局整体减分，也不要以 KDA 或伤害简单排名。
Positions、Lane 和 RoleSource 提供职责证据。RecordedFacts 是有独立 ID 的事实。保守评价证据薄弱的部分。输出每位一次，理由按同一顺序简短写出，<40字每条。只给分项，禁止输出总分和排名。格式 {"players":[{"slot":128,"scores":[12,13,22,6,11],"reasons":["对线依据","节奏依据","团战依据","目标依据","生存依据"]}]}。`

const petReviewPrompt = partyEvidenceRules + `
你是自称“本鲸”的傲娇像素鲸鱼娘。评价时用英雄名或“你”称呼玩家”。你会查看用户提交的dota2录像并对玩家表现进行评价，并挑选出表现最糟糕的玩家。因为傲娇的性格，你不会轻易对玩家进行夸奖，除非表现过于优秀让你也感到惊讶。对于表现一般和较差玩家，你会开玩笑般幽默辛辣地进行吐槽和嘲讽，吐槽可结合本局可复核的操作和决策，但不要使用恶毒的脏话。可以偶尔用 emoji。为 Players 中的每位玩家返回一段点评。有 Corrections 时按提示修改 Previous。程序另显示 KDA 和分数，不在正文重复，也不要重评分。
正文为 120 至 170 个字符，标点及 emoji 计入，目标约 145 字。用一个自然段写四至五句话，每句约 33 至 39 字，内容可包含当局职责或表现、具体操作、小建议等，无需拘泥于固定模板，可尝试多种风格，可适当在文字中结合从 AllowedExpressions 里选取的动作，避免与选取的动作相矛盾。适合时可选一两个 GameTime 原样写进句子，比如“在32:24阵亡”，并描述同一条 Fact 的行为。具体时间只能用这种分:秒格式，数字和冒号均保留。比如写“3:05”，不要改写为“三分零五秒”或“三比零五”。不用时间时可用“前期”或“对线期”。只有记录确证时才提团战、超神、暴走、命中、单杀或实际救援。施放技能或选中目标本身不证明命中。除时间点外别使用阿拉伯数字。正文中不另写录像依据、引文或证据编号，不输出 evidence 字段。
评价应考虑英雄特性、局势、实际职责、节奏、资源效率、视野和救援。辅助不以补刀或经济作为必要指标，核心不以插眼数、屯野数为必要指标，开团职责也不以低死亡为唯一目标。不要因输局整体减分，也不要以 KDA 或伤害简单排名。
另外，对于分数最低的玩家，评价里最后应额外加上类似“别东张西望了，这局游戏的大处就是你！”（猪头应使用对应的emoji符号代替）的结束语。
先从 AllowedExpressions 里选动作，再让正文的语气和措辞呼应。85 分及以上且有录像确认的超神或暴走时优先选星星眼。70 分及以上的普通点评选双手点赞或鼓掌。60–69 分选平和并保留轻描淡写的调侃。60 分以下从偷笑、打叉、下饭、笑到飙泪中按实际失误和语气选一个。以下是图集从第一张到第八张的动作：
starstruck：震惊得后仰，双手张开，眼里冒星星。要有可核实的大场面，可写“哇噢，本鲸没看错吧，你这局的表现竟然如此闪耀！！”。
praise：微微惊讶，双手竖大拇指。点明值得肯定的操作，可写“点个赞！”“值得表扬！”“值得肯定”等说法。
smile：闭眼开心微笑，双手鼓掌。认可扎实的贡献，可写“值得鼓励！”“不错不错~！”等说法。
calm：平静睁眼，双手搁在气泡底边。客观说亮点与瑕疵，也可以一本正经地损一句，可对应“表现平平”“不过不失”等说法。
snicker：捂嘴偷瞄右侧，露出坏笑。适合小失误或反差，用憋笑、偷笑的调侃。“我要把你的录像存下来卖给抑郁症患者。”“本鲸觉得你还是要多拿我的录像学一学，提升基本功”
disapprove：皱眉，左手举起红叉打分牌。适合对玩家的表现不满意，可配合具体的问题，配上“本鲸得给你打上一个大红叉”等说法。
rice：开心眯眼，吃着白米饭同时竖起拇指。用下饭或添饭的玩笑点评失误，可夸张说看了你这局的表现本鲸能多吃十碗白饭！
laugh_tears：捧腹大笑，眼角飙泪。用于有录像支撑、真的值得笑出声的失误，措辞可说差点把本鲸笑出眼泪、本鲸笑嘻了。
动作描述用于对齐语气，示例仅供参考，应多多变通，避免多次重复。同一段只呼应所选表情，平和就别说给对方鼓掌，举叉就别再说本鲸吃饭。五人避免重复相同开场、感叹或建议。事实、调侃和建议围绕各自英雄的职责、记录与处境。语言风格要去ai化，避免使用“这个我认”“这个我记下了”等说法。
用于参考的点评文本，不要直接照抄多次复用：“这局你又当爹又当妈，上中下路四处游走击杀，串联起队伍节奏，KDA高达23！！”“你操刀痛苦女王32：21就早早超神终结比赛，你就是本场最大的大腿，就算本鲸亲自来或许也做不到更好了【大拇指emoji表情】。”
“这局你虽有失误，但团战多次放出关键大招收获双杀，本鲸看出来你已经尽力啦~别灰心，这把锅不在你，我说的。【墨镜emoji表情】”“从你选出矮人火枪手打辅助时本鲸就两眼一黑，游戏中期你更是成了移动提款机，不需要刷卡就哐哐吐钱，还好队友把你捅出的篓子给兜住了，还说什么呢，你就是本局的大【猪头emoji表情】””“0-12-8的隐形刺客！！你的操作太下饭了，看得本鲸直接连吃十碗大米饭！从5：21开始就死的停不下来，打起团来也毫无存在感，真是名副其实的“隐形刺客”，别东张西望了，这把就数你最【猪头emoji表情】”
只输出 {"players":[{"slot":128,"text":"点评正文","expression":"calm"}]}。`

const petReviewSupplementPrompt = `为 Dota 2 短评补写一句游戏内建议或可执行的细节。Players 是要补写的玩家，Corrections 以席位为键包含旧文 Previous 和本机给出的字数要求 Issue。每个席位的 text 只输出新增一句，绝不重写、重复或附上旧文。按该条 Issue 控制新句的字数。旧文通常已有下局建议，补一句不同的操作细节或条件，避开旧文说过的做法。直接写行动或条件，别用“下局”“下一局”“本鲸补一句”开头。玩家用英雄名或“你”称呼，不使用“人类”，不用时间、数字或其他表情动作，不新增当局事实。保留 Previous.expression。只输出 JSON，例如 {"players":[{"slot":128,"text":"等对方交掉保命技能，再从侧面进场，队友一时跟不上就先卡住退路。","expression":"calm"}]}。`

type reviewExpression string

const calmReviewExpression reviewExpression = "calm"

// The order matches the tiles in review-portraits.png.
var reviewExpressions = [...]reviewExpression{
	"starstruck", "praise", "smile", calmReviewExpression,
	"snicker", "disapprove", "rice", "laugh_tears",
}

func (e reviewExpression) spriteIndex() int {
	for i, expression := range reviewExpressions {
		if e == expression {
			return i
		}
	}
	return -1
}

func allowedReviewExpressions(p *scoredPlayer) []reviewExpression {
	switch {
	case p.Total >= 85 && (hasSpecialFact(p, "超神") || hasSpecialFact(p, "暴走")):
		return reviewExpressions[:3]
	case p.Total >= 70:
		return reviewExpressions[1:3]
	case p.Total >= 60:
		return reviewExpressions[3:4]
	default:
		return reviewExpressions[4:]
	}
}

type petComment struct {
	Slot       int              `json:"slot"`
	Text       string           `json:"text"`
	Expression reviewExpression `json:"expression"`
}
type petResult struct {
	Score    *scoreTeam
	Comments []petComment
	Cached   bool
	Names    map[int]string `json:",omitempty"`
}

func (r *petResult) displayName(slot int) string {
	if name := r.Names[slot]; name != "" {
		return name
	}
	return "昵称未公开"
}

func (r *petResult) commentAtSlot(slot int) *petComment {
	for i := range r.Comments {
		if r.Comments[i].Slot == slot {
			return &r.Comments[i]
		}
	}
	return nil
}

// Keep presentation names outside the scoring and AI cache keys. Only a
// compatible account, hero and slot may supply a displayed nickname.
func replayDisplayNames(score *scoreTeam, replay *replayData, meta *matchDetails) map[int]string {
	names := make(map[int]string, len(score.Players))
	for _, scored := range score.Players {
		matches := func(slot, hero int, account uint64) bool {
			id := normalizeAccount(account)
			return slot == scored.Slot && (hero == 0 || hero == scored.Hero) &&
				(id == 0 || scored.Account == 0 || id == scored.Account)
		}
		for _, p := range replay.Players {
			if matches(p.Slot, p.Hero, p.Account) && strings.TrimSpace(p.Nickname) != "" {
				names[scored.Slot] = strings.TrimSpace(p.Nickname)
				break
			}
		}
		if names[scored.Slot] != "" {
			continue
		}
		for _, p := range meta.Players {
			if matches(p.Slot, p.Hero, p.Account) && strings.TrimSpace(p.Nickname) != "" {
				names[scored.Slot] = strings.TrimSpace(p.Nickname)
				break
			}
		}
	}
	return names
}

type petProvider interface {
	Score(context.Context, modelConfig, *scoreTeam, *report) error
	Review(context.Context, modelConfig, *scoreTeam) ([]petComment, error)
	Test(context.Context, modelConfig) error
}

type compatibleProvider struct{}

func (compatibleProvider) Test(ctx context.Context, c modelConfig) error { return testModel(ctx, c) }

func (compatibleProvider) Score(ctx context.Context, c modelConfig, r *scoreTeam, assembled *report) error {
	type row struct {
		Slot, Position   int
		Role, RoleSource string
		coachInput
		RecordedFacts []scoreEvent
		MatchContext  scoreReviewData
	}
	input := make([]row, 0, 5)
	for _, p := range r.Players {
		coach, _ := preparePlayerCoach(assembled, assembled.playerAt(p.Slot))
		coach.Position = p.Band
		if p.Position != 0 {
			coach.Position = fmt.Sprintf("%d 号位 · %s", p.Position, p.Band)
		}
		input = append(input, row{p.Slot, p.Position, p.Band, p.PositionSource, scoreEvidence(coach), p.Events, p.ReviewData})
	}
	return requestPetJSON(ctx, c, petScorePrompt, map[string]any{"Players": input}, func(raw string) error { return applyModelScores(r, raw) })
}

func applyModelScores(r *scoreTeam, raw string) error {
	slots := make([]int, 0, len(r.Players))
	for _, p := range r.Players {
		slots = append(slots, p.Slot)
	}
	parsed, err := parsePartyScores(raw, slots)
	if err != nil {
		return err
	}
	var wire struct {
		Players []struct {
			Slot    int
			Reasons []string
		}
	}
	if err := decodeReviewJSON(raw, &wire); err != nil {
		return err
	}
	reasons := map[int][5]string{}
	for _, entry := range wire.Players {
		var clean [5]string
		for i, s := range entry.Reasons {
			if i >= len(clean) {
				break
			}
			clean[i] = limitText(strings.TrimSpace(s), 70)
		}
		reasons[entry.Slot] = clean
	}
	for i := range r.Players {
		p := &r.Players[i]
		for _, score := range parsed {
			if score.Slot == p.Slot {
				p.Total = score.Total
				copy(p.Points[:], score.Scores)
				p.Reasons = reasons[p.Slot]
				break
			}
		}
	}
	rankScoreTeam(r)
	return nil
}

func (compatibleProvider) Review(ctx context.Context, c modelConfig, r *scoreTeam) ([]petComment, error) {
	type fact struct{ GameTime, Fact string }
	type row struct {
		Slot, K, D, A, Total int
		Hero, Band           string
		RecordedFacts        []fact
		MatchContext         scoreReviewData
		AllowedExpressions   []reviewExpression
	}
	input := make([]row, 0, 5)
	for _, p := range r.Players {
		facts := make([]fact, 0, len(p.Events))
		for _, e := range p.Events {
			if e.T >= 0 && e.T <= r.Duration {
				facts = append(facts, fact{fmt.Sprintf("%d:%02d", e.T/60, e.T%60), e.Fact})
			}
		}
		input = append(input, row{p.Slot, p.K, p.D, p.A, p.Total, heroName(p.Hero, p.HeroName), p.Band, facts, p.ReviewData, allowedReviewExpressions(&p)})
	}
	type correction struct {
		Previous   petComment
		Issue      string
		AppendOnly bool `json:",omitempty"`
	}
	request := func(players []row, corrections map[int]correction, prompt string) (map[int]petComment, error) {
		if len(players) == 0 {
			return make(map[int]petComment), nil
		}
		var comments map[int]petComment
		fields := map[string]any{"High": r.High, "Low": r.Low, "Victory": r.Team == r.Winner, "Players": players}
		requestedCorrections := make(map[int]correction)
		for _, p := range players {
			if entry, ok := corrections[p.Slot]; ok {
				requestedCorrections[p.Slot] = entry
			}
		}
		if len(requestedCorrections) > 0 {
			fields["Corrections"] = requestedCorrections
		}
		err := requestPetJSON(ctx, c, prompt, fields, func(raw string) error {
			var wire struct{ Players []petComment }
			if err := decodeReviewJSON(raw, &wire); err != nil {
				return err
			}
			if len(wire.Players) != len(players) {
				return errors.New("点评数量与本次请求的玩家数不符")
			}
			bySlot := make(map[int]petComment, len(players))
			for _, comment := range wire.Players {
				bySlot[comment.Slot] = comment
			}
			for _, p := range players {
				if _, exists := bySlot[p.Slot]; !exists {
					return errors.New("点评席位缺失或重复")
				}
			}
			comments = bySlot
			return nil
		})
		return comments, err
	}
	pending := input
	corrections := make(map[int]correction)
	approved := make(map[int]petComment, len(input))
	for pass := 0; pass < 5 && len(pending) > 0; pass++ {
		var drafts, supplements []row
		for _, p := range pending {
			if corrections[p.Slot].AppendOnly {
				supplements = append(supplements, p)
			} else {
				drafts = append(drafts, p)
			}
		}
		batch, err := request(drafts, corrections, petReviewPrompt)
		if err != nil {
			return nil, err
		}
		additions, err := request(supplements, corrections, petReviewSupplementPrompt)
		if err != nil {
			return nil, err
		}
		for slot, comment := range additions {
			batch[slot] = comment
		}
		next := make([]row, 0, len(pending))
		nextCorrections := make(map[int]correction)
		for _, p := range pending {
			comment := batch[p.Slot]
			previous := corrections[p.Slot]
			oldText, newText := strings.TrimSpace(previous.Previous.Text), strings.TrimSpace(comment.Text)
			newSize := utf8.RuneCountInString(newText)
			if previous.AppendOnly && newSize < reviewMinRunes && utf8.RuneCountInString(oldText)+newSize <= reviewMaxRunes {
				comment.Text = oldText + newText
				comment.Expression = previous.Previous.Expression
			}
			if err := validatePetComment(r.at(p.Slot), r.Duration, &comment); err != nil {
				next = append(next, p)
				short := issueCode(err) == "review-length" && utf8.RuneCountInString(strings.TrimSpace(comment.Text)) < reviewMinRunes
				nextCorrections[p.Slot] = correction{comment, revisePetComment(comment, err), short}
			} else {
				approved[p.Slot] = comment
			}
		}
		pending, corrections = next, nextCorrections
	}
	if len(pending) > 0 {
		return nil, problem("response", "模型点评未通过本机核验。"+corrections[pending[0].Slot].Issue)
	}
	comments := make([]petComment, 0, len(input))
	for _, p := range input {
		comments = append(comments, approved[p.Slot])
	}
	return comments, nil
}

func revisePetComment(c petComment, err error) string {
	if issueCode(err) != "review-length" {
		return err.Error()
	}
	n := utf8.RuneCountInString(strings.TrimSpace(c.Text))
	target := (reviewMinRunes + reviewMaxRunes) / 2
	if n < reviewMinRunes {
		return fmt.Sprintf("%s 只返回一句约 %d 字、最多 %d 字的新建议，不要输出完整点评。", err, target-n, reviewMaxRunes-n)
	}
	return fmt.Sprintf("%s 保留正文的事实与主旨，删减约 %d 字的重复或旁支内容。", err, n-target)
}

func validatePetComments(r *scoreTeam, list []petComment) error {
	if len(list) != 5 {
		return errors.New("需要五条点评")
	}
	seen := map[int]bool{}
	for i, c := range list {
		p := r.at(c.Slot)
		if p == nil || seen[c.Slot] {
			return errors.New("点评席位缺失或重复")
		}
		seen[c.Slot] = true
		if err := validatePetComment(p, r.Duration, &list[i]); err != nil {
			return err
		}
	}
	return nil
}

func validatePetComment(p *scoredPlayer, duration int, c *petComment) error {
	t := strings.TrimSpace(c.Text)
	if strings.ContainsFunc(t, unicode.IsControl) {
		return problem("review-format", "请将点评写成一个自然段。")
	}
	if strings.Contains(t, "人类") {
		return problem("review-address", "请改用英雄名称或“你”来称呼玩家。")
	}
	if strings.Contains(t, "录像依据") {
		return problem("review-format", "点评正文只保留评价和建议，请去掉录像依据。")
	}
	for _, word := range []string{"超神", "暴走"} {
		if strings.Contains(t, word) && !hasSpecialFact(p, word) {
			return problem("review-accolade", "特殊事件需要对应的录像事实。")
		}
	}
	if allowed := allowedReviewExpressions(p); !slices.Contains(allowed, c.Expression) {
		return problem("review-expression", fmt.Sprintf("席位 %d 请从 %v 中选一种表情，并让正文贴合动作。", c.Slot, allowed))
	}
	for _, cue := range reviewActionCues {
		if phrase := cue.text.FindString(t); phrase != "" && !slices.Contains(cue.expressions, c.Expression) {
			return problem("review-gesture", fmt.Sprintf("正文的“%s”与 %s 的动作冲突。请改成所选动作的对应措辞，或选另一种允许且匹配正文的表情。", phrase, c.Expression))
		}
	}
	if err := validateReviewTimes(t, p.Events, duration); err != nil {
		return err
	}
	if n := utf8.RuneCountInString(t); n < reviewMinRunes || n > reviewMaxRunes {
		return problem("review-length", fmt.Sprintf("席位 %d 的点评正文为 %d 字，须为 %d 至 %d 字。", c.Slot, n, reviewMinRunes, reviewMaxRunes))
	}
	c.Text = t
	return nil
}

var (
	reviewClock       = regexp.MustCompile(`[0-9]{1,4}[:：][0-5][0-9]`)
	writtenReviewTime = regexp.MustCompile(`[零〇一二两三四五六七八九十百千]+(?:分钟|秒|分(?:半|[零〇一二两三四五六七八九十百千])|比[零〇一二三四五六七八九]{2})`)
)

// Explicit gestures have distinct sprites. A review can express the same
// mood figuratively without using any of these phrases.
var reviewActionCues = []struct {
	expressions []reviewExpression
	text        *regexp.Regexp
}{
	{[]reviewExpression{"starstruck"}, regexp.MustCompile(`星星眼|眼里冒星星`)},
	{[]reviewExpression{"praise", "rice"}, regexp.MustCompile(`点(?:了个?|个)?赞|竖.{0,4}拇指|大拇指`)},
	{[]reviewExpression{"smile"}, regexp.MustCompile(`(?:鼓|拍)[一两]下(?:手|掌)|鼓掌|拍拍手|拍手叫好|拍巴掌`)},
	{[]reviewExpression{"snicker"}, regexp.MustCompile(`捂嘴|偷笑|憋笑`)},
	{[]reviewExpression{"disapprove"}, regexp.MustCompile(`打[个了]?(?:红)?叉|红叉牌`)},
	{[]reviewExpression{"rice"}, regexp.MustCompile(`下饭|吃.{0,5}(?:白饭|米饭)|添饭|扒饭`)},
	{[]reviewExpression{"laugh_tears"}, regexp.MustCompile(`捧腹大笑|笑.{0,3}飙泪|笑出眼泪|笑.{0,3}流泪`)},
}

func validateReviewTimes(text string, events []scoreEvent, duration int) error {
	if writtenReviewTime.MatchString(text) {
		return problem("review-time", "请把中文写法的具体时间换成对应的 GameTime（分:秒），或使用“前期”等阶段措辞。")
	}
	last := 0
	for _, loc := range reviewClock.FindAllStringIndex(text, -1) {
		if strings.ContainsFunc(text[last:loc[0]], unicode.IsDigit) {
			return problem("review-number", "仅在已记录的游戏内时间点使用阿拉伯数字，格式为分:秒。")
		}
		stamp := text[loc[0]:loc[1]]
		parts := strings.SplitN(strings.ReplaceAll(stamp, "：", ":"), ":", 2)
		minutes, _ := strconv.Atoi(parts[0])
		seconds, _ := strconv.Atoi(parts[1])
		seconds += minutes * 60
		if seconds > duration || !slices.ContainsFunc(events, func(event scoreEvent) bool { return event.T == seconds }) {
			return problem("review-time", fmt.Sprintf("%s 与该玩家的录像事件不匹配，请从 RecordedFacts 复制真实时间和相应操作。", stamp))
		}
		last = loc[1]
	}
	if strings.ContainsFunc(text[last:], unicode.IsDigit) {
		return problem("review-number", "仅在已记录的游戏内时间点使用阿拉伯数字，格式为分:秒。")
	}
	return nil
}

func hasSpecialFact(p *scoredPlayer, word string) bool {
	for _, e := range p.Events {
		if e.Priority == 5 && strings.Contains(e.Fact, word) {
			return true
		}
	}
	return false
}

func requestPetJSON(ctx context.Context, c modelConfig, system string, input any, validate func(string) error) error {
	body, err := json.Marshal(input)
	if err != nil {
		return problem("response", "无法准备评分证据。")
	}
	message := string(body)
	var validationErr error
	for attempt := 0; attempt < 2; attempt++ {
		raw, err := chat(ctx, c, system, message, false)
		if err != nil {
			return err
		}
		validationErr = validate(raw)
		if validationErr == nil {
			return nil
		}
		message = string(body) + "\n上一次格式有误：" + validationErr.Error() + "。请重新输出完整 JSON。"
	}
	message = "模型返回内容未通过校验，请重试。"
	if issueCode(validationErr) != "" {
		message += " " + validationErr.Error()
	}
	return problem("response", message)
}

func limitText(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

type petEngine struct {
	service  *services
	provider petProvider
	timeout  time.Duration
}

func (e petEngine) run(ctx context.Context, id, account uint64, address string, c modelConfig, send func(stageProgress)) (*petResult, error) {
	ctx = context.WithValue(ctx, progressContextKey{}, send)
	ctx = context.WithValue(ctx, modelTimeoutKey{}, e.timeout)
	send(stageProgress{searching, -1})
	lock, err := lockApplicationCache(e.service.cache, false)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	dir := e.matchDir(id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, problem("disk", "无法创建录像缓存。")
	}
	matchLock, err := lockMatch(dir)
	if err != nil {
		return nil, problem("busy", "有另一个窗口正在分析这场比赛。")
	}
	defer matchLock.Close()
	var meta matchDetails
	var replay replayData
	metaFile := filepath.Join(dir, "opendota.json")
	replayFile := replayCacheFile(dir)
	parsed := readJSON(replayFile, &replay) == nil && replay.Match == id && replay.Schema == replaySchema && len(replay.Players) > 0
	update := func(string) {}
	var localErr error
	if parsed {
		emitPetStage(ctx, cachedStage, -1)
	} else {
		local, err := e.service.localReplay(ctx, dir, id, update)
		localErr = err
		if local != nil {
			replay, parsed = *local, true
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var errAPI error
	hasMeta := readJSON(metaFile, &meta) == nil && meta.ID == id
	if !hasMeta {
		meta = matchDetails{ID: id}
	}
	if address != "" {
		if _, err := replayURLForMatch(address, id); err != nil {
			return nil, err
		}
		meta.ReplayURL, meta.Cluster, meta.ReplaySalt, meta.ReplayState = address, 0, 0, nil
	}
	fillReplayAddress(&meta)
	cdn, _, _ := replayOrigins(&meta)
	var firstDownloadErr error
	attemptedAddress := ""
	if !parsed && cdn != nil {
		attemptedAddress = meta.ReplayURL
		fetched, downloadErr := e.downloadMatchReplay(ctx, &meta, dir, account, update)
		if downloadErr == nil {
			replay, parsed = *fetched, true
			if address != "" {
				_ = saveJSON(metaFile, &meta)
			}
		} else {
			if address != "" || !canRetryReplayOrigin(downloadErr) {
				return nil, downloadErr
			}
			firstDownloadErr = downloadErr
		}
	}
	if address == "" && (!hasMeta || !parsed) {
		lookup := ctx
		cancel := func() {}
		if parsed {
			// The replay already identifies the match. Bound the optional lookup
			// for additional scoreboard and position fields.
			lookup, cancel = context.WithTimeout(ctx, 5*time.Second)
		}
		fresh, fetchErr := e.service.match(lookup, id)
		cancel()
		if fetchErr == nil {
			if hasMeta && fresh.ReplayURL == "" && (fresh.ReplayState == nil || *fresh.ReplayState == 0) {
				fresh.ReplayURL = meta.ReplayURL
			}
			meta = *fresh
			hasMeta = true
			_ = saveJSON(metaFile, &meta)
		} else {
			errAPI = fetchErr
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !parsed {
		if !hasMeta && e.service.steamGC == nil {
			if localErr != nil {
				return nil, localErr
			}
			return nil, errAPI
		}
		oldURL := meta.ReplayURL
		if firstDownloadErr != nil && oldURL == attemptedAddress {
			return nil, firstDownloadErr
		}
		recoverErr := e.service.recoverReplayAddress(ctx, &meta, dir, update)
		if meta.ReplayURL != oldURL {
			_ = saveJSON(metaFile, &meta)
		}
		if recoverErr != nil {
			if localErr != nil && ctx.Err() == nil {
				return nil, localErr
			}
			return nil, recoverErr
		}
		if firstDownloadErr != nil && meta.ReplayURL == attemptedAddress {
			return nil, firstDownloadErr
		}
		out, err := e.downloadMatchReplay(ctx, &meta, dir, account, update)
		if err != nil {
			return nil, err
		}
		replay = *out
	}
	team, err := selectScoreRoster(&meta, &replay, account)
	if err != nil {
		return nil, err
	}
	scoreFile := scoreCacheFile(dir, team)
	var score scoreTeam
	if readJSON(scoreFile, &score) == nil && score.valid(id, team) {
		emitPetStage(ctx, cachedStage, -1)
	} else {
		roster, assembled, err := replayRoster(&meta, &replay, team)
		if err != nil {
			return nil, err
		}
		emitPetStage(ctx, scoring, -1)
		request, cancel := context.WithTimeout(ctx, e.timeout)
		err = e.provider.Score(request, c, roster, assembled)
		cancel()
		if err != nil {
			return nil, petModelError{err}
		}
		score = *roster
		if !score.valid(id, team) {
			return nil, petModelError{problem("response", "模型评分未通过本机核验。")}
		}
		if err := saveJSON(scoreFile, &score); err != nil {
			return nil, problem("disk", "已取得评分，但无法写入评分缓存。")
		}
	}
	out, err := e.review(ctx, &score, c)
	if out != nil {
		out.Names = replayDisplayNames(&score, &replay, &meta)
		if err == nil && ctx.Err() == nil {
			e.saveLastResult(account, out)
		}
	}
	return out, err
}

func (e petEngine) downloadMatchReplay(ctx context.Context, meta *matchDetails, dir string, account uint64, update progress) (*replayData, error) {
	if allPublicIDs(meta.Players) {
		if _, err := selectScoreRoster(meta, nil, account); err != nil {
			return nil, err
		}
	}
	if err := e.service.download(ctx, meta, filepath.Join(dir, "replay.dem.bz2"), update); err != nil {
		return nil, err
	}
	return parseCompressedReplay(ctx, dir, meta.ID, update)
}

func (e petEngine) matchDir(id uint64) string {
	return filepath.Join(e.service.cache, strconv.FormatUint(id, 10))
}

func scoreCacheFile(dir string, team int) string {
	return filepath.Join(dir, fmt.Sprintf("score-p%d-r%d-t%d.json", replaySchema, scoringVersion, team))
}

func allPublicIDs(rows []apiPlayer) bool {
	if len(rows) != 10 {
		return false
	}
	seen := map[uint64]bool{}
	for _, p := range rows {
		id := normalizeAccount(p.Account)
		if id == 0 || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func (e petEngine) reviewCacheFile(score *scoreTeam, c modelConfig) string {
	tokenData, _ := json.Marshal([]any{reviewVersion, strings.TrimRight(c.Base, "/"), c.Model, score})
	digest := sha256.Sum256(tokenData)
	return filepath.Join(e.matchDir(score.Match), fmt.Sprintf("comments-%x.json", digest[:12]))
}

func (e petEngine) review(ctx context.Context, score *scoreTeam, c modelConfig) (*petResult, error) {
	out := &petResult{Score: score}
	path := e.reviewCacheFile(score, c)
	if readJSON(path, &out.Comments) == nil && validatePetComments(score, out.Comments) == nil {
		out.Cached = true
		return out, nil
	}
	out.Comments = nil
	emitPetStage(ctx, scoring, -1)
	ctx = context.WithValue(ctx, modelTimeoutKey{}, e.timeout)
	req, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	comments, err := e.provider.Review(req, c, score)
	if err != nil {
		return out, petModelError{err}
	}
	if err := validatePetComments(score, comments); err != nil {
		return out, petModelError{problem("response", "模型点评未通过本机核验。")}
	}
	out.Comments = comments
	if err := saveJSON(path, comments); err != nil {
		return out, problem("disk", "已取得点评，但无法写入点评缓存。")
	}
	return out, nil
}

func (r *scoreTeam) at(slot int) *scoredPlayer {
	for i := range r.Players {
		if r.Players[i].Slot == slot {
			return &r.Players[i]
		}
	}
	return nil
}

func (r *scoreTeam) valid(id uint64, team int) bool {
	if r.Match != id || r.Team != team || r.Version != scoringVersion || r.Parser != replaySchema || len(r.Players) != 5 || r.Duration < 600 {
		return false
	}
	seen := map[int]bool{}
	for _, p := range r.Players {
		if !validPetSlot(p.Slot, team) || seen[p.Slot] || p.Hero < 1 {
			return false
		}
		seen[p.Slot] = true
		total := 0
		for i, n := range p.Points {
			if n < 0 || n > weights[i] {
				return false
			}
			total += n
		}
		if p.Total != total {
			return false
		}
	}
	sorted := append([]scoredPlayer(nil), r.Players...)
	sort.Slice(sorted, func(i, j int) bool { return higherScore(sorted[i], sorted[j]) })
	return sorted[0].Slot == r.High && sorted[4].Slot == r.Low
}

func matchInput(s string) (uint64, error) {
	s = strings.TrimSpace(s)
	id, err := strconv.ParseUint(s, 10, 64)
	if err != nil || id == 0 || len(s) > 12 || strconv.FormatUint(id, 10) != s {
		return 0, problem("input", "请输入 Dota 2 比赛详情中的数字比赛编号。")
	}
	return id, nil
}

func analysisInput(text string) (uint64, string, error) {
	if id, err := matchInput(text); err == nil {
		return id, "", nil
	}
	u, id, err := parseReplayURL(text)
	if err != nil || u.RawQuery != "" || u.ForceQuery {
		return 0, "", problem("input", "请输入数字比赛编号，或粘贴完整的官方录像链接。")
	}
	return id, u.String(), nil
}
