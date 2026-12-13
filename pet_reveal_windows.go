//go:build windows

package main

import (
	"fmt"
	"image"
	"math"
	"strings"
	"time"
)

type sceneProjection struct{ frame image.Rectangle }

func (s sceneProjection) point(x, y float64) image.Point {
	if y >= dialogueSeam {
		y += dialogueExtra
	}
	return s.frame.Min.Add(image.Pt(
		int(math.Round(x*float64(s.frame.Dx())/sceneWidth)),
		int(math.Round(y*float64(s.frame.Dy())/sceneHeight)),
	))
}
func (s sceneProjection) box(x, y, w, h float64) image.Rectangle {
	return image.Rectangle{Min: s.point(x, y), Max: s.point(x+w, y+h)}
}
func (s sceneProjection) size(px float64) int {
	return max(1, int(math.Round(px*float64(s.frame.Dx())/sceneWidth)))
}

func (s sceneProjection) reviewBox() image.Rectangle {
	box := s.box(285, 90, 740, dialogueSeam-90)
	box.Max.Y -= s.size(8)
	return box
}

func (s sceneProjection) reviewPortraitBox(img image.Image) image.Rectangle {
	// Anchor the bust to the inside of the bubble's lower border. Reserve
	// the text column independently of the expression or review length.
	center := s.point(156, 0).X
	bottom := s.point(0, dialogueSeam).Y + s.size(2)
	height := s.size(233)
	width := round(float64(height) * float64(img.Bounds().Dx()) / float64(img.Bounds().Dy()))
	return image.Rect(center-width/2, bottom-height, center-width/2+width, bottom)
}

func (s sceneProjection) heroBox(x float64, img image.Image) image.Rectangle {
	const width = 64.0
	height := width * float64(img.Bounds().Dy()) / float64(img.Bounds().Dx())
	return s.box(x-width/2, 748-height/2, width, height)
}

func round(n float64) int { return int(math.Round(n)) }

func (p *petWindow) renderReveal(work image.Rectangle, elapsed time.Duration, key renderState, force bool) {
	if p.result == nil || p.result.Score == nil {
		return
	}
	t := min(elapsed, revealDuration)
	actor := p.desktopActor(work, idle)
	scale := min(.76*float64(p.ui)/96, float64(work.Dx()-8)/sceneWidth, float64(work.Dy()-8)/sceneHeight)
	if scale <= 0 {
		return
	}
	stageSize := image.Pt(round(sceneWidth*scale), round(sceneHeight*scale))
	stageTop := clampPoint(p.anchor.Sub(image.Pt(stageSize.X/2, stageSize.Y)), stageSize, work)
	stage := image.Rectangle{Min: stageTop, Max: stageTop.Add(stageSize)}
	from := actor.Min.Add(actor.Size().Div(2))
	to := stage.Min.Add(stage.Size().Div(2))
	u := easeOut(between(t, revealPop, revealFull))
	center := image.Pt(round(float64(from.X)+float64(to.X-from.X)*u), round(float64(from.Y)+float64(to.Y-from.Y)*u))
	zoom := .62 + .38*u
	sized := image.Pt(round(float64(stageSize.X)*zoom), round(float64(stageSize.Y)*zoom))
	cabinet := image.Rectangle{Min: center.Sub(sized.Div(2)), Max: center.Sub(sized.Div(2)).Add(sized)}
	if t >= revealFull {
		cabinet = stage
	}
	speechBox, openLayout, pad, tail := p.desktopDialogue(work, actor, revealReadyLine, idle)
	reference := p.approved.idle.Bounds()
	fogScale := float64(actor.Dy()*reference.Dx()/reference.Dy()) / 220
	bounds := stage
	switch {
	case t < revealBurst:
		bounds = actor
		if !speechBox.Empty() {
			speechBoxBounds := speechBox
			speechBoxBounds.Max.Y += tail
			bounds = bounds.Union(speechBoxBounds)
		}
	case t < revealClear:
		radius := image.Pt(round(465*fogScale), round(280*fogScale))
		bounds = stage.Union(actor).Union(image.Rectangle{Min: from.Sub(radius), Max: from.Add(radius)})
	}
	bounds = bounds.Intersect(work)
	key.Frame = int(t.Milliseconds() / 33)
	key.Width, key.Height, key.At = bounds.Dx(), bounds.Dy(), bounds.Min
	if !force && p.frameSignature == key {
		return
	}
	if !p.surface.size(bounds.Dx(), bounds.Dy()) {
		return
	}
	p.hits = p.hits[:0]
	clear(p.surface.bits)
	if t < revealHidden {
		at := actor.Min.Sub(bounds.Min)
		p.track(idle, 0, at.X, at.Y, actor.Dx(), actor.Dy())
		if t < revealBurst && !speechBox.Empty() {
			p.whiteDialogue(speechBox.Sub(bounds.Min), openLayout, pad, tail)
		}
	}
	if t > revealPop {
		s := sceneProjection{cabinet.Sub(bounds.Min)}
		opacity := uint8(round(255 * easeOut(between(t, revealPop, revealPop+220*time.Millisecond))))
		p.surface.approvedSprite(p.approved.plate, s.frame, opacity)
		if t >= revealPop+110*time.Millisecond {
			p.paintReveal(s, t)
		}
	}
	if t > revealBurst && t < revealClear {
		// The fog follows the actor into the clamped window near screen edges.
		p.paintRevealFog(t, center.Sub(bounds.Min), fogScale)
	}
	p.actor = actor.Sub(bounds.Min)
	p.origin = bounds.Min
	if p.surface.present(p.hwnd, bounds.Min) {
		p.frameSignature = key
		p.advanceRevealSounds(t)
	}
}

func (p *petWindow) paintRevealFog(t time.Duration, center image.Point, scale float64) {
	drift := smooth(between(t, revealHidden, revealClear))
	puffs := [...]struct {
		x, y, rx, ry, drift float64
		delay               time.Duration
	}{
		{0, 0, 206, 203, -6, 0}, {-119, -68, 127, 112, -87, 20 * time.Millisecond}, {115, -79, 132, 115, 93, 14 * time.Millisecond},
		{-25, -149, 108, 104, -27, 30 * time.Millisecond}, {71, -133, 88, 90, 12, 35 * time.Millisecond},
		{-139, 66, 115, 104, -93, 28 * time.Millisecond}, {148, 53, 113, 105, 83, 38 * time.Millisecond},
		{-58, 135, 106, 89, -46, 41 * time.Millisecond}, {72, 124, 110, 100, 61, 47 * time.Millisecond},
	}
	for _, puff := range puffs {
		fly := easeOut(between(t, revealBurst+puff.delay, revealHidden+20*time.Millisecond+puff.delay))
		fade := 1 - smooth(between(t, revealPop-90*time.Millisecond+puff.delay, revealClear))
		if fly <= 0 || fade <= 0 {
			continue
		}
		x := center.X + round((puff.x*fly+puff.drift*drift)*scale)
		y := center.Y + round((puff.y*fly-36*drift)*scale)
		w := round(puff.rx * fly * (1 + .22*drift) * scale)
		h := round(puff.ry * fly * (1 + .22*drift) * scale)
		opacity := uint8(round(255 * fade * easeOut(min(1, fly*2))))
		p.surface.approvedSprite(p.approved.fog, image.Rect(x-w, y-h, x+w, y+h), opacity)
	}
}

func (p *petWindow) paintReveal(s sceneProjection, t time.Duration) {
	score := p.result.Score
	d := &p.surface
	message := p.storyDialogue(t)
	dialogue := s.reviewBox()
	portrait := p.approved.reviewPortraits[p.revealExpression(t).spriteIndex()]
	d.approvedSprite(portrait, s.reviewPortraitBox(portrait), 255)
	if t >= commentAt {
		full := p.storyDialogue(revealEnd)
		layout := p.fitDialogue(dialogue, full, s.size(23), s.size(15))
		dialogue.Min.Y += max(0, (dialogue.Dy()-len(layout.rows)*layout.height)/2)
		if message != full {
			layout = p.dialogueLayout(message, dialogue.Dx(), layout.size)
		}
		p.drawDialogue(dialogue, layout, 0xffedf5ff)
	} else {
		p.drawDialogue(dialogue, p.fitDialogue(dialogue, message, s.size(31), s.size(22)), 0xffedf5ff)
	}
	if t >= revealScan && t < grabEnd {
		p.hits = append(p.hits, hitButton{dialogue, "skip", 0})
	}
	// Every card and action comes from the same ordered score row. The
	// approved background contains no placeholder portraits or values.
	for i, player := range score.Players {
		slot := approvedSlots[i]
		var ink = slot.ink
		r := s.box(float64(slot.left+8), 705, float64(slot.right-slot.left-16), 166)
		x := float64(slot.x)
		if img := p.minimapHeroIcon(player.Hero); img != nil {
			hero := s.heroBox(x, img)
			d.sprite(img, img.Bounds(), hero.Min.X, hero.Min.Y, hero.Dx(), hero.Dy())
		} else {
			p.pixelText(s.box(x-67, 716, 134, 64), heroName(player.Hero, player.HeroName), s.size(20), uiText, 0x25|0x8000)
		}
		name := strings.Map(func(r rune) rune {
			if r < 32 || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
				return -1
			}
			return r
		}, p.result.displayName(player.Slot))
		p.pixelText(s.box(float64(slot.left+10), 786, float64(slot.right-slot.left-20), 34), name, s.size(22), ink, 0x25|0x8000)
		from := gradesStart + time.Duration(i)*240*time.Millisecond
		if t >= from {
			n := round(float64(player.Total) * easeOut(between(t, from, from+490*time.Millisecond)))
			color := uiText
			if i == p.plan.High {
				color = uiGold
			}
			if i == p.plan.Low {
				color = uiPink
			}
			p.pixelText(s.box(x-69, 823, 138, 45), fmt.Sprintf("%d分", n), s.size(43), color, 0x25)
		}
		if t >= revealEnd {
			if i == p.selected {
				d.fill(image.Rect(r.Min.X, r.Max.Y-s.size(3), r.Max.X, r.Max.Y), ink)
			}
			hit := s.box(float64(slot.left), 524, float64(slot.right-slot.left), 361)
			if i == p.plan.Low {
				hit.Min.Y = s.point(0, 444).Y
			}
			p.hits = append(p.hits, hitButton{hit, "pig", i})
		}
	}
	for i := range score.Players {
		if t < grabEnd || i != p.plan.Low {
			p.paintRevealPig(s, t, i)
		}
	}
	p.paintRevealClaw(s, t)
	if t >= grabEnd {
		p.paintRevealPig(s, t, p.plan.Low)
	}
	p.paintRevealSparks(s, t, float64(approvedSlots[p.plan.Low].x), 594, grabEnd, 600*time.Millisecond)
	p.paintRevealCrown(s, t)
	if t >= revealEnd {
		primary := s.box(845, 938, 235, 86)
		d.approvedSprite(p.approved.button, primary, uint8(round(255*easeOut(between(t, revealEnd, revealEnd+320*time.Millisecond)))))
		p.hits = append(p.hits, hitButton{primary, "end", 0})
		p.button(s.box(48, 947, 137, 52), scoreDetailsLabel, "details", 0, false)
		p.button(s.box(199, 947, 137, 52), "重播揭晓", "replay-reveal", 0, false)
		match := fmt.Sprintf("%s  #%d", teamName(score.Team), score.Match)
		label, edge := s.box(384, 948, 400, 45), s.size(2)
		for _, d := range [...]image.Point{{X: -edge}, {X: edge}, {Y: -edge}, {Y: edge}} {
			p.pixelText(label.Add(d), match, s.size(21), 0xff111a36, 0x25)
		}
		p.pixelText(label, match, s.size(21), uiText, 0x25)
	}
}

func (p *petWindow) revealExpression(t time.Duration) reviewExpression {
	if t >= commentAt {
		slot := p.result.Score.Players[p.selected].Slot
		if c := p.result.commentAtSlot(slot); c != nil && c.Expression.spriteIndex() >= 0 {
			return c.Expression
		}
	}
	return calmReviewExpression
}

func (p *petWindow) storyDialogue(t time.Duration) string {
	switch {
	case t < revealPigs+780*time.Millisecond:
		return "准备开抓……"
	case t < revealScan:
		return ""
	case t < grabEnd:
		if p.line.skipped {
			return revealLine
		}
		due := t - (revealScan + 260*time.Millisecond)
		if due < 0 {
			return ""
		}
		return dialoguePrefix(revealLine, int(due/(66*time.Millisecond))+1)
	case t < commentAt:
		return "抓到了！\n" + p.result.displayName(p.result.Score.Low) + "，是你！"
	default:
		row := p.result.Score.Players[p.selected]
		message := p.revealText(row)
		prefix := row.reviewPrefix()
		body := strings.TrimSpace(strings.TrimPrefix(message, prefix))
		if t < revealEnd && !p.line.skipped && p.selected == p.plan.Low {
			glyphs := len(dialogueGlyphs(body))
			pace := min(55*time.Millisecond, (revealEnd-commentAt-260*time.Millisecond)/time.Duration(max(1, glyphs)))
			body = dialoguePrefix(body, int(max(0, t-commentAt-140*time.Millisecond)/pace)+1)
		}
		return prefix + "\n" + body
	}
}

func (p revealPlan) ride(t time.Duration) (x, top, lift float64) {
	x = sceneWidth * p.clawX(t)
	plunge := easeOut(between(t, hoverEnd, grabEnd))
	lift = smooth(between(t, grabEnd+140*time.Millisecond, liftEnd))
	top = 353 + 116*plunge - 98*lift
	if t < hoverEnd {
		top += math.Sin(t.Seconds()*6) * 3
	} else if t < grabEnd+150*time.Millisecond && t >= grabEnd {
		top += math.Sin((t-grabEnd).Seconds()*59) * 3
	}
	return
}

func (p *petWindow) paintRevealClaw(s sceneProjection, t time.Duration) {
	if t < revealScan-220*time.Millisecond {
		return
	}
	d := &p.surface
	x, y, _ := p.plan.ride(t)
	in := easeOut(between(t, revealScan-220*time.Millisecond, revealScan+100*time.Millisecond))
	y -= 42 * (1 - in)
	// The rail carriage and its cable follow the already selected slot.
	d.roundedFill(s.box(x-27, 301, 54, 31), s.size(4), 0xff211d44)
	d.roundedFill(s.box(x-21, 306, 42, 22), s.size(3), 0xffe0b36f)
	d.fill(s.box(x-10, 309, 20, 15), 0xff455281)
	d.fill(s.box(x-3, 327, 3, y-310), 0xff7788c4)
	d.fill(s.box(x+2, 327, 3, y-310), 0xffd5ddfb)
	d.roundedFill(s.box(x-13, y-4, 26, 22), s.size(10), 0xff211d44)
	d.roundedFill(s.box(x-9, y, 18, 15), s.size(7), 0xffb7caec)
	form := 0
	speed := sceneWidth * (p.plan.clawX(t+18*time.Millisecond) - p.plan.clawX(t-18*time.Millisecond)) / 300
	switch {
	case t >= grabEnd+60*time.Millisecond:
		form = 3
	case t >= hoverEnd:
		form = 2
	case math.Abs(speed) > .087:
		form = 1
	}
	img := p.approved.maid[form]
	h := 169.0
	if form == 3 {
		h = 166
	}
	w := h * float64(img.Bounds().Dx()) / float64(img.Bounds().Dy())
	if t < hoverEnd {
		x += max(-9, min(9, -speed*9))
	}
	d.approvedSprite(img, s.box(x-w/2, y, w, h), uint8(round(255*in)))
}

func (p *petWindow) paintRevealPig(s sceneProjection, t time.Duration, i int) {
	start := revealPigs + time.Duration(i)*108*time.Millisecond
	if t < start {
		return
	}
	progress := easeOut(between(t, start, start+460*time.Millisecond))
	jolly := t >= grabEnd
	caught := jolly && i == p.plan.Low
	img := p.approved.pigs[i]
	w := 137.0
	x := float64(approvedSlots[i].x)
	shift := 0.0
	if jolly {
		img = p.approved.pigs[i+5]
	}
	if caught {
		img = p.approved.caught[i]
		w = 151
		_, _, lift := p.plan.ride(t)
		shift = 72 * lift
		if t < liftEnd+900*time.Millisecond {
			x += math.Sin(t.Seconds()*33) * 2
		}
	} else if jolly {
		amp := 8.0
		if i == 4 {
			amp = 21
		}
		dt := (t - grabEnd).Seconds()
		shift = math.Abs(math.Sin(10*dt+float64(i)*.67)) * amp * max(.24, 1-dt*.15)
	} else {
		amp := 1.7
		if t >= hoverEnd {
			amp = 2.4
		}
		x += math.Round(math.Sin(26*t.Seconds()+float64(i*4)) * amp)
	}
	h := w * float64(img.Bounds().Dy()) / float64(img.Bounds().Dx())
	y := 669 - h - 40*(1-progress) - shift
	p.surface.roundedFill(s.box(x-36, 663, 72, 9), s.size(5), 0xff414f8a)
	p.surface.approvedSprite(img, s.box(x-w/2, y, w, h), uint8(round(255*progress)))
}

var crownPixels = [...]string{
	".........xx.........", "xx......xyyx......xx", "xox.....xyyx.....xox", "xyxx...xyyyyx...xxyx",
	".xyoxxxyyyyyyxxxoyx.", ".xyyyyyyoyyoyyyyyx.", "..xyyyyyyyyyyyyyx..", "..xoooooooooooox..", "..xxxxxxxxxxxxxx..",
}

func (p *petWindow) paintRevealCrown(s sceneProjection, t time.Duration) {
	if t < crownAt {
		return
	}
	x := float64(approvedSlots[p.plan.High].x) - 40
	y := 538 + math.Sin(t.Seconds()*6)*2 + 13*(1-easeOut(between(t, crownAt, crownAt+380*time.Millisecond)))
	for j, row := range crownPixels {
		for i, c := range row {
			var ink uint32
			switch c {
			case 'x':
				ink = 0xff23183e
			case 'o':
				ink = 0xfff6ab50
			case 'y':
				ink = 0xffffdc71
			default:
				continue
			}
			p.surface.fill(s.box(x+float64(4*i), y+float64(4*j), 4, 4), ink)
		}
	}
	p.paintRevealSparks(s, t, x+40, y+16, crownAt, 720*time.Millisecond)
}

func (p *petWindow) paintRevealSparks(s sceneProjection, t time.Duration, x, y float64, start, length time.Duration) {
	if t < start || t >= start+length {
		return
	}
	colors := [...]uint32{0xfffff7ba, 0xffffda72, 0xffffab76, 0xffd6fbff}
	u := between(t, start, start+length)
	for i := range 14 {
		a := float64(i) * 2.39996
		r := 12 + float64(20+i%7*14)*easeOut(u)
		n := max(1, float64(3+i%4)*(1-u))
		p.surface.fill(s.box(x+math.Cos(a)*r, y+math.Sin(a)*r*.55+29*u*u, n, n), colors[i%4])
	}
}
