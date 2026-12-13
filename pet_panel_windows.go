//go:build windows

package main

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	fieldAccount = 110 + iota
	fieldMatch
	fieldKey
	fieldBase
	fieldModel
	fieldTimeout
	fieldScale
	fieldTop
	fieldSpeed
	fieldSleep
	fieldSound
	fieldVolume
	fieldStatus
	fieldCacheSize
	fieldTitle
	fieldRecentPage
	fieldGCURL
	fieldGCKey
)

const (
	quickPanelHeight = 30
	quickPanelGap    = 6
	quickPanelCorner = 10
	quickPanelFont   = 12
	quickMatchHint   = "输入比赛编号或录像链接"
	inputHintBase    = 700
)

const (
	btnSubmit = 230 + iota
	btnClose
	btnMask
	btnTabUser
	btnTabAI
	btnTabPet
	btnTabReplay
	btnTabStorage
	btnTabAbout
	btnVerify
	btnReset
	btnTest
	btnHome
	btnCache
	btnClearCache
	btnLog
	btnExport
	btnRecentRefresh
	btnRecentPrev
	btnRecentNext
)

type petPanel struct {
	hwnd, brush, editBrush                                                       uintptr
	settingsEditBrush, settingsTitleBrush, settingsBodyBrush, settingsFrameBrush uintptr
	fields                                                                       map[int]uintptr
	inputFrames                                                                  []settingsInputFrame
	backdrop                                                                     pixelSurface
	width, height, scale                                                         int
	page                                                                         string
	masked                                                                       bool
	recent                                                                       []recentMatch
	recentPage                                                                   int
}

func (q *petPanel) text(id int) string {
	h := q.fields[id]
	if h == 0 {
		return ""
	}
	n := min(3072, int(w32("GetWindowTextLengthW", h)))
	buf := make([]uint16, n+1)
	w32("GetWindowTextW", h, addr(&buf[0]), uintptr(len(buf)))
	return syscall.UTF16ToString(buf)
}

func (p *petWindow) panelStatus(s string) {
	if p.panel.page == "quick" && s != "" {
		p.notify(s)
		p.render(time.Now(), true)
		return
	}
	if h := p.panel.fields[fieldStatus]; h != 0 {
		w32("SetWindowTextW", h, addr(utf16(s)))
	}
}

func (p *petWindow) showOnboarding() {
	step := 0
	page := "intro-account"
	if p.cfg.Account != 0 {
		step, page = 1, "intro-match"
	}
	if p.cfg.Account != 0 && p.cfg.PendingMatch != 0 {
		step, page = 2, "intro-key"
	}
	p.notify(onboardingLines[step])
	p.openPanel(page, true)
}

func (p *petWindow) closePanel() {
	q := &p.panel
	if q.hwnd != 0 {
		hwnd := q.hwnd
		q.hwnd = 0
		q.fields = nil
		q.inputFrames = nil
		q.page = ""
		w32("DestroyWindow", hwnd)
	}
	q.backdrop.close()
	q.recent, q.recentPage = nil, 0
	p.details = false
	p.hideInputAt = time.Time{}
}

func (p *petWindow) openPanel(page string, focus bool) {
	if p.panelBusy {
		return
	}
	p.closePanel()
	p.lastAction = time.Now()
	q := &p.panel
	q.page = page
	work, dpi := monitorAt(winPoint(p.anchor))
	w, h := 452, 294
	switch page {
	case "quick":
		actor := p.desktopActor(work, idle)
		w, h = min(188, p.quickWidthLimit(actor)*9*96/(10*dpi), max(1, work.Dx()-8)*96/dpi), quickPanelHeight
		if w < 55 || actor.Max.Y+panelPixels(quickPanelGap+h+1, dpi) > work.Max.Y {
			q.page = ""
			return
		}
	case "intro-account", "intro-match", "intro-key":
		w, h = 425, 156
	case "ai":
		w, h = 500, 389
	case "pet":
		w, h = 500, 348
	case "user":
		w, h = 500, 282
	case "replay":
		w, h = 500, 313
	case "storage", "about":
		w, h = 500, 283
	case "details":
		w, h = 481, 301
	case "recent":
		w, h = 550, 369
	}
	q.width, q.height = w, h
	q.scale = min(dpi, work.Dx()*96/(w+10), work.Dy()*96/(h+10))
	q.fields = map[int]uintptr{}
	q.masked = true
	style := uintptr(wsPopup | 0x00800000)
	if q.themedInputs() {
		style = wsPopup | 0x02000000 // WS_CLIPCHILDREN
	}
	q.hwnd = createWindow(0x10080, panelClass, petPanelTitle(page), style, p.anchor.X, p.anchor.Y, q.px(w), q.px(h), p.hwnd, 0, p.instance)
	if q.hwnd == 0 {
		q.page = ""
		return
	}
	if page == "quick" {
		diameter := uintptr(q.px(quickPanelCorner * 2))
		region := g32("CreateRoundRectRgn", 0, 0, uintptr(q.px(w)+1), uintptr(q.px(h)+1), diameter, diameter)
		if region != 0 && w32("SetWindowRgn", q.hwnd, region, 0) == 0 {
			g32("DeleteObject", region)
		}
	}
	if page == "details" {
		p.details = true
	}
	if page == "quick" {
		p.edit(fieldMatch, "", quickMatchHint, 4, 1, w-34, 28, false)
		p.control(btnSubmit, "分析录像", w-29, 4, 24, 22)
	} else if q.settingsPage() {
		p.settingsPanel(page)
	} else if strings.HasPrefix(page, "intro-") {
		p.introPanel(page)
	} else if page == "details" {
		p.label(0, petPanelTitle(page), 14, 9, w-90, 23)
		p.control(btnClose, "关闭", w-67, 8, 52, 25)
		p.detailsPanel()
	} else if page == "recent" {
		p.recentPanel()
	}
	p.repositionPanel()
	if q.hwnd == 0 {
		return
	}
	p.makeTop()
	show := uintptr(4)
	if focus {
		show = 5
	}
	if !p.windowLayer.hide {
		w32("ShowWindow", q.hwnd, show)
	}
	if focus && !p.windowLayer.hide {
		w32("SetForegroundWindow", q.hwnd)
		for _, id := range []int{fieldAccount, fieldMatch, fieldKey, fieldBase, fieldScale, fieldGCURL, btnClose} {
			if h := q.fields[id]; h != 0 {
				w32("SetFocus", h)
				break
			}
		}
	}
	if page == "storage" {
		p.computeCacheSize()
	}
	if page == "recent" {
		p.refreshRecent()
	}
}

func petPanelTitle(page string) string {
	switch page {
	case "intro-account":
		return "①  Steam 用户 ID"
	case "intro-match":
		return "②  第一次复盘"
	case "intro-key":
		return "③  白米饭补给"
	case "quick":
		return "提交录像"
	case "details":
		return "本场" + scoreDetailsLabel
	case "recent":
		return "最近公开比赛"
	}
	return "鲸鱼娘设置"
}

func panelPixels(n, dpi int) int { return (n*dpi + 48) / 96 }

func (q *petPanel) px(n int) int { return panelPixels(n, q.scale) }

func (p *petWindow) quickWidthLimit(actor image.Rectangle) int {
	track := p.art.tracks[idle]
	return 2 * max(1, actor.Dx()*p.art.idleVisibleWidth/track.Width-1)
}

func (p *petWindow) submitQuickOnEnter(m winMessage) bool {
	q := &p.panel
	if q.page != "quick" || m.message != wmKeyDown || m.w != 13 || m.hwnd != q.fields[fieldMatch] {
		return false
	}
	p.submitPanel()
	return true
}

func (p *petWindow) repositionPanel() {
	q := &p.panel
	if q.hwnd == 0 {
		return
	}
	work, dpi := monitorAt(winPoint(p.anchor))
	size := image.Pt(q.px(q.width), q.px(q.height))
	if q.page == "quick" {
		actor := p.desktopActor(work, idle)
		x := actor.Min.X + (actor.Dx()-size.X)/2
		y := actor.Max.Y + panelPixels(quickPanelGap, dpi)
		if y+size.Y > work.Max.Y {
			p.closePanel()
			return
		}
		x = max(work.Min.X, min(x, work.Max.X-size.X))
		w32("SetWindowPos", q.hwnd, 0, uintptr(x), uintptr(y), uintptr(size.X), uintptr(size.Y), 0x14)
		return
	}
	half := 32 * max(1, p.cfg.Scale*dpi/96)
	ideal := p.anchor.Add(image.Pt(-size.X/2, 8))
	if ideal.Y+size.Y > work.Max.Y || size.Y > 180 {
		ideal = image.Pt(p.anchor.X-half-size.X-15, p.anchor.Y-size.Y)
		if ideal.X < work.Min.X && p.anchor.X+half+15+size.X < work.Max.X {
			ideal.X = p.anchor.X + half + 15
		}
		if ideal.X < work.Min.X {
			ideal = image.Pt(p.anchor.X-size.X/2, p.anchor.Y-2*half-size.Y-12)
		}
	}
	pos := clampPoint(ideal, size, work)
	w32("SetWindowPos", q.hwnd, 0, uintptr(pos.X), uintptr(pos.Y), uintptr(size.X), uintptr(size.Y), 0x14)
}

func (p *petWindow) native(id int, class, text string, style uintptr, x, y, w, h int) uintptr {
	q := &p.panel
	handle := createWindow(0, class, text, style|wsChild|wsVisible, q.px(x), q.px(y), q.px(w), q.px(h), q.hwnd, uintptr(id), p.instance)
	if id != 0 {
		q.fields[id] = handle
	}
	w32("SendMessageW", handle, 0x0030, p.font(q.px(14), 500), 1)
	return handle
}
func (p *petWindow) label(id int, text string, x, y, w, h int) {
	p.native(id, "STATIC", text, 0, x, y, w, h)
}
func (p *petWindow) control(id int, name string, x, y, w, h int) {
	p.native(id, "BUTTON", name, wsTab|0xb, x, y, w, h)
}
func (p *petWindow) edit(id int, value, cue string, x, y, w, h int, mask bool) {
	q := &p.panel
	style := uintptr(wsTab | 0x04000000 | 0x0080) // clip siblings, auto-scroll
	if mask {
		style |= 0x0020
	}
	pad := 9
	if q.page == "quick" {
		pad = 5
	}
	fx, fy, fw, fh := x+pad, y+6, w-pad*2, h-11
	control := p.native(id, "EDIT", value, style, fx, fy, fw, fh)
	w32("SendMessageW", control, 0x00c5, 1024, 0)
	frame := settingsInputFrame{hwnd: control, area: q.pixelRect(x, y, w, h)}
	if cue != "" {
		font := q.px(14)
		if q.page == "quick" {
			font = q.px(quickPanelFont)
			for font > q.px(10) && p.dialogueLayout(cue, 4096, font).widest > q.px(fw) {
				font--
			}
			w32("SendMessageW", control, 0x0030, p.font(font, 500), 1)
		}
		frame.hint = p.native(inputHintBase+id, "STATIC", cue, 0x0100|0x0200|0x4000, fx, fy, fw, fh)
		w32("SendMessageW", frame.hint, 0x0030, p.font(font, 500), 1)
		w32("SetWindowPos", frame.hint, 0, 0, 0, 0, 0, 0x13)
	}
	q.inputFrames = append(q.inputFrames, frame)
	q.syncInputHints()
}
func (p *petWindow) introPanel(page string) {
	w := p.panel.width
	id := fieldAccount
	k := "account"
	if page == "intro-match" {
		id, k = fieldMatch, "match"
	}
	if page == "intro-key" {
		id, k = fieldKey, "key"
	}
	p.settingsLabel(fieldTitle, petPanelTitle(page), 62, 18, w-134, 30, 19, 700)
	p.control(btnClose, "关闭", w-76, 17, 53, 30)
	size := w - 52
	if id == fieldKey {
		size -= 84
	}
	cue := hints[k]
	if id == fieldMatch {
		cue = quickMatchHint
	}
	p.edit(id, "", cue, 26, 68, size, 32, id == fieldKey)
	if id == fieldKey {
		p.control(btnMask, "显示", w-104, 68, 78, 32)
	}
	p.control(btnSubmit, "确认", w-120, 113, 94, 29)
	p.settingsLabel(fieldStatus, "", 26, 111, w-159, 39, 13, 500)
	if id == fieldKey {
		if key, _ := petLoadKey(p.cfg.Base); key != "" {
			p.panelStatus("留空可验证并沿用本机凭据。")
		}
	}
}

var settingsTabs = [...]struct{ page, label string }{
	{"user", "用户"}, {"ai", "AI"}, {"pet", "桌宠"}, {"replay", "录像"}, {"storage", "缓存"}, {"about", "关于"},
}

func (p *petWindow) settingsPanel(page string) {
	w, h := p.panel.width, p.panel.height
	p.settingsLabel(fieldTitle, petPanelTitle(page), 62, 18, w-134, 30, 20, 700)
	p.control(btnClose, "关闭", w-76, 17, 53, 30)
	for i, t := range settingsTabs {
		p.control(btnTabUser+i, t.label, 17+i*(w-34)/len(settingsTabs), 64, (w-34)/len(settingsTabs)-4, 31)
	}
	switch page {
	case "user":
		id := ""
		if p.cfg.Account != 0 {
			id = strconv.FormatUint(p.cfg.Account, 10)
		}
		p.settingsRow(fieldAccount, "Steam ID", id, hints["account"], 124)
		p.settingsLabel(0, "支持数字好友码或 SteamID64。", 26, 164, w-52, 22, 13, 500)
		p.control(btnVerify, "验证公开战绩", 26, 197, 125, 33)
		p.control(btnReset, "重置首次引导", 159, 197, 119, 33)
		p.control(btnSubmit, "保存账号", w-126, 197, 100, 33)
	case "ai":
		p.settingsRow(fieldBase, "Base URL", p.cfg.Base, defaultBase, 120)
		p.settingsRow(fieldModel, "模型", p.cfg.Model, defaultModel, 160)
		p.settingsLabel(0, "API Key", 26, 206, 104, 23, 14, 500)
		p.edit(fieldKey, "", "留空使用本机已保存凭据", 143, 200, w-235, 32, true)
		p.control(btnMask, "显示", w-84, 200, 58, 32)
		p.settingsRow(fieldTimeout, "超时 / 秒", strconv.Itoa(p.cfg.TimeoutSeconds), "10–300", 240)
		provider := "OpenAI 兼容服务"
		if isDeepSeekBase(p.cfg.Base) {
			provider = "DeepSeek"
		}
		p.settingsLabel(0, "当前服务  "+provider, 26, 283, w-52, 22, 13, 500)
		p.control(btnTest, "测试连接", 26, 310, 110, 32)
		p.control(btnSubmit, "验证并保存", w-150, 310, 124, 32)
	case "pet":
		p.settingsPetFields()
		p.control(btnHome, "恢复默认位置", 26, 269, 125, 32)
		p.control(btnSubmit, "保存桌宠设置", w-158, 269, 132, 32)
	case "replay":
		p.settingsRow(fieldGCURL, "Steam GC 地址", p.cfg.ReplayGCURL, "http://127.0.0.1:5700", 120)
		p.settingsLabel(0, "服务密钥", 26, 166, 104, 23, 14, 500)
		p.edit(fieldGCKey, "", "留空使用该地址的已保存密钥", 143, 160, w-235, 32, true)
		p.control(btnMask, "显示", w-84, 160, 58, 32)
		p.settingsLabel(0, "OpenDota 缺少录像地址时使用。清空地址可停用。", 26, 199, w-52, 22, 13, 500)
		p.control(btnSubmit, "保存录像设置", w-158, 231, 132, 30)
	case "storage":
		p.settingsLabel(0, "录像、解析、评分和点评缓存", 26, 121, w-52, 23, 14, 500)
		p.settingsLabel(fieldCacheSize, "正在统计……", 26, 146, w-52, 31, 20, 700)
		p.control(btnCache, "打开缓存目录", 26, 197, 130, 33)
		p.control(btnClearCache, "清除缓存", 164, 197, 104, 33)
	case "about":
		p.settingsLabel(0, "Dota 2 录像分析 "+petVersion, 26, 122, w-52, 30, 20, 700)
		p.settingsLabel(0, "录像解析  "+parserVersion, 26, 155, w-52, 25, 14, 500)
		p.control(btnLog, "打开日志目录", 26, 197, 130, 33)
		p.control(btnExport, "导出脱敏诊断", 164, 197, 134, 33)
	}
	p.settingsLabel(fieldStatus, "", 25, h-37, w-50, 33, 13, 500)
}

func (p *petWindow) settingsLabel(id int, text string, x, y, w, h, size, weight int) {
	hwnd := p.native(id, "STATIC", text, 0, x, y, w, h)
	w32("SendMessageW", hwnd, 0x0030, p.font(p.panel.px(size), weight), 1)
}

func (p *petWindow) settingsRow(id int, label, value, cue string, y int) {
	p.settingsLabel(0, label, 26, y+6, 104, 23, 14, 500)
	p.edit(id, value, cue, 143, y, p.panel.width-169, 32, false)
}

func (p *petWindow) settingsPetFields() {
	fields := []struct {
		id                 int
		label, value, hint string
	}{
		{fieldScale, "大小 / 倍", strconv.Itoa(p.cfg.Scale), "2–6"},
		{fieldTop, "始终置顶", onOff(p.cfg.Top), ""},
		{fieldSpeed, "逐字间隔 / ms", strconv.Itoa(p.cfg.LetterMS), "10–180"},
		{fieldSleep, "休眠等待 / 秒", strconv.Itoa(p.cfg.SleepSeconds), "15–7200"},
		{fieldSound, "音效", onOff(p.cfg.Sound), ""},
		{fieldVolume, "音量 / %", strconv.Itoa(p.cfg.Volume), "0–100"},
	}
	for i, field := range fields {
		x, y := 26+i%2*234, 120+i/2*45
		p.settingsLabel(0, field.label, x, y+8, 108, 22, 14, 500)
		if field.id == fieldTop || field.id == fieldSound {
			p.control(field.id, field.value, x+110, y, 104, 32)
		} else {
			p.edit(field.id, field.value, field.hint, x+110, y, 104, 32, false)
		}
	}
}
func onOff(on bool) string {
	if on {
		return "开"
	}
	return "关"
}
func boolSetting(s string) (bool, bool) {
	switch strings.TrimSpace(s) {
	case "开", "1":
		return true, true
	case "关", "0":
		return false, true
	}
	return false, false
}

func (p *petWindow) detailsPanel() {
	if p.result == nil {
		return
	}
	s := p.result.Score.Players[p.selected]
	w := p.panel.width
	p.label(0, heroName(s.Hero, s.HeroName)+"   "+s.reviewPrefix()+"   "+s.Band, 14, 44, w-28, 22)
	p.label(0, publicRoleSource(s), 14, 69, w-28, 20)
	for i, points := range s.Points {
		reason := publicScoreText(s.Reasons[i])
		if reason == "" {
			reason = "本次评分未返回该项文字依据。"
		}
		p.label(0, fmt.Sprintf("%s  %d / %d     %s", dimensions[i], points, weights[i], reason), 14, 97+i*39, w-28, 37)
	}
}

func (p *petWindow) computeCacheSize() {
	q := p.panel.hwnd
	root := p.engine.service.cache
	job := p.jobID
	p.panelCacheSize("正在统计……")
	go func() {
		size := cacheSize(root)
		p.send(petJob{id: job, done: func() {
			if p.panel.hwnd == q && p.panel.page == "storage" {
				p.panelCacheSize(prettyBytes(size))
			}
		}})
	}()
}

func (p *petWindow) panelCacheSize(text string) {
	if h := p.panel.fields[fieldCacheSize]; h != 0 {
		w32("SetWindowTextW", h, addr(utf16(text)))
	}
}

func (p *petWindow) submitPanel() {
	q := &p.panel
	switch q.page {
	case "intro-account", "user":
		id, err := accountInput(q.text(fieldAccount))
		if err != nil {
			p.panelStatus(err.Error())
			return
		}
		p.cfg.Account = id
		if !p.store() {
			p.panelStatus("无法保存账号。")
			return
		}
		if q.page == "intro-account" {
			p.showOnboarding()
		} else {
			p.panelStatus("已保存账号。")
		}
	case "quick":
		id, address, err := analysisInput(q.text(fieldMatch))
		if err != nil {
			p.panelStatus(err.Error())
			return
		}
		p.startReplay(id, address)
	case "intro-match":
		id, err := matchInput(q.text(fieldMatch))
		if err != nil {
			p.panelStatus(err.Error())
			return
		}
		p.cfg.PendingMatch = id
		if p.store() {
			p.showOnboarding()
		} else {
			p.panelStatus("无法保存引导进度。")
		}
	case "intro-key", "ai":
		p.validateModel(true)
	case "pet":
		p.savePetSettings()
	case "replay":
		p.saveReplaySettings()
	}
}

func petNumber(s string, lo, hi int) (int, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	return n, err == nil && n >= lo && n <= hi
}

func (p *petWindow) savePetSettings() {
	q := &p.panel
	s, ok := petNumber(q.text(fieldScale), 2, 6)
	t, ok2 := boolSetting(q.text(fieldTop))
	v, ok3 := petNumber(q.text(fieldSpeed), 10, 180)
	sleep, ok4 := petNumber(q.text(fieldSleep), 15, 7200)
	sound, ok5 := boolSetting(q.text(fieldSound))
	volume, ok6 := petNumber(q.text(fieldVolume), 0, 100)
	if !ok || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
		p.panelStatus("检查范围。大小 2–6，逐字 10–180ms，待机 15–7200 秒，音量 0–100。")
		return
	}
	p.cfg.Scale, p.cfg.Top, p.cfg.LetterMS, p.cfg.SleepSeconds, p.cfg.Sound, p.cfg.Volume = s, t, v, sleep, sound, volume
	if p.store() {
		p.panelStatus("已保存桌宠设置。")
	}
	p.makeTop()
	p.resetDragAnchor()
	p.repositionPanel()
	p.epoch++
}

func (p *petWindow) saveReplaySettings() {
	if p.busy || p.panelBusy || p.reviewBusy {
		return
	}
	address := strings.TrimSpace(p.panel.text(fieldGCURL))
	if address != "" {
		base, err := steamGCBase(address)
		if err != nil {
			p.panelStatus(err.Error())
			return
		}
		address = base.String()
		target := replayGCKeyTarget(address)
		if key := strings.TrimSpace(p.panel.text(fieldGCKey)); key != "" {
			if err := writeCredential(target, key); err != nil {
				p.panelStatus(err.Error())
				return
			}
		} else if key, err := readCredential(target); key == "" || err != nil {
			p.panelStatus("请输入该 Steam GC 服务的密钥。")
			return
		}
	}
	previous := p.cfg.ReplayGCURL
	p.cfg.ReplayGCURL = address
	if !p.store() {
		p.cfg.ReplayGCURL = previous
		p.panelStatus("无法保存录像设置。")
		return
	}
	w32("SetWindowTextW", p.panel.fields[fieldGCURL], addr(utf16(address)))
	w32("SetWindowTextW", p.panel.fields[fieldGCKey], addr(utf16("")))
	if address == "" {
		p.panelStatus("已停用 Steam GC 备用查询。")
	} else {
		p.panelStatus("已保存。下次缺少录像地址时启用。")
	}
}

func (p *petWindow) validateModel(save bool) {
	if p.panelBusy || p.reviewBusy || p.busy {
		return
	}
	q := &p.panel
	c := modelConfig{Base: p.cfg.Base, Model: p.cfg.Model, Key: strings.TrimSpace(q.text(fieldKey))}
	timeout := p.cfg.TimeoutSeconds
	if q.page == "ai" {
		c.Base, c.Model = strings.TrimSpace(q.text(fieldBase)), strings.TrimSpace(q.text(fieldModel))
		t, ok := petNumber(q.text(fieldTimeout), 10, 300)
		if !ok {
			p.panelStatus("超时时间应为 10–300 秒。")
			return
		}
		timeout = t
	}
	var err error
	entered := c.Key != ""
	if !entered {
		c.Key, err = petLoadKey(c.Base)
	}
	if err != nil {
		p.panelStatus(err.Error())
		return
	}
	if _, err := c.endpoint(); err != nil {
		p.panelStatus(err.Error())
		return
	}
	p.panelBusy = true
	p.panelStatus("正在验证模型连接……")
	isIntro := q.page == "intro-key"
	handle := q.hwnd
	ctx, job := p.nextJob()
	go func() {
		ctx := context.WithValue(ctx, modelTimeoutKey{}, time.Duration(timeout)*time.Second)
		verify, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
		defer cancel()
		err := p.engine.provider.Test(verify, c)
		p.send(petJob{id: job, done: func() {
			p.endJob()
			p.panelBusy = false
			if p.panel.hwnd != handle {
				return
			}
			if err != nil {
				p.panelStatus(err.Error())
				p.log.write("model-test", statusCode(err))
				return
			}
			if !save {
				p.panelStatus("连接成功。")
				return
			}
			if entered {
				if err := writeCredential(petKeyTarget(c.Base), c.Key); err != nil {
					p.panelStatus(err.Error())
					return
				}
			}
			p.cfg.Base, p.cfg.Model, p.cfg.TimeoutSeconds, p.cfg.AIReady = c.Base, c.Model, timeout, true
			if !p.store() {
				p.panelStatus("无法保存 AI 设置。")
				return
			}
			if field := p.panel.fields[fieldKey]; field != 0 {
				w32("SetWindowTextW", field, addr(utf16("")))
			}
			p.panelStatus("已验证并保存。")
			if isIntro {
				id := p.cfg.PendingMatch
				p.cfg.PendingMatch = 0
				p.store()
				p.start(id)
			}
		}})
	}()
}

func (p *petWindow) verifyAccount() {
	if p.panelBusy || p.busy || p.reviewBusy {
		return
	}
	id, err := accountInput(p.panel.text(fieldAccount))
	if err != nil {
		p.panelStatus(err.Error())
		return
	}
	p.panelBusy = true
	p.panelStatus("正在核对 OpenDota 公开战绩……")
	ctx, job := p.nextJob()
	h := p.panel.hwnd
	go func() {
		rows, err := p.engine.service.recent(ctx, id)
		p.send(petJob{id: job, done: func() {
			p.endJob()
			p.panelBusy = false
			if p.panel.hwnd != h {
				return
			}
			if err != nil {
				p.panelStatus(err.Error())
				return
			}
			p.panelStatus(fmt.Sprintf("账号可查询，找到 %d 场近期公开比赛。", len(rows)))
		}})
	}()
}

func (p *petWindow) yesNo(text string) bool {
	return w32("MessageBoxW", p.panel.hwnd, addr(utf16(text)), addr(utf16(petAppTitle)), 0x124) == 6
}

func (p *petWindow) panelCommand(id int) {
	if p.panel.page == "recent" && p.recentCommand(id) {
		return
	}
	switch id {
	case btnClose, 2:
		if p.panelBusy {
			p.endJob()
			p.jobID++
			p.panelBusy = false
		}
		p.closePanel()
	case btnSubmit, 1:
		p.submitPanel()
	case btnMask:
		q := &p.panel
		field := fieldKey
		if q.page == "replay" {
			field = fieldGCKey
		}
		q.masked = !q.masked
		char := uintptr(0)
		label := "隐藏"
		if q.masked {
			char = 0x25cf
			label = "显示"
		}
		w32("SendMessageW", q.fields[field], 0x00cc, char, 0)
		w32("RedrawWindow", q.fields[field], 0, 0, 5)
		w32("SetWindowTextW", q.fields[btnMask], addr(utf16(label)))
	case fieldTop, fieldSound:
		on, _ := boolSetting(p.panel.text(id))
		button := p.panel.fields[id]
		w32("SetWindowTextW", button, addr(utf16(onOff(!on))))
		w32("InvalidateRect", button, 0, 0)
	case btnTabUser, btnTabAI, btnTabPet, btnTabReplay, btnTabStorage, btnTabAbout:
		p.openPanel(settingsTabs[id-btnTabUser].page, true)
	case btnTest:
		p.validateModel(false)
	case btnVerify:
		p.verifyAccount()
	case btnReset:
		if !p.busy && !p.reviewBusy && !p.panelBusy && p.yesNo("重置首次引导和账号？已保存的 API 凭据与缓存可继续使用。") {
			p.cfg.Account, p.cfg.PendingMatch, p.cfg.AIReady = 0, 0, false
			p.store()
			p.showOnboarding()
		}
	case btnHome:
		p.cfg.HasPosition = false
		p.resetAnchor(true)
		p.store()
		p.repositionPanel()
		p.epoch++
	case btnCache, btnLog:
		dir := p.engine.service.cache
		if id == btnLog {
			dir = p.log.dir
		}
		if os.MkdirAll(dir, 0700) != nil || !shellOpen(dir) {
			p.panelStatus("无法打开目录。")
		}
	case btnClearCache:
		if p.busy || p.reviewBusy || p.panelBusy {
			p.panelStatus("请先结束正在进行的任务。")
			return
		}
		if !p.yesNo("清除本程序的本地录像、解析、评分及点评缓存？") {
			return
		}
		p.panelBusy = true
		p.panelStatus("正在清理缓存……")
		h := p.panel.hwnd
		job := p.jobID
		cache := p.engine.service.cache
		go func() {
			count, err := clearLocalCache(cache)
			p.send(petJob{id: job, done: func() {
				p.panelBusy = false
				if p.panel.hwnd != h {
					return
				}
				if err != nil {
					p.panelStatus(err.Error())
				} else {
					p.panelStatus(fmt.Sprintf("已清除 %d 项本地缓存。", count))
					p.computeCacheSize()
				}
			}})
		}()
	case btnExport:
		dest := filepath.Join(p.root, "DotaReplayPet3-diagnostics.txt")
		if err := p.log.export(dest); err != nil {
			p.panelStatus("无法导出诊断日志。")
			return
		}
		p.panelStatus("已导出 DotaReplayPet3-diagnostics.txt")
		shellOpen(p.root)
	}
}

type drawItem struct {
	Type, ID, Item, Action, State uint32
	HWND, DC                      uintptr
	Area                          rect
	Data                          uintptr
}

func panelProc(hwnd uintptr, msg uint32, w, l uintptr) uintptr {
	p := petCurrent
	if p == nil {
		return w32("DefWindowProcW", hwnd, uintptr(msg), w, l)
	}
	q := &p.panel
	themed := q.hwnd == hwnd && q.themedInputs()
	switch msg {
	case wmPaint:
		if themed {
			var paint paintState
			dc := w32("BeginPaint", hwnd, addr(&paint))
			p.paintInputPanel(hwnd, dc)
			w32("EndPaint", hwnd, addr(&paint))
			return 0
		}
	case wmEraseBkgnd:
		if themed {
			return 1
		}
	case wmPrintClient:
		if themed {
			p.paintInputPanel(hwnd, w)
			return 0
		}
	case wmEditColor, wmStaticColor:
		g32("SetTextColor", w, rgbref(uiText))
		if themed {
			if q.page == "quick" {
				g32("SetTextColor", w, rgbref(dialogueInk))
				g32("SetBkMode", w, 2)
				g32("SetBkColor", w, rgbref(dialoguePaper))
				return g32("GetStockObject", 0) // WHITE_BRUSH
			}
			isHint := msg == wmStaticColor && l != 0 && int(w32("GetDlgCtrlID", l)) >= inputHintBase
			if msg == wmEditColor || isHint {
				if isHint {
					g32("SetTextColor", w, rgbref(inputHintInk))
				}
				g32("SetBkMode", w, 2)
				g32("SetBkColor", w, rgbref(settingsWell))
				return q.settingsEditBrush
			}
			if l != 0 && (l == q.fields[fieldStatus] || l == q.fields[fieldCacheSize]) {
				g32("SetTextColor", w, rgbref(settingsBright))
			}
			ink, brush := uint32(settingsBody), q.settingsBodyBrush
			if l == q.fields[fieldTitle] {
				ink, brush = settingsHeader, q.settingsTitleBrush
			}
			if l == q.fields[fieldStatus] {
				ink, brush = settingsFrame, q.settingsFrameBrush
			}
			g32("SetBkMode", w, 2)
			g32("SetBkColor", w, rgbref(ink))
			return brush
		}
		if msg == wmEditColor {
			g32("SetBkColor", w, rgbref(0xff1f3355))
			return p.panel.editBrush
		}
		g32("SetBkMode", w, 1)
		return p.panel.brush
	case wmCommand:
		id := int(w & 0xffff)
		if w>>16 == 0 {
			if themed && id >= inputHintBase {
				w32("SetFocus", q.fields[id-inputHintBase])
			} else {
				p.panelCommand(id)
			}
			return 0
		}
		if themed && (w>>16 == 0x100 || w>>16 == 0x200 || w>>16 == 0x300) {
			q.syncInputHints()
			w32("InvalidateRect", hwnd, 0, 0)
		}
	case wmLeftDown:
		if themed {
			for _, input := range q.inputFrames {
				if localMouse(l).In(input.area) {
					w32("SetFocus", input.hwnd)
					return 0
				}
			}
		}
	case wmClose:
		p.panelCommand(btnClose)
		return 0
	case wmKeyDown:
		if w == 13 {
			p.panelCommand(btnSubmit)
			return 0
		}
	case 0x002b:
		if l == 0 {
			break
		}
		var d drawItem
		kernel32.NewProc("RtlMoveMemory").Call(addr(&d), l, unsafe.Sizeof(d))
		if themed {
			p.drawSettingsButton(d)
			return 1
		}
		shadow, fill, ink := uiEdge, uiWell, uiText
		if d.ID == btnSubmit {
			shadow, fill, ink = uiAccent, 0xff204955, uiAccent
		}
		if d.State&1 != 0 {
			shadow, fill = uiAccent, 0xff28476c
		}
		b := g32("CreateSolidBrush", rgbref(shadow))
		w32("FillRect", d.DC, addr(&d.Area), b)
		g32("DeleteObject", b)
		d.Area.L += 1
		d.Area.T += 1
		d.Area.R -= 1
		d.Area.B -= 1
		b = g32("CreateSolidBrush", rgbref(fill))
		w32("FillRect", d.DC, addr(&d.Area), b)
		g32("DeleteObject", b)
		g32("SetTextColor", d.DC, rgbref(ink))
		g32("SetBkMode", d.DC, 1)
		old := g32("SelectObject", d.DC, p.font(max(10, p.panel.px(13)), 600))
		var title [180]uint16
		n := w32("GetWindowTextW", d.HWND, addr(&title[0]), uintptr(len(title)))
		w32("DrawTextW", d.DC, addr(&title[0]), n, addr(&d.Area), 0x825)
		g32("SelectObject", d.DC, old)
		if d.State&0x10 != 0 {
			d.Area.L += 2
			d.Area.T += 2
			d.Area.R -= 2
			d.Area.B -= 2
			w32("DrawFocusRect", d.DC, addr(&d.Area))
		}
		return 1
	}
	return w32("DefWindowProcW", hwnd, uintptr(msg), w, l)
}
