//go:build windows

package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"math/rand/v2"
	"strings"
	"time"
)

const (
	uiFrame  uint32 = 0xff101d37
	uiPanel  uint32 = 0xff17294a
	uiWell   uint32 = 0xff21375d
	uiEdge   uint32 = 0xff42668d
	uiAccent uint32 = 0xff6aead9
	uiGold   uint32 = 0xffffd487
	uiText   uint32 = 0xffeff4ff
	uiMuted  uint32 = 0xffb1c5df
	uiPink   uint32 = 0xfff6abae
)

type hitButton struct {
	R    image.Rectangle
	Cmd  string
	Slot int
}
type renderState struct {
	State                                 petStage
	Frame, Percent, Selected, Talk, Epoch int
	MenuHover                             int
	Drag, Menu, Details                   bool
	Width, Height                         int
	At                                    image.Point
}

func (p *petWindow) track(s petStage, t time.Duration, x, y, w, h int) {
	frame := p.art.frame(s, t)
	p.drawTrackFrame(s, frame, image.Rect(x, y, x+w, y+h))
}

func (p *petWindow) drawTrackFrame(s petStage, frame int, target image.Rectangle) {
	track := p.art.tracks[s]
	p.surface.sprite(p.art.sheets[track.Sheet], image.Rect(frame*track.Width, track.Row*track.Height, (frame+1)*track.Width, (track.Row+1)*track.Height),
		target.Min.X, target.Min.Y, target.Dx(), target.Dy())
}

func (p *petWindow) button(r image.Rectangle, txt, action string, slot int, primary bool) {
	edge, fill, ink := uiEdge, uiWell, uiText
	if primary {
		edge, fill, ink = uiAccent, 0xff204955, uiAccent
	}
	p.surface.pixelBox(r, edge, fill, max(1, p.ui/90))
	p.pixelText(r.Inset(max(2, p.ui/42)), txt, max(11, 13*p.ui/96), ink, 0x25)
	p.hits = append(p.hits, hitButton{r, action, slot})
}

func (p *petWindow) desktopActor(work image.Rectangle, state petStage) image.Rectangle {
	pixel := min(max(1, p.cfg.Scale*p.ui/96), max(1, work.Dy()/190))
	h := 64 * pixel
	track := p.art.tracks[state]
	w := h
	if track.Height > 0 {
		w = h * track.Width / track.Height
	}
	size := image.Pt(w, h)
	at := clampPoint(p.anchor.Sub(image.Pt(w/2, h)), size, work)
	return image.Rectangle{Min: at, Max: at.Add(size)}
}

func (p *petWindow) desktopDialogue(work, actor image.Rectangle, text string, state petStage) (image.Rectangle, dialogueLayout, int, int) {
	if text == "" {
		return image.Rectangle{}, dialogueLayout{}, 0, 0
	}
	pad, tail := max(6, 8*p.ui/96), max(4, 8*p.ui/96)
	w := actor.Dx()
	center := actor.Min.X + w/2
	idleTrack := p.art.tracks[idle]
	idleWidth := actor.Dy() * min(idleTrack.Width, p.art.idleVisibleWidth+30) / idleTrack.Height
	if state == idle || state == sleeping || state == waking {
		w = min(w, idleWidth)
	}
	if anchor := p.art.tracks[state].BubbleX; anchor > 0 {
		center = actor.Min.X + actor.Dx()*anchor/100
		w = min(w, idleWidth)
	}
	layout := p.dialogueLayout(text, w-2*pad, max(10, 14*p.ui/96))
	gap := tail + max(4, p.ui/25)
	y := actor.Min.Y - gap
	room := y - work.Min.Y - 2*pad
	lines := min(len(layout.rows), max(0, room/max(1, layout.height)))
	if lines == 0 {
		return image.Rectangle{}, layout, pad, tail
	}
	w = min(w, max(48, layout.widest+2*pad))
	h := lines*layout.height + 2*pad
	x := max(work.Min.X, min(center-w/2, work.Max.X-w))
	return image.Rect(x, y-h, x+w, y), layout, pad, tail
}

func (p *petWindow) render(now time.Time, force bool) {
	if p.windowLayer.hide {
		return
	}
	work, dpi := monitorAt(winPoint(p.anchor))
	p.ui = dpi
	state := p.machine.State
	elapsed := now.Sub(p.machine.Start)
	if p.drag.moving && state != failed && state != revealing {
		state, elapsed = dragging, now.Sub(p.drag.started)
	}
	bubble := p.line.visible(now)
	if p.menu {
		bubble = ""
	}
	if p.actionError != "" && state == failed {
		bubble = p.actionError
	}
	key := renderState{State: state, Frame: p.art.frame(state, elapsed), Percent: p.machine.Percent, Selected: p.selected, Talk: len(bubble), Epoch: p.epoch, Drag: p.drag.moving, Menu: p.menu, Details: p.details, At: p.anchor}
	if state == revealing {
		p.renderReveal(work, elapsed, key, force)
		return
	}
	if state == watching && elapsed >= 2*p.art.period(watching) && p.watchLine != "" {
		bubble = p.watchLine
		key.Talk = len(bubble)
	}
	actor := p.desktopActor(work, state)
	s := func(n int) int { return max(1, n*dpi/96) }
	bubbleBox, layout, pad, tail := p.desktopDialogue(work, actor, bubble, state)
	var menuBox image.Rectangle
	if p.menu {
		menuBox = p.desktopMenuRect(work, actor)
		mouse := cursorNow()
		for i, row := range p.desktopMenuRows(menuBox) {
			if image.Pt(int(mouse.X), int(mouse.Y)).In(row) {
				key.MenuHover = i + 1
			}
		}
	}
	buttons := !p.menu && (state == failed || p.busy)
	barW := min(s(338), work.Dx())
	barH := 0
	if buttons || state == downloading {
		barH = s(36)
	}
	if state == downloading {
		barH = s(51)
		if p.machine.Percent < 0 {
			key.Frame = int(elapsed.Milliseconds() / 130)
		}
	}
	barTop := clampPoint(image.Pt((actor.Min.X+actor.Max.X-barW)/2, actor.Max.Y), image.Pt(barW, barH), work)
	bar := image.Rectangle{Min: barTop, Max: barTop.Add(image.Pt(barW, barH))}
	bounds := actor.Union(bar).Union(menuBox)
	if !bubbleBox.Empty() {
		outer := bubbleBox
		outer.Max.Y += tail
		bounds = bounds.Union(outer)
	}
	origin := bounds.Min
	key.Width, key.Height, key.At = bounds.Dx(), bounds.Dy(), origin
	if !force && p.frameSignature == key {
		return
	}
	if !p.surface.size(bounds.Dx(), bounds.Dy()) {
		return
	}
	clear(p.surface.bits)
	p.hits = p.hits[:0]
	p.actor = actor.Sub(origin)
	if state == waking {
		switch {
		case p.wakeFrom < p.art.tracks[sleeping].LoopFrom && key.Frame > p.wakeFrom:
			p.drawTrackFrame(idle, 0, p.actor)
		case p.wakeFrom < p.art.tracks[sleeping].LoopFrom:
			p.drawTrackFrame(sleeping, p.wakeFrom-key.Frame, p.actor)
		case key.Frame == 0:
			p.drawTrackFrame(sleeping, p.wakeFrom, p.actor)
		default:
			p.drawTrackFrame(waking, key.Frame, p.actor)
		}
	} else {
		p.track(state, elapsed, p.actor.Min.X, p.actor.Min.Y, p.actor.Dx(), p.actor.Dy())
	}
	if !bubbleBox.Empty() {
		r := bubbleBox.Sub(origin)
		p.whiteDialogue(r, layout, pad, tail)
		if state != failed {
			p.hits = append(p.hits, hitButton{r, "skip", 0})
		}
	}
	bar = bar.Sub(origin)
	if p.menu {
		p.paintDesktopMenu(menuBox.Sub(origin), key.MenuHover)
	} else if state == failed {
		y := bar.Min.Y
		gap := s(4)
		for i, b := range []struct{ txt, action string }{{"重试", "retry"}, {"修改配置", "settings"}, {"重新输入", "input"}, {"待机", "idle"}} {
			p.button(image.Rect(bar.Min.X+i*barW/4+gap, y, bar.Min.X+(i+1)*barW/4-gap, y+s(30)), b.txt, b.action, 0, i == 0)
		}
	} else if p.busy {
		y := bar.Min.Y
		if state == downloading {
			progress := image.Rect(bar.Min.X+s(10), y, bar.Max.X-s(10), y+s(13))
			p.surface.pixelBox(progress, uiEdge, uiPanel, max(1, s(2)))
			inside := progress.Inset(s(3))
			if p.machine.Percent >= 0 {
				p.surface.fill(image.Rect(inside.Min.X, inside.Min.Y, inside.Min.X+inside.Dx()*p.machine.Percent/100, inside.Max.Y), uiAccent)
				p.pixelText(progress, fmt.Sprintf("%d%%", p.machine.Percent), s(9), uiText, 0x25)
			} else {
				march := max(1, inside.Dx()-s(40))
				x := inside.Min.X + int(elapsed.Milliseconds()/7)%march
				p.surface.fill(image.Rect(x, inside.Min.Y, x+s(40), inside.Max.Y), uiAccent)
			}
			y += s(16)
		}
		middle := (bar.Min.X + bar.Max.X) / 2
		p.button(image.Rect(middle-s(56), y, middle+s(56), y+s(30)), "取消任务", "cancel", 0, false)
	}
	p.origin = origin
	if p.surface.present(p.hwnd, origin) {
		p.frameSignature = key
		p.machine.present(state, time.Now())
	}
}

func (p *petWindow) revealText(s scoredPlayer) string {
	if c := p.result.commentAtSlot(s.Slot); c != nil {
		return s.reviewPrefix() + publicScoreText(c.Text)
	}
	return s.reviewPrefix()
}

func (p *petWindow) minimapHeroIcon(id int) image.Image {
	if img, ok := p.heroes[id]; ok {
		return img
	}
	code := heroes[id].Code
	raw := bundledArtwork(artworkRequest{ID: id, Group: "minimap", Code: strings.TrimPrefix(code, "npc_dota_hero_")})
	if len(raw) == 0 {
		p.heroes[id] = nil
		return nil
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		img = nil
	}
	p.heroes[id] = img
	return img
}

func randomLine(list []string) string { return list[rand.IntN(len(list))] }
