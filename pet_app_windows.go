//go:build windows

package main

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unsafe"
)

type petJob struct {
	id       int
	progress *stageProgress
	done     func()
}

type dragState struct {
	pressed, moving bool
	mouse, anchor   image.Point
	started         time.Time
}

type petWindow struct {
	instance, hwnd                         uintptr
	panel                                  petPanel
	surface                                pixelSurface
	art                                    pixelLibrary
	approved                               *approvedVisuals
	textDC                                 uintptr
	cfg                                    petConfig
	path, root                             string
	log                                    petLog
	anchor, origin                         image.Point
	actor                                  image.Rectangle
	ui, epoch, tickMS                      int
	windowLayer                            petWindowLayer
	checkLayerAt                           time.Time
	tray                                   petTray
	manuallyHidden                         bool
	fonts                                  map[labelStyle]uintptr
	heroes                                 map[int]image.Image
	hits                                   []hitButton
	frameSignature                         renderState
	machine                                stageQueue
	line                                   speech
	watchLine, actionError                 string
	lastAction, hideInputAt, idleSpeechEnd time.Time
	menu, details, busy, reviewBusy        bool
	panelBusy                              bool
	justWake                               bool
	wakeFrom                               int
	drag                                   dragState
	engine                                 petEngine
	jobs                                   chan petJob
	jobID                                  int
	cancel                                 context.CancelFunc
	match                                  uint64
	matchURL                               string
	result                                 *petResult
	reviewErr                              error
	selected                               int
	plan                                   revealPlan
	revealCue                              int
	sound                                  []byte
}

func startDesktopPet() error { return runDesktopPet(nil) }

func runDesktopPet(ready func(*petWindow)) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	applyWinDPI()
	root, err := petDataDir()
	if err != nil {
		return fmt.Errorf("无法创建 3.0 本机数据目录")
	}
	art, err := loadPixelLibrary()
	if err != nil {
		return fmt.Errorf("无法加载桌宠动画")
	}
	approved, err := loadApprovedVisuals()
	if err != nil {
		return fmt.Errorf("无法加载揭晓和表情素材：%w", err)
	}
	mod, _, _ := kernel32.NewProc("GetModuleHandleW").Call(0)
	p := &petWindow{
		instance: mod, root: root, path: filepath.Join(root, "settings.json"), log: petLog{dir: filepath.Join(root, "logs")},
		art: art, approved: approved, textDC: g32("CreateCompatibleDC", 0),
		ui: 96, fonts: map[labelStyle]uintptr{}, heroes: map[int]image.Image{}, jobs: make(chan petJob, 96),
		engine: petEngine{service: newServices(filepath.Join(root, "cache")), provider: compatibleProvider{}},
	}
	petCurrent = p
	p.cfg = loadPetConfig(p.path)
	p.lastAction = time.Now()
	p.machine.reset(idle, p.lastAction)
	p.resetAnchor(!p.cfg.HasPosition)
	p.panel.brush = colorBrush(23, 41, 74)
	p.panel.editBrush = colorBrush(31, 51, 85)
	p.panel.settingsEditBrush = g32("CreateSolidBrush", rgbref(settingsWell))
	p.panel.settingsTitleBrush = g32("CreateSolidBrush", rgbref(settingsHeader))
	p.panel.settingsBodyBrush = g32("CreateSolidBrush", rgbref(settingsBody))
	p.panel.settingsFrameBrush = g32("CreateSolidBrush", rgbref(settingsFrame))
	defer p.cleanup()
	if !registerPetClass(mod, petClass, syscallCallback(petProc), 0) ||
		!registerPetClass(mod, panelClass, syscallCallback(panelProc), p.panel.brush) {
		return fmt.Errorf("无法创建桌宠窗口类")
	}
	const layer = 0x80000
	const tool = 0x80
	const noActivate = 0x08000000
	p.hwnd = createWindow(layer|tool|noActivate, petClass, petAppTitle, wsPopup, p.anchor.X, p.anchor.Y, 1, 1, 0, 0, mod)
	if p.hwnd == 0 {
		return fmt.Errorf("无法打开桌宠窗口")
	}
	p.makeTop()
	p.startTray()
	p.showDesktopWindows()
	p.timer(80)
	key, _ := petLoadKey(p.cfg.Base)
	if key == "" {
		p.cfg.AIReady = false
	}
	if p.cfg.Account == 0 || !p.cfg.AIReady {
		p.showOnboarding()
	}
	p.log.write("startup", "ok")
	if ready != nil {
		ready(p)
	}
	for {
		var m winMessage
		if int32(w32("GetMessageW", addr(&m), 0, 0, 0)) <= 0 {
			break
		}
		if p.submitQuickOnEnter(m) {
			continue
		}
		if p.panel.hwnd != 0 && w32("IsDialogMessageW", p.panel.hwnd, addr(&m)) != 0 {
			continue
		}
		w32("TranslateMessage", addr(&m))
		w32("DispatchMessageW", addr(&m))
	}
	return nil
}

func (p *petWindow) cleanup() {
	if p.cancel != nil {
		p.cancel()
	}
	winmm.NewProc("PlaySoundW").Call(0, 0, 0)
	p.closeTray()
	p.closePanel()
	p.surface.close()
	if p.textDC != 0 {
		g32("DeleteDC", p.textDC)
	}
	w32("UnregisterClassW", addr(utf16(panelClass)), p.instance)
	w32("UnregisterClassW", addr(utf16(petClass)), p.instance)
	if petCurrent == p {
		petCurrent = nil
	}
	for _, font := range p.fonts {
		g32("DeleteObject", font)
	}
	g32("DeleteObject", p.panel.brush)
	g32("DeleteObject", p.panel.editBrush)
	g32("DeleteObject", p.panel.settingsEditBrush)
	g32("DeleteObject", p.panel.settingsTitleBrush)
	g32("DeleteObject", p.panel.settingsBodyBrush)
	g32("DeleteObject", p.panel.settingsFrameBrush)
}

func (p *petWindow) timer(ms int) {
	if ms != p.tickMS {
		w32("SetTimer", p.hwnd, 1, uintptr(ms), 0)
		p.tickMS = ms
	}
}

func (p *petWindow) store() bool {
	if err := saveJSON(p.path, p.cfg); err != nil {
		p.notify("无法保存设置。请检查本机数据目录。")
		return false
	}
	return true
}

func (p *petWindow) resetAnchor(home bool) {
	current := point{int32(p.cfg.X), int32(p.cfg.Y - 1)}
	if home {
		current = cursorNow()
	}
	work, dpi := monitorAt(current)
	pixel := min(max(1, p.cfg.Scale*dpi/96), max(1, work.Dy()/190))
	p.anchor = image.Pt(p.cfg.X, p.cfg.Y)
	if home {
		p.anchor = image.Pt(work.Max.X-64*pixel/2-24, work.Max.Y-128*dpi/96)
	}
	work.Max.Y -= min(work.Dy()/4, panelPixels(quickPanelHeight+quickPanelGap+2, dpi))
	p.anchor = clampPoint(p.anchor.Sub(image.Pt(32*pixel, 64*pixel)), image.Pt(64*pixel, 64*pixel), work).Add(image.Pt(32*pixel, 64*pixel))
}

func (p *petWindow) activity(t time.Time) {
	p.lastAction = t
	if p.machine.State == sleeping {
		p.wakeFrom = 0
		if p.frameSignature.State == sleeping {
			p.wakeFrom = p.frameSignature.Frame
		}
		p.machine.reset(waking, t)
		p.justWake = true
		p.epoch++
	}
}

func (p *petWindow) tick(now time.Time) {
	p.ensureTray(now)
	p.refreshWindowLayer(now)
	if p.drag.pressed {
		if w32("GetAsyncKeyState", 1)&0x8000 != 0 {
			p.updateDrag(now)
		} else {
			p.finishDrag(now)
		}
	}
	if !p.drag.moving && p.machine.advance(now, p.art) {
		p.announceState(now)
	}
	if p.machine.State == idle && p.panel.hwnd == 0 && !p.menu && !p.drag.moving && now.Sub(p.lastAction) > time.Duration(p.cfg.SleepSeconds)*time.Second {
		p.machine.reset(sleeping, now)
		p.line = speech{}
		p.justWake = false
		p.epoch++
	}
	if p.machine.State == idle && !p.idleSpeechEnd.IsZero() && now.After(p.idleSpeechEnd) {
		p.line = speech{}
		p.idleSpeechEnd = time.Time{}
	}
	if p.panel.page == "quick" && !p.windowLayer.hide {
		p.tickQuickPanel(now)
	}
	if !p.windowLayer.hide && p.cfg.Sound && p.line.visible(now) != p.line.visible(now.Add(-time.Duration(p.tickMS)*time.Millisecond)) &&
		p.machine.State != revealing {
		p.chip("talk")
	}
	p.render(now, false)
	switch {
	case p.drag.pressed:
		p.timer(16)
	case p.machine.State == sleeping && now.Sub(p.machine.Start) < p.art.lead(sleeping):
		p.timer(33)
	case p.machine.State == sleeping:
		p.timer(220)
	case p.busy || p.machine.State == waking || p.machine.State == revealing && now.Sub(p.machine.Start) < revealDuration:
		p.timer(33)
	case !p.line.skipped && p.line.visible(now) != p.line.text:
		p.timer(33)
	default:
		p.timer(85)
	}
}

func (p *petWindow) announceState(now time.Time) {
	p.epoch++
	s := p.machine.State
	p.line.say(stageLines[s], now, p.cfg.LetterMS, false)
	p.watchLine = ""
	if s == watching {
		p.watchLine = randomLine(watchLines)
	}
	if s == revealing && p.result != nil {
		p.busy = false
		p.plan = newReveal(p.result.Score)
		p.selected = p.plan.Low
		p.revealCue = 0
		p.line.say(revealLine, now.Add(revealScan+260*time.Millisecond), 66, true)
	}
}

func (p *petWindow) chip(name string) {
	if p.cfg.Sound {
		if data := playChip(name, p.cfg.Volume); data != nil {
			p.sound = data
		}
	}
}

var revealSoundCues = [...]struct {
	at   time.Duration
	name string
}{
	{revealBurst, "smoke"},
	{revealPop, "pop"},
	{revealScan, "track"},
	{grabEnd - 4820*time.Millisecond, "awards-roll"},
	// The prize cue layers the existing five score notes under the fanfare's tail.
	{grabEnd, "awards-reveal"},
	{crownAt, "crown"},
}

func (p *petWindow) advanceRevealSounds(t time.Duration) {
	first := p.revealCue
	for p.revealCue < len(revealSoundCues) && t >= revealSoundCues[p.revealCue].at {
		p.revealCue++
	}
	// A resumed window should play the current beat, not replay sounds for unseen frames.
	if p.revealCue > first {
		cue := revealSoundCues[p.revealCue-1]
		if t-cue.at <= 150*time.Millisecond {
			p.chip(cue.name)
		}
	}
}

func (p *petWindow) send(job petJob) {
	p.jobs <- job
	w32("PostMessageW", p.hwnd, wmJob, 0, 0)
}

func (p *petWindow) nextJob() (context.Context, int) {
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.jobID++
	return ctx, p.jobID
}

func (p *petWindow) receive(now time.Time) {
	for {
		select {
		case event := <-p.jobs:
			if event.id != p.jobID {
				continue
			}
			if event.progress != nil {
				old := p.machine.State
				if event.progress.State == downloading {
					p.machine.Percent = event.progress.Percent
				}
				if !p.reviewBusy {
					p.machine.push(event.progress.State, now)
				}
				if old != p.machine.State {
					p.announceState(now)
				}
			}
			if event.done != nil {
				event.done()
			}
		default:
			return
		}
	}
}

func (p *petWindow) configModel() (modelConfig, error) {
	key, err := petLoadKey(p.cfg.Base)
	return modelConfig{Base: p.cfg.Base, Model: p.cfg.Model, Key: key}, err
}

func (p *petWindow) start(id uint64) {
	p.startReplay(id, "")
}

func (p *petWindow) startReplay(id uint64, address string) {
	if p.busy || p.panelBusy || p.reviewBusy || p.machine.State == revealing {
		return
	}
	if p.cfg.Account == 0 {
		p.showOnboarding()
		return
	}
	p.match, p.matchURL = id, address
	p.result, p.reviewErr = nil, nil
	config, err := p.configModel()
	if err != nil {
		p.showError(petModelError{err})
		return
	}
	p.closePanel()
	p.menu = false
	p.details = false
	p.busy, p.machine.Percent = true, -1
	now := time.Now()
	p.machine.reset(searching, now)
	p.announceState(now)
	ctx, job := p.nextJob()
	p.timer(33)
	engine := p.engine
	engine.timeout = time.Duration(p.cfg.TimeoutSeconds) * time.Second
	if base, err := steamGCBase(p.cfg.ReplayGCURL); err == nil {
		service := *engine.service
		service.steamGC = newSteamReplaySource(base, func() (string, error) {
			return readCredential(replayGCKeyTarget(base.String()))
		})
		engine.service = &service
	}
	account := p.cfg.Account
	go func() {
		out, err := engine.run(ctx, id, account, address, config, func(stage stageProgress) {
			p.send(petJob{id: job, progress: &stage})
		})
		p.send(petJob{id: job, done: func() {
			canceled := ctx.Err() != nil
			p.endJob()
			if canceled {
				p.toIdle()
				return
			}
			p.completeAnalysis(out, err)
		}})
	}()
}

func (p *petWindow) completeAnalysis(out *petResult, err error) {
	p.result, p.reviewErr = out, err
	if err != nil || out == nil {
		p.showError(err)
		return
	}
	p.log.write("analysis", "ok")
	p.machine.push(revealing, time.Now())
}

func statusCode(err error) string {
	if err == nil {
		return "ok"
	}
	if c := issueCode(err); c != "" {
		return c
	}
	return "error"
}

func (p *petWindow) endJob() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
}

func (p *petWindow) retryReview() {
	if p.result == nil || p.result.Score == nil || p.reviewBusy || p.panelBusy || p.busy {
		return
	}
	c, err := p.configModel()
	if err != nil {
		p.completeAnalysis(p.result, petModelError{err})
		return
	}
	p.closePanel()
	ctx, job := p.nextJob()
	p.busy, p.reviewBusy = true, true
	now := time.Now()
	p.machine.reset(scoring, now)
	p.announceState(now)
	p.timer(33)
	e := p.engine
	e.timeout = time.Duration(p.cfg.TimeoutSeconds) * time.Second
	result := p.result.Score
	names := p.result.Names
	account := p.cfg.Account
	go func() {
		lock, err := lockApplicationCache(e.service.cache, false)
		var out *petResult
		if err == nil {
			defer lock.Close()
			dir := e.matchDir(result.Match)
			if os.MkdirAll(dir, 0700) != nil {
				err = problem("disk", "无法创建评分缓存目录。")
			} else {
				matchLock, x := lockMatch(dir)
				if x != nil {
					err = problem("busy", "另一窗口正在使用本场缓存。")
				} else {
					defer matchLock.Close()
					out, err = e.review(ctx, result, c)
					if out != nil && err == nil && ctx.Err() == nil {
						out.Names = names
						e.saveLastResult(account, out)
					}
				}
			}
		}
		p.send(petJob{id: job, done: func() {
			canceled := ctx.Err() != nil
			p.endJob()
			p.reviewBusy = false
			if canceled {
				p.toIdle()
				return
			}
			if out == nil {
				out = &petResult{Score: result}
			}
			out.Names = names
			p.completeAnalysis(out, err)
		}})
	}()
}

func (p *petWindow) showError(err error) {
	if err == nil {
		err = problem("network", "未能读取比赛详情，请稍后重试。")
	}
	p.endJob()
	p.busy, p.reviewBusy = false, false
	p.machine.reset(failed, time.Now())
	p.actionError = petError(err)
	p.epoch++
	p.log.write("analysis", statusCode(err))
	p.render(time.Now(), true)
}

func (p *petWindow) toIdle() {
	p.endJob()
	p.jobID++
	p.busy, p.reviewBusy, p.panelBusy, p.menu, p.details = false, false, false, false, false
	p.closePanel()
	p.lastAction = time.Now()
	p.machine.reset(idle, p.lastAction)
	p.result, p.reviewErr = nil, nil
	p.line = speech{}
	p.actionError = ""
	p.epoch++
	p.render(time.Now(), true)
}

func (p *petWindow) notify(line string) {
	p.line.say(line, time.Now(), p.cfg.LetterMS, true)
	p.idleSpeechEnd = time.Now().Add(9 * time.Second)
	p.epoch++
}

func (p *petWindow) petAction(cmd string, slot int) {
	switch cmd {
	case "quit":
		w32("DestroyWindow", p.hwnd)
	case "minimize":
		p.minimizeToTray(time.Now())
	case "skip":
		p.line.skipped = true
		p.epoch++
	case "settings":
		p.menu = false
		p.openPanel("user", true)
	case "recent":
		p.menu = false
		p.openPanel("recent", true)
	case "last-result":
		p.openLastResult()
	case "cancel", "end", "idle":
		p.toIdle()
	case "input":
		p.toIdle()
		p.openPanel("quick", true)
	case "retry":
		if p.result != nil && p.reviewErr != nil {
			p.retryReview()
		} else {
			p.startReplay(p.match, p.matchURL)
		}
	case "pig":
		p.selected = slot
		p.epoch++
	case "details":
		p.openPanel("details", true)
	case "replay-reveal":
		if p.result != nil && p.reviewErr == nil && !p.reviewBusy && !p.busy {
			p.showCachedReveal(false)
		}
	}
}

func insideWindow(hwnd uintptr, at image.Point) bool {
	var r rect
	return hwnd != 0 && w32("GetWindowRect", hwnd, addr(&r)) != 0 && at.In(image.Rect(int(r.L), int(r.T), int(r.R), int(r.B)))
}

func (p *petWindow) tickQuickPanel(now time.Time) {
	mouse := cursorNow()
	at := image.Pt(int(mouse.X), int(mouse.Y))
	focused := w32("GetForegroundWindow") == p.panel.hwnd
	focus := w32("GetFocus")
	editing := focused && (focus == p.panel.fields[fieldMatch] || strings.TrimSpace(p.panel.text(fieldMatch)) != "")
	if editing || insideWindow(p.panel.hwnd, at) || at.Sub(p.origin).In(p.actor) {
		p.hideInputAt = time.Time{}
	} else if p.hideInputAt.IsZero() {
		p.hideInputAt = now.Add(550 * time.Millisecond)
	} else if now.After(p.hideInputAt) {
		p.closePanel()
	}
}

func petProc(hwnd uintptr, msg uint32, w, l uintptr) uintptr {
	p := petCurrent
	if p == nil || p.hwnd == 0 {
		return w32("DefWindowProcW", hwnd, uintptr(msg), w, l)
	}
	now := time.Now()
	if p.tray.explorerEvent != 0 && msg == p.tray.explorerEvent {
		p.tray.added = false
		p.tray.retryAt = time.Time{}
		p.ensureTray(now)
		return 0
	}
	switch msg {
	case wmTrayIcon:
		p.trayCallback(w, l, now)
		return 0
	case 0x0112: // WM_SYSCOMMAND
		if w&0xfff0 == 0xf020 { // SC_MINIMIZE
			p.minimizeToTray(now)
			return 0
		}
	case 0x0005: // WM_SIZE
		if w == 1 && !p.manuallyHidden { // SIZE_MINIMIZED
			p.minimizeToTray(now)
		}
	case wmTimer:
		p.tick(now)
		return 0
	case wmJob:
		p.receive(now)
		p.render(now, true)
		return 0
	case wmMouseMove:
		pos := localMouse(l)
		if p.drag.pressed {
			p.updateDrag(now)
			return 0
		}
		if p.menu {
			p.render(now, false)
			return 0
		}
		if p.machine.State == revealing || !pos.In(p.actor) {
			return 0
		}
		p.activity(now)
		me := struct {
			Size, Flags uint32
			HWND        uintptr
			Hover       uint32
		}{Size: 24, Flags: 2, HWND: hwnd}
		w32("TrackMouseEvent", addr(&me))
		if p.machine.State == idle && !p.menu && p.panel.hwnd == 0 && p.cfg.Account != 0 && p.cfg.AIReady {
			p.openPanel("quick", false)
		}
		return 0
	case wmLeftDown:
		pos := localMouse(l)
		for i := len(p.hits) - 1; i >= 0; i-- {
			h := p.hits[i]
			if pos.In(h.R) {
				p.petAction(h.Cmd, h.Slot)
				return 0
			}
		}
		if p.machine.State == revealing || !pos.In(p.actor) {
			return 0
		}
		p.activity(now)
		if p.menu {
			p.menu = false
			p.epoch++
			return 0
		}
		mouse := cursorNow()
		p.drag = dragState{pressed: true, mouse: image.Pt(int(mouse.X), int(mouse.Y)), anchor: p.anchor, started: now}
		w32("SetCapture", hwnd)
		p.timer(16)
		return 0
	case wmLeftUp:
		p.finishDrag(now)
		return 0
	case 0x0215:
		// A passive pet may lose capture across an unrelated foreground window.
		// The timer follows the held button until it is physically released.
		return 0 // WM_CAPTURECHANGED
	case wmRightUp:
		p.activity(now)
		if p.panel.page == "recent" {
			p.panelCommand(btnClose)
		} else if p.panel.hwnd != 0 {
			p.closePanel()
		}
		if p.machine.State == revealing {
			p.openPanel("user", true)
			return 0
		}
		if p.busy || p.reviewBusy || p.panelBusy {
			return 0
		}
		p.menu = !p.menu
		p.epoch++
		p.render(now, true)
		return 0
	case wmMouseLeave:
		return 0
	case wmDPIChanged, wmDisplayChanged:
		p.resetDragAnchor()
		p.makeTop()
		p.render(now, true)
		if p.panel.hwnd != 0 {
			p.repositionPanel()
		}
		return 0
	case wmClose:
		w32("DestroyWindow", hwnd)
		return 0
	case wmDestroy:
		p.closeTray()
		w32("KillTimer", hwnd, 1)
		w32("PostQuitMessage", 0)
		return 0
	}
	return w32("DefWindowProcW", hwnd, uintptr(msg), w, l)
}

func (p *petWindow) updateDrag(now time.Time) {
	pt := cursorNow()
	at := image.Pt(int(pt.X), int(pt.Y))
	delta := at.Sub(p.drag.mouse)
	if p.drag.moving || absInt(delta.X)+absInt(delta.Y) > 5 {
		if !p.drag.moving {
			p.drag.started = now
			if p.panel.page == "quick" {
				p.closePanel()
			}
		}
		p.drag.moving = true
		p.anchor = p.drag.anchor.Add(delta)
		p.resetDragAnchor()
		p.render(now, false)
	}
}

func (p *petWindow) finishDrag(now time.Time) {
	if !p.drag.pressed {
		return
	}
	was := p.drag.moving
	if was {
		pause := now.Sub(p.drag.started)
		if p.machine.State != failed && p.machine.State != revealing {
			p.machine.Start = p.machine.Start.Add(pause)
			if !p.machine.Presented.IsZero() {
				p.machine.Presented = p.machine.Presented.Add(pause)
			}
		}
	}
	p.drag = dragState{}
	w32("ReleaseCapture")
	if was {
		p.cfg.X, p.cfg.Y, p.cfg.HasPosition = p.anchor.X, p.anchor.Y, true
		p.store()
		if p.panel.hwnd != 0 {
			p.repositionPanel()
		}
	} else if p.justWake {
		p.justWake = false
	} else if p.machine.State == idle {
		if p.cfg.Account == 0 || !p.cfg.AIReady {
			p.showOnboarding()
		} else {
			p.notify(randomLine(awakeLines))
		}
	}
	p.render(now, true)
}

func (p *petWindow) resetDragAnchor() {
	previous := p.cfg
	p.cfg.X, p.cfg.Y = p.anchor.X, p.anchor.Y
	p.resetAnchor(false)
	p.cfg = previous
}

func init() {
	// Keep Windows native structure sizes checked on the supported target.
	if unsafe.Sizeof(winMessage{}) != 48 {
		panic("unsupported Windows architecture")
	}
}
