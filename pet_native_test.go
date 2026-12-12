//go:build windows

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

func TestNativeCachedJob(t *testing.T) {
	cache := os.Getenv("DOTA_PET_JOB_CACHE")
	if cache == "" {
		t.Skip("opt-in test uses a real cached match")
	}
	id, err := strconv.ParseUint(os.Getenv("DOTA_PET_JOB_MATCH"), 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	account, err := accountInput(os.Getenv("DOTA_PET_JOB_ACCOUNT"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	done := make(chan struct{})
	var passed bool
	err = runDesktopPet(func(p *petWindow) {
		p.closePanel()
		p.cfg.Account, p.cfg.AIReady = account, true
		p.cfg.Sound = os.Getenv("DOTA_PET_NATIVE_SOUND") == "1"
		p.engine.service.cache = cache
		p.engine.provider = blockedPetProvider{t}
		p.start(id)
		p.petAction("cancel", 0)
		if p.busy || p.machine.State != idle {
			t.Error("cancel did not return directly to idle")
		}
		restartID := p.jobID
		go func() {
			select {
			case <-done:
				return
			case <-time.After(400 * time.Millisecond):
			}
			p.send(petJob{id: restartID, done: func() {
				if p.result != nil {
					t.Error("canceled job mutated visible results")
				}
				p.start(id)
				job := p.jobID
				go func() {
					interval := time.NewTicker(125 * time.Millisecond)
					defer interval.Stop()
					expiry := time.After(27 * time.Second)
					for {
						select {
						case <-done:
							return
						case <-expiry:
							p.send(petJob{id: job, done: func() {
								t.Errorf("analysis did not reach reveal, state %q: %s", p.machine.State, p.actionError)
								w32("DestroyWindow", p.hwnd)
							}})
							return
						case <-interval.C:
							p.send(petJob{id: job, done: func() {
								if p.machine.State != revealing || time.Since(p.machine.Start) < revealEnd+400*time.Millisecond {
									return
								}
								if p.result != nil && p.result.Cached && p.result.Score.Match == id && len(p.result.Comments) == 5 {
									passed = inspectNativeResult(t, p, cache)
								}
								ended := false
								for _, hit := range p.hits {
									if hit.Cmd == "end" {
										pressNativeHit(p, hit)
										ended = p.machine.State == idle && p.result == nil
										break
									}
								}
								if !ended {
									t.Error("结束分析 did not return to the idle desktop pet")
								}
								close(done)
								w32("DestroyWindow", p.hwnd)
							}})
						}
					}
				}()
			}})
		}()
	})
	if err != nil {
		t.Fatal(err)
	}
	if !passed {
		t.Fatal("native message loop did not reach reveal with a real cached result")
	}
	t.Log("Native cancellation, real cached result, full reveal, five player cards and return to idle verified")
}

func TestNativeBusinessMinimum(t *testing.T) {
	fixture := os.Getenv("DOTA_PET_NATIVE_RESULT")
	if fixture == "" {
		t.Skip("opt-in Windows test uses a cached real result")
	}
	var real petResult
	if err := readJSON(fixture, &real); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	err := runDesktopPet(func(p *petWindow) {
		p.closePanel()
		p.cfg.Top = false
		p.makeTop()
		p.busy = true
		now := time.Now()
		p.machine.reset(searching, now)
		p.announceState(now)
		p.render(now, true)
		job := p.jobID
		states := []petStage{searching, downloading, watching, scoring, revealing}
		stage, presented := 0, p.machine.Presented
		workerFinished := time.Time{}
		var check func()
		check = func() {
			if time.Since(now) > 16*time.Second {
				t.Errorf("fast success stalled at %s", p.machine.State)
				w32("DestroyWindow", p.hwnd)
				return
			}
			if p.frameSignature.State != states[stage] {
				entered := p.machine.Start
				if stage+1 >= len(states) || p.frameSignature.State != states[stage+1] || presented.IsZero() {
					t.Errorf("unexpected presentation after %s: %s", states[stage], p.frameSignature.State)
					w32("DestroyWindow", p.hwnd)
					return
				}
				visibleFor := entered.Sub(presented)
				t.Logf("%s presented for %s", states[stage], visibleFor.Round(time.Millisecond))
				if visibleFor < 3*time.Second {
					t.Errorf("%s disappeared in %s", states[stage], visibleFor)
				}
				stage++
				presented = p.machine.Presented
			}
			if p.frameSignature.State != revealing {
				time.AfterFunc(47*time.Millisecond, func() { p.send(petJob{id: job, done: check}) })
				return
			}
			if workerFinished.IsZero() || workerFinished.Sub(now) >= time.Second {
				t.Error("the worker did not finish while the first stage was playing")
			}
			for _, failureAt := range states[:4] {
				began := time.Now()
				p.busy = true
				p.machine.reset(failureAt, began)
				p.announceState(began)
				p.render(began, true)
				p.machine.push(scoring, began)
				p.completeAnalysis(nil, problem("network", "测试网络错误"))
				if p.frameSignature.State != failed || len(p.machine.Next) != 0 || time.Since(began) > time.Second {
					t.Errorf("%s held back its failure screen", failureAt)
				}
			}
			began := time.Now()
			p.busy = true
			p.machine.reset(scoring, began)
			p.announceState(began)
			p.render(began, true)
			p.completeAnalysis(nil, petModelError{problem("timeout", "测试模型评分超时")})
			if p.frameSignature.State != failed || p.actionError != modelFailureLine {
				t.Error("AI scoring failure did not show the replay failure animation and AI bubble")
			}
			partial := &petResult{Score: real.Score, Names: real.Names}
			p.completeAnalysis(partial, petModelError{problem("rate", "测试点评限流")})
			hasRetry := false
			for _, hit := range p.hits {
				if hit.Cmd == "retry" {
					hasRetry = true
				}
			}
			if p.frameSignature.State != failed || p.actionError != modelFailureLine || p.reviewErr == nil ||
				p.result != partial || !hasRetry || len(p.machine.Next) != 0 || time.Since(began) > time.Second {
				t.Error("partial AI failure did not stay out of the reveal with a retry and preserved scores")
			}
			p.engine.provider = retryFixtureProvider{blockedPetProvider{t}, &real}
			p.petAction("retry", 0)
			if p.machine.State != scoring || !p.reviewBusy {
				t.Error("retry did not resume directly at AI commentary")
				w32("DestroyWindow", p.hwnd)
				return
			}
			retryJob, retryDeadline := p.jobID, time.Now().Add(5*time.Second)
			var checkRetry func()
			checkRetry = func() {
				if p.machine.State == revealing || time.Now().After(retryDeadline) {
					if p.machine.State != revealing || p.result == nil || p.result.Score != real.Score || !completePetResult(p.result) {
						t.Error("a successful commentary retry did not reveal the original scores and new commentary")
					}
					w32("DestroyWindow", p.hwnd)
					return
				}
				time.AfterFunc(47*time.Millisecond, func() { p.send(petJob{id: retryJob, done: checkRetry}) })
			}
			checkRetry()
		}
		time.AfterFunc(80*time.Millisecond, func() {
			for _, state := range states[1:4] {
				progress := &stageProgress{State: state, Percent: -1}
				p.send(petJob{id: job, progress: progress})
			}
			p.send(petJob{id: job, done: func() {
				workerFinished = time.Now()
				p.completeAnalysis(&real, nil)
				check()
			}})
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}

type retryFixtureProvider struct {
	blockedPetProvider
	fixture *petResult
}

func (p retryFixtureProvider) Review(_ context.Context, _ modelConfig, score *scoreTeam) ([]petComment, error) {
	if score != p.fixture.Score {
		p.t.Error("commentary retry replaced the saved score")
	}
	return p.fixture.Comments, nil
}

func pressNativeHit(p *petWindow, hit hitButton) {
	xy := hit.R.Min.Add(hit.R.Size().Div(2))
	l := uintptr(uint16(xy.X)) | uintptr(uint16(xy.Y))<<16
	w32("SendMessageW", p.hwnd, wmLeftDown, 1, l)
}

func inspectNativeResult(t *testing.T, p *petWindow, cache string) bool {
	t.Helper()
	result := p.result
	score := result.Score
	raw := filepath.Join(cache, strconv.FormatUint(score.Match, 10))
	var replay replayData
	if err := readJSON(filepath.Join(raw, fmt.Sprintf("replay-v%d.json", replaySchema)), &replay); err != nil {
		t.Error(err)
		return false
	}
	if path := os.Getenv("DOTA_PET_NATIVE_RESULT"); path != "" {
		var expected petResult
		if err := readJSON(path, &expected); err != nil {
			t.Error(err)
			return false
		}
		if !reflect.DeepEqual(expected.Score, score) || !reflect.DeepEqual(expected.Comments, result.Comments) {
			t.Error("native reveal differs from real source scores or model feedback")
			return false
		}
	}
	var seen [5]bool
	names := 0
	longest := result.Comments[0]
	for _, c := range result.Comments[1:] {
		if utf8.RuneCountInString(c.Text) > utf8.RuneCountInString(longest.Text) {
			longest = c
		}
	}
	screenshots := os.Getenv("DOTA_PET_NATIVE")
	var comparison *image.NRGBA
	for i, row := range score.Players {
		identity := false
		for _, src := range replay.Players {
			if src.Slot == row.Slot && src.Hero == row.Hero && normalizeAccount(src.Account) == row.Account {
				identity = true
				if strings.TrimSpace(src.Nickname) != "" {
					if result.displayName(row.Slot) != strings.TrimSpace(src.Nickname) {
						t.Error("nickname and hero belong to different replay players")
						return false
					}
					names++
				}
				break
			}
		}
		if !identity {
			t.Errorf("could not confirm captured roster at stable slot %d", row.Slot)
			return false
		}
		if p.minimapHeroIcon(row.Hero) == nil {
			t.Errorf("missing minimap icon for hero %d in slot %d", row.Hero, row.Slot)
			return false
		}
		for _, hit := range p.hits {
			if hit.Cmd == "pig" && hit.Slot == i {
				pressNativeHit(p, hit)
				comment := result.commentAtSlot(row.Slot)
				seen[i] = p.selected == i && comment != nil && p.revealExpression(revealEnd) == comment.Expression &&
					p.revealText(row) == row.reviewPrefix()+comment.Text
				s := sceneProjection{image.Rect(0, 0, p.surface.width, p.surface.height)}
				box := s.reviewBox()
				layout := p.fitDialogue(box, p.storyDialogue(revealEnd), s.size(23), s.size(15))
				if len(layout.rows)*layout.height > box.Dy() {
					t.Errorf("real review for slot %d overflows the cabinet dialogue", row.Slot)
					return false
				}
				if screenshots != "" {
					p.render(time.Now(), true)
					if row.Slot == longest.Slot {
						if err := dumpQAImage(&p.surface, filepath.Join(screenshots, "longest-review.png")); err != nil {
							t.Error(err)
							return false
						}
					}
					panel := captureQAImage(&p.surface, s.box(15, 69, 1050, 141))
					step := panel.Bounds().Dy() + 8
					if comparison == nil {
						comparison = image.NewNRGBA(image.Rect(0, 0, panel.Bounds().Dx(), step*len(score.Players)-8))
					}
					draw.Draw(comparison, panel.Bounds().Add(image.Pt(0, i*step)), panel, image.Point{}, draw.Src)
				}
				break
			}
		}
	}
	if seen != ([5]bool{true, true, true, true, true}) || score.Players[p.plan.Low].Slot != score.Low || score.Players[p.plan.High].Slot != score.High {
		t.Error("display cards, selected victim or crown slot mismatch")
		return false
	}
	p.petAction("pig", p.plan.Low)
	p.render(time.Now(), true)
	if screenshots != "" {
		if err := dumpQAImage(&p.surface, filepath.Join(screenshots, "real-score-reveal.png")); err != nil {
			t.Error(err)
			return false
		}
		if err := saveQAImage(comparison, filepath.Join(screenshots, "five-review-panels.png")); err != nil {
			t.Error(err)
			return false
		}
	}
	t.Logf("real match %d: %d replay nicknames confirmed; displayed low/high totals %d/%d", score.Match, names, score.Players[p.plan.Low].Total, score.Players[p.plan.High].Total)
	return true
}

func TestNativePetWindow(t *testing.T) {
	dir := os.Getenv("DOTA_PET_NATIVE")
	if dir == "" {
		t.Skip("opt-in tests require an interactive Windows desktop")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	now := time.Now()
	var checks int
	err := runDesktopPet(func(p *petWindow) {
		defer w32("DestroyWindow", p.hwnd)
		p.cfg.Top = false
		p.makeTop()
		if p.panel.page != "intro-account" {
			t.Error("missing initial account step")
		}
		write := func(id int, s string) { w32("SetWindowTextW", p.panel.fields[id], addr(utf16(s))) }
		write(fieldAccount, "abc")
		p.submitPanel()
		if !strings.Contains(p.panel.text(fieldStatus), "好友码") {
			t.Error("invalid account did not produce validation message")
		}
		write(fieldAccount, "76561197961500295")
		p.submitPanel()
		if p.panel.page != "intro-match" || p.cfg.Account != 1234567 {
			t.Error("failed to convert SteamID64 and advance")
		}
		write(fieldMatch, "not-a-match")
		p.submitPanel()
		if !strings.Contains(p.panel.text(fieldStatus), "比赛编号") {
			t.Error("invalid match did not produce a validation message")
		}
		write(fieldMatch, "42")
		p.submitPanel()
		if p.panel.page != "intro-key" {
			t.Error("missing AI setup step")
		}
		if w32("SendMessageW", p.panel.fields[fieldKey], 0x00d2, 0, 0) == 0 {
			t.Error("API field is unmasked")
		}
		p.panelCommand(btnMask)
		if w32("SendMessageW", p.panel.fields[fieldKey], 0x00d2, 0, 0) != 0 {
			t.Error("mask switch does not reveal")
		}
		stored := loadPetConfig(p.path)
		if stored.PendingMatch != 42 || stored.Account != 1234567 || stored.AIReady {
			t.Error("guide did not persist just the completed steps")
		}
		p.closePanel()
		work, _ := monitorAt(winPoint(p.anchor))
		p.cfg.Scale = 3
		p.anchor = image.Pt(work.Max.X-105, work.Max.Y-110)
		p.line.say(awakeLines[0], now, p.cfg.LetterMS, false)
		check := func(file string, stamp time.Time) {
			p.render(stamp, true)
			var r rect
			if w32("GetWindowRect", p.hwnd, addr(&r)) == 0 {
				t.Error("desktop pet window not created")
				return
			}
			got := image.Rect(int(r.L), int(r.T), int(r.R), int(r.B))
			if got.Dx() != p.surface.width || got.Dy() != p.surface.height || !got.In(work) {
				t.Errorf("%s window %v inconsistent with DIB or work area %v", file, got, work)
				return
			}
			if x := dumpQAImage(&p.surface, filepath.Join(dir, file+".png")); x != nil {
				t.Error(x)
				return
			}
			checks++
		}
		check("idle", now)
		actorBefore := p.actor.Add(p.origin)
		p.line.say("打得好👍🏽！这波太逗了😂，来碗饭🍚。", now, p.cfg.LetterMS, false)
		check("emoji", now)
		if actorBefore != p.actor.Add(p.origin) {
			t.Error("emoji bubble shifted the idle character")
		}
		p.line = speech{}
		p.lastAction = now.Add(-time.Duration(p.cfg.SleepSeconds+1) * time.Second)
		p.tick(now)
		if p.machine.State != sleeping {
			t.Error("idle timeout did not trigger sleep")
		}
		check("sleep", now.Add(p.art.lead(sleeping)+2*time.Second))
		sleepPixels := captureQAImage(&p.surface, p.actor)
		wakeStart := now.Add(3 * time.Second)
		p.activity(wakeStart)
		if p.machine.State != waking {
			t.Error("pet did not wake")
		}
		check("wake-start", wakeStart)
		if !bytes.Equal(sleepPixels.Pix, captureQAImage(&p.surface, p.actor).Pix) {
			t.Error("first wake frame changed the last visible sleep pose")
		}
		check("wake-end", wakeStart.Add(p.art.period(waking)-time.Millisecond))
		wakePixels := captureQAImage(&p.surface, p.actor)
		p.tick(wakeStart.Add(p.art.period(waking)))
		if p.machine.State != idle || !bytes.Equal(wakePixels.Pix, captureQAImage(&p.surface, p.actor).Pix) {
			t.Error("last wake frame did not match the first idle frame")
		}
		if actorBefore != p.actor.Add(p.origin) {
			t.Error("sleep and wake moved or resized the desktop actor")
		}
		p.drag = dragState{pressed: true, moving: true, started: now}
		check("drag", now.Add(120*time.Millisecond))
		p.drag = dragState{}
		p.busy = true
		p.machine.reset(downloading, now)
		p.machine.Percent = 64
		p.announceState(now)
		check("download", now.Add(350*time.Millisecond))
		p.busy = false
		var outcome petResult
		testResult := os.Getenv("DOTA_PET_NATIVE_RESULT")
		if testResult != "" {
			if err := readJSON(testResult, &outcome); err != nil {
				t.Error(err)
				return
			}
		} else {
			outcome.Score = &scoreTeam{Match: 42, Team: dire}
			for i, h := range []int{1, 2, 3, 4, 5} {
				outcome.Score.Players = append(outcome.Score.Players, scoredPlayer{Slot: 128 + i, Hero: h, HeroName: heroName(h, ""), Account: uint64(i + 1), Total: 60 + i, K: i, A: 4, D: 2})
			}
			rankScoreTeam(outcome.Score)
		}
		p.result = &outcome
		p.machine.reset(revealing, now)
		p.announceState(now)
		for i, cue := range revealSoundCues {
			p.render(now.Add(cue.at-2*time.Millisecond), true)
			if p.revealCue != i {
				t.Errorf("%s advanced before its frame", cue.name)
			}
			if os.Getenv("DOTA_PET_NATIVE_SOUND") == "1" {
				p.cfg.Sound, p.cfg.Volume = true, 100
			}
			p.render(now.Add(cue.at+time.Millisecond), true)
			if p.revealCue != i+1 {
				t.Errorf("%s did not advance on its rendered frame", cue.name)
			}
			if p.cfg.Sound {
				want, err := petAssets.ReadFile("assets/pet/audio-v2/" + cue.name + ".wav")
				if err != nil || !bytes.Equal(want, p.sound) {
					t.Errorf("Windows PlaySound did not accept %s", cue.name)
				}
			}
		}
		p.cfg.Sound = false
		p.machine.reset(revealing, now)
		p.announceState(now)
		check("ready-start", now.Add(time.Millisecond))
		ready := captureQAImage(&p.surface, image.Rect(0, 0, p.surface.width, p.surface.height))
		check("ready-hold", now.Add(revealReadyHold-time.Millisecond))
		if !bytes.Equal(ready.Pix, captureQAImage(&p.surface, ready.Bounds()).Pix) {
			t.Error("the full opening line did not stay on screen through the hold")
		}
		check("smoke", now.Add(revealHidden+30*time.Millisecond))
		check("scan", now.Add(revealScan+610*time.Millisecond))
		check("grab", now.Add(grabEnd+200*time.Millisecond))
		check("reveal", now.Add(revealEnd))
		// Include a full-width Chinese review and an inline icon at the limit.
		body := strings.Repeat("鲸", reviewMaxRunes-1) + "🐷"
		longText := "4/10/12 · 40分。\n" + body
		lineWidth := p.dialogueLayout("鲸鱼", 1000, 20).widest
		wrapped := p.dialogueLayout("鲸鱼。", lineWidth, 20)
		if len(wrapped.rows) != 2 || len(wrapped.rows[1]) != 1 || wrapped.rows[1][0].text != "鱼。" {
			t.Error("Chinese punctuation should wrap with the preceding character")
		}
		for _, width := range []int{540, 820, 1080} {
			s := sceneProjection{image.Rect(0, 0, width, width*sceneHeight/sceneWidth)}
			box := s.reviewBox()
			layout := p.fitDialogue(box, longText, s.size(23), s.size(15))
			if rows := box.Dy() / layout.height; rows < len(layout.rows) {
				t.Errorf("%d-character review at width %d needs %d lines, fits %d", reviewMaxRunes, width, len(layout.rows), rows)
			}
		}
		// Exercise all eight assets even when the live match uses fewer moods.
		originalComments := p.result.Comments
		slot := outcome.Score.Low
		for i, expression := range reviewExpressions {
			p.result.Comments = []petComment{{Slot: slot, Text: body, Expression: expression}}
			p.render(now.Add(revealEnd+400*time.Millisecond), true)
			s := sceneProjection{image.Rect(0, 0, p.surface.width, p.surface.height)}
			img := p.approved.reviewPortraits[i]
			box := s.reviewPortraitBox(img)
			if box.Max.X >= s.reviewBox().Min.X || box.Max.Y != s.point(0, dialogueSeam).Y+s.size(2) {
				t.Errorf("portrait %s does not dock within the left column: %v", expression, box)
				continue
			}
			compared := 0
			for y := 0; y < box.Dy(); y += 5 {
				for x := 0; x < box.Dx(); x += 5 {
					want := img.RGBAAt(x*img.Bounds().Dx()/box.Dx(), y*img.Bounds().Dy()/box.Dy())
					if want.A < 246 {
						continue
					}
					compared++
					got := p.surface.bits[(box.Min.Y+y)*p.surface.width+box.Min.X+x]
					for channel, expected := range [3]uint8{want.R, want.G, want.B} {
						value := uint8(got >> (16 - 8*channel))
						if value < expected || int(value)-int(expected) > 255-int(want.A) {
							t.Fatalf("portrait %s renders a different frame at %d/%d", expression, x, y)
						}
					}
				}
			}
			if compared == 0 {
				t.Errorf("portrait %s has no solid pixels", expression)
			}
		}
		p.result.Comments = originalComments
		p.render(now.Add(revealEnd+400*time.Millisecond), true)
		if err := dumpQAImage(&p.surface, filepath.Join(dir, "reveal-settled.png")); err != nil {
			t.Error(err)
		}
		var pigs int
		for _, h := range p.hits {
			if h.Cmd == "pig" {
				pigs++
			}
		}
		if pigs != 5 || p.selected != p.plan.Low {
			t.Fatal("reveal failed to provide all five selectable players")
		}
		p.petAction("pig", p.plan.High)
		if p.selected != p.plan.High {
			t.Error("best player commentary could not be selected")
		}
		row := &p.result.Score.Players[p.selected]
		source, position, reason := row.PositionSource, row.Position, row.Reasons[0]
		row.PositionSource, row.Position = "OpenDota position_est", 4
		row.Reasons[0] = "依据 PositionEstimate 和 lane_pos 展开支援。"
		p.petAction("details", 0)
		var labels []string
		for child := w32("GetWindow", p.panel.hwnd, 5); child != 0; child = w32("GetWindow", child, 2) {
			n := w32("GetWindowTextLengthW", child)
			buf := make([]uint16, n+1)
			w32("GetWindowTextW", child, addr(&buf[0]), n+1)
			labels = append(labels, syscall.UTF16ToString(buf))
		}
		shown := strings.Join(labels, "\n")
		for _, want := range []string{"本场评分详情", "OpenDota 推定为 4 号位", "号位推定 和 分路记录"} {
			if !strings.Contains(shown, want) {
				t.Errorf("native score details missing %q", want)
			}
		}
		for _, leak := range []string{"同分", "position_est", "positionestimate", "lane_pos"} {
			if strings.Contains(strings.ToLower(shown), leak) {
				t.Errorf("native score details showed %q", leak)
			}
		}
		if row.PositionSource != "OpenDota position_est" || row.Reasons[0] != "依据 PositionEstimate 和 lane_pos 展开支援。" {
			t.Error("the details panel rewrote model or internal source data")
		}
		row.PositionSource, row.Position, row.Reasons[0] = source, position, reason
		p.petAction("end", 0)
		if p.machine.State != idle || p.result != nil {
			t.Error("return to idle failed")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if checks != 13 {
		t.Fatalf("rendered %d of 13 visual states", checks)
	}
	if os.Getenv("DOTA_PET_NATIVE_SOUND") == "1" {
		t.Log("Windows PlaySound accepted all reveal cues on their presented frames")
	}
	t.Log("Win32 layered window, onboarding edits, masking, persistent progress, sleep, wake, drag, presentation and result controls verified")
}

func TestNativeDesktopTracks(t *testing.T) {
	dir := os.Getenv("DOTA_PET_NATIVE")
	if dir == "" {
		t.Skip("opt-in tests require an interactive Windows desktop")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	err := runDesktopPet(func(p *petWindow) {
		defer w32("DestroyWindow", p.hwnd)
		p.closePanel()
		work, _ := monitorAt(winPoint(p.anchor))
		p.anchor = work.Min.Add(work.Size().Div(2))
		now := time.Now()
		states := []petStage{idle, dragging, sleeping, waking, searching, downloading, watching, scoring, cachedStage, failed}
		var shots []*image.NRGBA
		largest := image.Point{}
		for _, state := range states {
			p.machine.reset(state, now)
			p.announceState(now)
			p.busy = state == searching || state == downloading || state == watching || state == scoring || state == cachedStage
			if state == downloading {
				p.machine.Percent = 63
			}
			if state == failed {
				p.actionError = "录像暂不可用。请换一场，或稍后重试。"
			}
			var positioned image.Rectangle
			track := p.art.tracks[state]
			expectedFrames := 4
			switch state {
			case sleeping:
				expectedFrames, p.wakeFrom = 7, 3
			case waking:
				expectedFrames = 6
			}
			if track.Frames != expectedFrames || !strings.HasPrefix(track.Sheet, "desk-") {
				t.Errorf("%s is missing its %d desktop sprites", state, expectedFrames)
				continue
			}
			seen := make(map[[32]byte]bool)
			elapsed := time.Millisecond
			for frame := range track.Frames {
				p.render(now.Add(elapsed), true)
				if p.frameSignature.Frame != frame {
					t.Errorf("%s rendered frame %d, expected %d", state, p.frameSignature.Frame, frame)
				}
				actor := p.actor.Add(p.origin)
				if frame == 0 {
					positioned = actor
				}
				if actor != positioned || !actor.In(work) {
					t.Errorf("%s frame %d moved the window's actor anchor", state, frame)
				}
				pixels := captureQAImage(&p.surface, p.actor)
				seen[sha256.Sum256(pixels.Pix)] = true
				if frame == 2 {
					shot := captureQAImage(&p.surface, image.Rect(0, 0, p.surface.width, p.surface.height))
					shots = append(shots, shot)
					largest = image.Pt(max(largest.X, shot.Bounds().Dx()), max(largest.Y, shot.Bounds().Dy()))
				}
				ms := track.MS
				if len(track.FrameMS) > 0 {
					ms = track.FrameMS[frame]
				}
				elapsed += time.Duration(ms) * time.Millisecond
			}
			if len(seen) != track.Frames {
				t.Errorf("%s only drew %d distinct frames", state, len(seen))
			}
		}
		const columns = 3
		cell := largest.Add(image.Pt(24, 24))
		canvas := image.NewNRGBA(image.Rect(0, 0, columns*cell.X, (len(shots)+columns-1)/columns*cell.Y))
		draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.NRGBA{R: 196, G: 208, B: 232, A: 255}), image.Point{}, draw.Src)
		for i, shot := range shots {
			b := shot.Bounds()
			dest := image.Pt(i%columns*cell.X+(cell.X-b.Dx())/2, i/columns*cell.Y+(cell.Y-b.Dy())/2)
			draw.Draw(canvas, b.Add(dest), shot, b.Min, draw.Over)
		}
		if err := saveQAImage(canvas, filepath.Join(dir, "desktop-art.png")); err != nil {
			t.Error(err)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNativeSettingsArtwork(t *testing.T) {
	dir := os.Getenv("DOTA_PET_NATIVE")
	if dir == "" {
		t.Skip("opt-in tests require an interactive Windows desktop")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	err := runDesktopPet(func(p *petWindow) {
		defer w32("DestroyWindow", p.hwnd)
		p.closePanel()
		savedDPI := p.ui
		for _, dpi := range []int{96, 144, 192} {
			p.ui = dpi
			monitor := image.Rect(-1600, -100, 0, 800)
			for _, actor := range []image.Rectangle{image.Rect(-1600, -100, -1420, 100), image.Rect(-180, 600, 0, 800)} {
				if menu := p.desktopMenuRect(monitor, actor); !menu.In(monitor) || menu.Overlaps(actor) {
					t.Errorf("menu at %d DPI overlaps the pet or exceeds the work area: %v", dpi, menu)
				}
			}
		}
		p.ui = savedDPI
		work, _ := monitorAt(winPoint(p.anchor))
		p.anchor = work.Max.Sub(image.Pt(100, 68))
		w32("SendMessageW", p.hwnd, wmRightUp, 0, 0)
		if !p.menu || len(p.hits) != 5 || p.hits[0].Cmd != "recent" || p.hits[1].Cmd != "last-result" ||
			p.hits[2].Cmd != "settings" || p.hits[3].Cmd != "minimize" || p.hits[4].Cmd != "quit" {
			t.Fatal("context menu did not expose the expected actions")
		}
		menu := p.desktopMenuRect(work, p.actor.Add(p.origin))
		if !menu.In(work) || menu.Overlaps(p.actor.Add(p.origin)) {
			t.Fatalf("context menu was not clamped beside the desktop pet: %v", menu)
		}
		if err := dumpQAImage(&p.surface, filepath.Join(dir, "context-menu.png")); err != nil {
			t.Fatal(err)
		}
		pressNativeHit(p, p.hits[2])
		if p.menu || p.panel.page != "user" {
			t.Fatal("settings did not open from the context menu")
		}

		for _, page := range []struct {
			name string
			tab  int
			want []int
		}{
			{"user", btnTabUser, []int{fieldAccount, btnVerify, btnReset, btnSubmit}},
			{"ai", btnTabAI, []int{fieldBase, fieldModel, fieldKey, fieldTimeout, btnMask, btnTest, btnSubmit}},
			{"pet", btnTabPet, []int{fieldScale, fieldTop, fieldSound, fieldVolume, btnHome, btnSubmit}},
			{"storage", btnTabStorage, []int{fieldCacheSize, btnCache, btnClearCache}},
			{"about", btnTabAbout, []int{btnLog, btnExport}},
		} {
			w32("SendMessageW", p.panel.hwnd, wmCommand, uintptr(page.tab), p.panel.fields[page.tab])
			if p.panel.page != page.name || !p.panel.settingsPage() {
				t.Fatalf("tab %s did not open", page.name)
			}
			for _, id := range page.want {
				if p.panel.fields[id] == 0 {
					t.Errorf("settings page %s is missing control %d", page.name, id)
				}
			}
			if page.name == "ai" {
				if w32("SendMessageW", p.panel.fields[fieldKey], 0x00d2, 0, 0) == 0 {
					t.Error("settings API key field is not masked by default")
				}
				p.panelCommand(btnMask)
				w32("SetFocus", p.panel.fields[fieldBase])
				if p.panel.text(inputHintBase+fieldKey) != "留空使用本机已保存凭据" || w32("IsWindowVisible", p.panel.fields[inputHintBase+fieldKey]) == 0 {
					t.Error("empty settings fields did not display the revised hint")
				}
				if w32("SendMessageW", p.panel.fields[fieldKey], 0x00d2, 0, 0) != 0 {
					t.Error("settings API key field did not unmask")
				}
				p.panelCommand(btnMask)
			}
			if page.name == "pet" {
				top, sound := p.cfg.Top, p.cfg.Sound
				w32("SendMessageW", p.panel.fields[fieldTop], 0x00f5, 0, 0)
				w32("SendMessageW", p.panel.fields[fieldSound], 0x00f5, 0, 0)
				w32("SendMessageW", p.panel.fields[btnSubmit], 0x00f5, 0, 0)
				if p.cfg.Top == top || p.cfg.Sound == sound {
					t.Error("settings toggle controls did not save")
				}
			}
			if page.name == "storage" {
				p.panelCacheSize(prettyBytes(cacheSize(p.engine.service.cache)))
			}
			var area rect
			w32("GetWindowRect", p.panel.hwnd, addr(&area))
			if !image.Rect(int(area.L), int(area.T), int(area.R), int(area.B)).In(work) {
				t.Errorf("settings page %s exceeds the monitor work area", page.name)
			}
			if err := dumpSettingsWindow(p.panel.hwnd, filepath.Join(dir, "settings-"+page.name+".png")); err != nil {
				t.Fatal(err)
			}
		}
		p.panelCommand(btnClose)
		if p.panel.hwnd != 0 {
			t.Error("settings panel did not close")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

func dumpSettingsWindow(hwnd uintptr, path string) error {
	shot, err := capturePanelWindow(hwnd)
	if err != nil {
		return err
	}
	return saveQAImage(shot, path)
}

func capturePanelWindow(hwnd uintptr) (*image.NRGBA, error) {
	var area rect
	w32("GetClientRect", hwnd, addr(&area))
	var shot pixelSurface
	if !shot.size(int(area.R), int(area.B)) {
		return nil, fmt.Errorf("could not allocate a panel test snapshot")
	}
	defer shot.close()
	w32("UpdateWindow", hwnd)
	if w32("PrintWindow", hwnd, shot.dc, 1) == 0 {
		return nil, fmt.Errorf("could not capture the panel window")
	}
	for i := range shot.bits {
		shot.bits[i] |= 0xff000000
	}
	region := g32("CreateRectRgn", 0, 0, 0, 0)
	if region != 0 {
		defer g32("DeleteObject", region)
		if w32("GetWindowRgn", hwnd, region) > 1 {
			for y := 0; y < shot.height; y++ {
				for x := 0; x < shot.width; x++ {
					if g32("PtInRegion", region, uintptr(x), uintptr(y)) == 0 {
						shot.bits[y*shot.width+x] = 0
					}
				}
			}
		}
	}
	return captureQAImage(&shot, image.Rect(0, 0, shot.width, shot.height)), nil
}

func TestNativeQuickInput(t *testing.T) {
	dir := os.Getenv("DOTA_PET_NATIVE")
	if dir == "" {
		t.Skip("opt-in tests require an interactive Windows desktop")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	err := runDesktopPet(func(p *petWindow) {
		defer w32("DestroyWindow", p.hwnd)
		p.closePanel()
		p.cfg.Account, p.cfg.AIReady = 1234567, true
		work, _ := monitorAt(winPoint(p.anchor))
		for i, scale := range []int{3, 2, 6} {
			p.cfg.Scale = scale
			if i == 0 {
				p.anchor = work.Min.Add(work.Size().Div(2))
			} else {
				p.cfg.X, p.cfg.Y = work.Max.X-2, work.Max.Y-2
				p.resetAnchor(false)
			}
			now := time.Now()
			p.machine.reset(idle, now)
			p.line = speech{}
			p.render(now, true)
			anchor, actor := p.anchor, p.actor.Add(p.origin)
			foreground := w32("GetForegroundWindow")
			center := p.actor.Min.Add(p.actor.Size().Div(2))
			w32("SendMessageW", p.hwnd, wmMouseMove, 0, uintptr(uint16(center.X))|uintptr(uint16(center.Y))<<16)
			q := &p.panel
			if q.page != "quick" || q.hwnd == 0 {
				t.Fatalf("hover did not open the bar at scale %d", scale)
			}
			p.render(now, true)
			if p.anchor != anchor || p.actor.Add(p.origin) != actor || w32("GetForegroundWindow") != foreground {
				t.Error("opening the bar moved the pet or took foreground focus")
			}
			var area rect
			w32("GetWindowRect", q.hwnd, addr(&area))
			box := image.Rect(int(area.L), int(area.T), int(area.R), int(area.B))
			pet := captureQAImage(&p.surface, p.actor)
			lo, hi := pet.Bounds().Dx(), 0
			for y := 0; y < pet.Bounds().Dy(); y++ {
				for x := 0; x < pet.Bounds().Dx(); x++ {
					if pet.NRGBAAt(x, y).A >= 128 {
						lo, hi = min(lo, x), max(hi, x+1)
					}
				}
			}
			if !box.In(work) || box.Min.Y <= actor.Max.Y || box.Dx() > 2*(hi-lo) {
				t.Errorf("bar at scale %d is not below the pet, inside the screen, and within twice the visible width (bar %v, pet width %d)", scale, box, hi-lo)
			}
			hint := q.fields[inputHintBase+fieldMatch]
			if q.text(inputHintBase+fieldMatch) != quickMatchHint || q.text(fieldMatch) != "" || w32("IsWindowVisible", hint) == 0 {
				t.Error("empty hover input is missing its visible hint")
			}
			if i <= 1 {
				panel, err := capturePanelWindow(q.hwnd)
				if err != nil {
					t.Fatal(err)
				}
				if panel.Bounds().Dy() != q.px(30) || panel.NRGBAAt(0, 0).A != 0 ||
					panel.NRGBAAt(panel.Bounds().Dx()/2, q.px(4)) != (color.NRGBA{R: 255, G: 255, B: 255, A: 255}) {
					t.Error("hover input is missing its compact rounded white frame")
				}
				bounds := actor.Union(box).Inset(-18)
				preview := image.NewNRGBA(image.Rectangle{Max: bounds.Size()})
				draw.Draw(preview, preview.Bounds(), image.NewUniform(color.NRGBA{R: 196, G: 208, B: 232, A: 255}), image.Point{}, draw.Src)
				draw.Draw(preview, actor.Sub(bounds.Min), pet, image.Point{}, draw.Over)
				draw.Draw(preview, box.Sub(bounds.Min), panel, image.Point{}, draw.Over)
				file := [...]string{"quick-input.png", "quick-input-small.png"}[i]
				if err := saveQAImage(preview, filepath.Join(dir, file)); err != nil {
					t.Fatal(err)
				}
			}
			field := q.fields[fieldMatch]
			w32("SendMessageW", q.hwnd, wmCommand, uintptr(inputHintBase+fieldMatch), hint)
			if w32("GetFocus") != field {
				t.Error("clicking the hint did not focus the input")
			}
			w32("SendMessageW", field, 0x0102, uintptr('9'), 0)
			if q.text(fieldMatch) != "9" {
				t.Error("focused match field did not accept keyboard input")
			}
			w32("SetWindowTextW", field, addr(utf16("abc")))
			if w32("IsWindowVisible", hint) != 0 || !p.submitQuickOnEnter(winMessage{hwnd: field, message: wmKeyDown, w: 13}) || !strings.Contains(p.line.text, "比赛编号") {
				t.Error("Enter did not validate the input or the hint obscured typed text")
			}
			p.line = speech{}
			w32("SendMessageW", q.fields[btnSubmit], 0x00f5, 0, 0)
			if !strings.Contains(p.line.text, "比赛编号") {
				t.Error("the enter icon did not submit through the same validation")
			}
			p.closePanel()
			if p.anchor != anchor {
				t.Error("closing the bar moved the pet")
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

func dumpQAImage(d *pixelSurface, path string) error {
	return saveQAImage(captureQAImage(d, image.Rect(0, 0, d.width, d.height)), path)
}

func captureQAImage(d *pixelSurface, region image.Rectangle) *image.NRGBA {
	area := region.Intersect(image.Rect(0, 0, d.width, d.height))
	img := image.NewNRGBA(image.Rectangle{Max: area.Size()})
	for y := range area.Dy() {
		from := (area.Min.Y+y)*d.width + area.Min.X
		for x, v := range d.bits[from : from+area.Dx()] {
			i := img.PixOffset(x, y)
			img.Pix[i] = byte(v >> 16)
			img.Pix[i+1] = byte(v >> 8)
			img.Pix[i+2] = byte(v)
			img.Pix[i+3] = byte(v >> 24)
		}
	}
	return img
}

func saveQAImage(img image.Image, path string) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("write native QA screenshot: %w", err)
	}
	defer f.Close()
	return png.Encode(f, img)
}
