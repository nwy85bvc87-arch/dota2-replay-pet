//go:build windows

package main

import (
	"image"
	"strings"
)

const (
	settingsFrame  uint32 = 0xff111a36
	settingsBody   uint32 = 0xff182548
	settingsHeader uint32 = 0xff25366c
	settingsWell   uint32 = 0xff111d3c
	settingsEdge   uint32 = 0xff4d669e
	settingsIce    uint32 = 0xff95daff
	settingsBright uint32 = 0xffc2e9ff
	settingsRose   uint32 = 0xffffbeb6
	inputHintInk   uint32 = 0xffaebfde
)

type settingsInputFrame struct {
	hwnd, hint uintptr
	area       image.Rectangle
}

func (q *petPanel) themedInputs() bool {
	return q.settingsPage() || q.page == "quick" || q.page == "recent" || strings.HasPrefix(q.page, "intro-")
}

func (q *petPanel) syncInputHints() {
	focus := w32("GetFocus")
	for _, input := range q.inputFrames {
		if input.hint == 0 {
			continue
		}
		show := uintptr(0)
		if focus != input.hwnd && w32("GetWindowTextLengthW", input.hwnd) == 0 {
			show = 4
		}
		w32("ShowWindow", input.hint, show)
	}
}

func (q *petPanel) settingsPage() bool {
	switch q.page {
	case "user", "ai", "pet", "replay", "storage", "about":
		return true
	}
	return false
}

func (q *petPanel) pixelRect(x, y, w, h int) image.Rectangle {
	return image.Rect(q.px(x), q.px(y), q.px(x+w), q.px(y+h))
}

func (p *petWindow) paintInputPanel(hwnd, dc uintptr) {
	q := &p.panel
	var size rect
	if w32("GetClientRect", hwnd, addr(&size)) == 0 || !q.backdrop.size(int(size.R), int(size.B)) {
		return
	}
	d := &q.backdrop
	r := image.Rect(0, 0, d.width, d.height)
	w, h := q.width, q.height
	unit := max(1, q.px(1))
	d.fill(r, settingsFrame)
	focus := w32("GetFocus")
	if q.page == "quick" {
		outline := unit
		if focus == q.fields[fieldMatch] || focus == q.fields[btnSubmit] {
			outline = max(outline, q.px(2))
		}
		d.fill(r, dialogueEdge)
		d.roundedFill(r.Inset(outline), q.px(quickPanelCorner)-outline, dialoguePaper)
		g32("BitBlt", dc, 0, 0, uintptr(r.Dx()), uintptr(r.Dy()), d.dc, 0, 0, 0x00cc0020)
		return
	}
	d.pixelBox(r.Inset(unit), settingsEdge, settingsFrame, unit)
	d.pixelBox(q.pixelRect(11, 10, w-22, 45), 0xff5675bc, settingsHeader, unit)
	d.fill(q.pixelRect(15, 11, w-30, 1), settingsBright)
	d.fill(q.pixelRect(60, 49, w-138, 1), 0xff6887bd)
	d.approvedSprite(p.approved.emoji[emojiSmile], q.pixelRect(23, 16, 32, 32), 255)
	if q.settingsPage() {
		d.pixelBox(q.pixelRect(16, 108, w-32, h-150), 0xff355282, settingsBody, unit)
		d.fill(q.pixelRect(25, h-42, w-50, 1), 0xff3c5789)
	} else if q.page == "recent" {
		d.pixelBox(q.pixelRect(16, 60, w-32, h-89), 0xff355282, settingsBody, unit)
	} else {
		d.pixelBox(q.pixelRect(16, 60, w-32, 46), 0xff355282, settingsBody, unit)
	}
	for _, input := range q.inputFrames {
		edge := settingsEdge
		if input.hwnd == focus {
			edge = settingsIce
		}
		d.pixelBox(input.area, edge, settingsWell, unit)
	}
	g32("BitBlt", dc, 0, 0, uintptr(r.Dx()), uintptr(r.Dy()), d.dc, 0, 0, 0x00cc0020)
}

func panelFill(dc uintptr, r image.Rectangle, ink uint32) {
	if r.Empty() {
		return
	}
	area := rect{int32(r.Min.X), int32(r.Min.Y), int32(r.Max.X), int32(r.Max.Y)}
	brush := g32("CreateSolidBrush", rgbref(ink))
	w32("FillRect", dc, addr(&area), brush)
	g32("DeleteObject", brush)
}

func (p *petWindow) drawSettingsButton(d drawItem) {
	q := &p.panel
	r := image.Rect(int(d.Area.L), int(d.Area.T), int(d.Area.R), int(d.Area.B))
	unit := max(1, q.px(1))
	id := int(d.ID)
	if q.page == "quick" && id == btnSubmit {
		p.drawQuickEnter(d, r)
		return
	}
	fill, edge, ink := uint32(0xff233867), settingsEdge, uiText
	background := uint32(settingsBody)
	if id == btnClose {
		background = settingsHeader
	}
	if strings.HasPrefix(q.page, "intro-") && id == btnSubmit {
		background = settingsFrame
	}
	var tabPage string
	if id >= btnTabUser && id <= btnTabAbout {
		tabPage = settingsTabs[id-btnTabUser].page
		fill, edge, ink = 0xff1b294b, 0xff354d80, 0xffc0d6f3
		background = settingsFrame
	}
	if tabPage != "" && tabPage == q.page {
		fill, edge, ink = 0xff304c83, settingsIce, 0xffeef8ff
	}
	if id == btnSubmit {
		fill, edge, ink = 0xff98e7ff, 0xffd2f5ff, 0xff142449
	}
	if id == btnClearCache {
		fill, edge, ink = 0xff3f2a45, 0xff89627b, settingsRose
	}
	if d.State&0x41 != 0 { // pressed or highlighted
		if id == btnSubmit {
			fill = 0xff67c7f2
		} else {
			fill, edge = 0xff37538b, settingsIce
		}
	}
	if q.page == "recent" && d.State&0x4 != 0 { // disabled during a query or at a page boundary
		fill, edge, ink = settingsBody, 0xff3a4d75, 0xff8a9dc3
	}
	panelFill(d.DC, r, background)
	panelFill(d.DC, image.Rect(r.Min.X+unit, r.Min.Y, r.Max.X-unit, r.Max.Y), edge)
	panelFill(d.DC, image.Rect(r.Min.X, r.Min.Y+unit, r.Max.X, r.Max.Y-unit), edge)
	inside := r.Inset(unit)
	panelFill(d.DC, inside, fill)
	if tabPage != "" && tabPage == q.page {
		panelFill(d.DC, image.Rect(inside.Min.X+q.px(7), inside.Max.Y-unit, inside.Max.X-q.px(7), inside.Max.Y), settingsIce)
	}
	if id == fieldTop || id == fieldSound {
		bar := image.Rect(inside.Min.X+q.px(9), inside.Min.Y+q.px(7), inside.Min.X+q.px(39), inside.Max.Y-q.px(7))
		on, _ := boolSetting(q.text(id))
		if on {
			panelFill(d.DC, bar, 0xff427fa3)
			panelFill(d.DC, image.Rect(bar.Max.X-q.px(13), bar.Min.Y+unit, bar.Max.X-unit, bar.Max.Y-unit), settingsBright)
		} else {
			panelFill(d.DC, bar, 0xff172444)
			panelFill(d.DC, image.Rect(bar.Min.X+unit, bar.Min.Y+unit, bar.Min.X+q.px(13), bar.Max.Y-unit), 0xff7a93bd)
		}
		inside.Min.X += q.px(35)
	}
	g32("SetTextColor", d.DC, rgbref(ink))
	g32("SetBkMode", d.DC, 1)
	old := g32("SelectObject", d.DC, p.font(q.px(14), 600))
	area := rect{int32(inside.Min.X), int32(inside.Min.Y), int32(inside.Max.X), int32(inside.Max.Y)}
	w32("DrawTextW", d.DC, addr(utf16(q.text(id))), ^uintptr(0), addr(&area), 0x825)
	g32("SelectObject", d.DC, old)
	if d.State&0x10 != 0 {
		focus := r.Inset(unit * 3)
		panelFill(d.DC, image.Rect(focus.Min.X, focus.Max.Y-unit, focus.Max.X, focus.Max.Y), settingsBright)
	}
}

func (p *petWindow) drawQuickEnter(d drawItem, r image.Rectangle) {
	q := &p.panel
	panelFill(d.DC, r, dialoguePaper)
	if d.State&0x51 != 0 {
		panelFill(d.DC, r.Inset(max(1, q.px(2))), 0xffedf1f7)
	}
	u := max(1, q.px(1))
	x := r.Min.X + (r.Dx()-10*u)/2
	y := r.Min.Y + (r.Dy()-8*u)/2
	for i, line := range [...]string{
		".........#", ".........#", ".........#", "..#......#",
		".#.......#", "##########", ".#........", "..#.......",
	} {
		for j, pixel := range line {
			if pixel == '#' {
				panelFill(d.DC, image.Rect(x+j*u, y+i*u, x+(j+1)*u, y+(i+1)*u), dialogueInk)
			}
		}
	}
}

func (p *petWindow) desktopMenuRect(work, actor image.Rectangle) image.Rectangle {
	width, height := min(176*p.ui/96, work.Dx()), min((16+35*len(menuCommands)+5*(len(menuCommands)-1))*p.ui/96, work.Dy())
	gap := 10 * p.ui / 96
	x := actor.Max.X + gap
	if x+width > work.Max.X {
		x = actor.Min.X - gap - width
	}
	y := actor.Min.Y + actor.Dy()*2/5
	if x < work.Min.X {
		x = actor.Min.X + (actor.Dx()-width)/2
		y = actor.Min.Y - height - gap
		if y < work.Min.Y && actor.Max.Y+gap+height <= work.Max.Y {
			y = actor.Max.Y + gap
		}
	}
	size := image.Pt(width, height)
	at := clampPoint(image.Pt(x, y), size, work)
	return image.Rectangle{Min: at, Max: at.Add(size)}
}

func (p *petWindow) desktopMenuRows(box image.Rectangle) [len(menuCommands)]image.Rectangle {
	pad, gap := 8*p.ui/96, 5*p.ui/96
	inside := box.Inset(pad)
	var rows [len(menuCommands)]image.Rectangle
	height := max(1, (inside.Dy()-gap*(len(rows)-1))/len(rows))
	for i := range rows {
		y := inside.Min.Y + i*(height+gap)
		rows[i] = image.Rect(inside.Min.X, y, inside.Max.X, y+height).Intersect(inside)
	}
	return rows
}

func (p *petWindow) paintDesktopMenu(box image.Rectangle, hover int) {
	d := &p.surface
	s := func(v int) int { return max(1, v*p.ui/96) }
	d.pixelBox(box, settingsIce, settingsFrame, s(2))
	d.pixelBox(box.Inset(s(3)), 0xff335481, 0xff192747, s(1))
	for i, r := range p.desktopMenuRows(box) {
		fill, edge, ink := uint32(0xff23365f), uint32(0xff365486), uint32(0xffdceaff)
		if hover == i+1 {
			fill, edge, ink = 0xff304f80, settingsIce, 0xfff3fbff
		}
		if menuCommands[i].action == "quit" {
			ink = settingsRose
		}
		d.pixelBox(r, edge, fill, s(1))
		iconAt := image.Pt(r.Min.X+s(12), r.Min.Y+(r.Dy()-9*s(2))/2)
		paintMenuGlyph(d, iconAt, s(2), menuIcons[i], ink)
		p.pixelText(image.Rect(r.Min.X+s(43), r.Min.Y+s(2), r.Max.X-s(6), r.Max.Y-s(2)), menuCommands[i].label, s(15), ink, 0x24)
		p.hits = append(p.hits, hitButton{r, menuCommands[i].action, 0})
	}
}

var menuCommands = [...]struct{ label, action string }{
	{"最近比赛", "recent"}, {"上次结果", "last-result"}, {"设置", "settings"}, {"收起到任务栏", "minimize"}, {"退出", "quit"},
}

var menuIcons = [len(menuCommands)][9]string{
	{".#######.", ".#.....#.", ".#.###.#.", ".#.....#.", ".#.###.#.", ".#.....#.", ".#.###.#.", ".#.....#.", ".#######."},
	{"...###...", ".##...##.", "#.......#", "##..#...#", "#...###.#", "#.......#", "#.......#", ".##...##.", "...###..."},
	{"...###...", ".#.###.#.", ".#######.", "###...###", "###...###", "###...###", ".#######.", ".#.###.#.", "...###..."},
	{"....#....", "....#....", "....#....", "..#.#.#..", "...###...", "....#....", ".........", ".#######.", "........."},
	{"#####....", "#...#....", "#...#.#..", "#...#..#.", "#..######", "#...#..#.", "#...#.#..", "#...#....", "#####...."},
}

func paintMenuGlyph(d *pixelSurface, at image.Point, pixel int, shape [9]string, ink uint32) {
	for y, row := range shape {
		for x, bit := range row {
			if bit == '#' {
				r := image.Rect(x*pixel, y*pixel, (x+1)*pixel, (y+1)*pixel)
				d.fill(r.Add(at), ink)
			}
		}
	}
}
