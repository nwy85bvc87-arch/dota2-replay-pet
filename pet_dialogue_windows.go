//go:build windows

package main

import (
	"image"
	"math"
	"strings"
	unicodeUTF16 "unicode/utf16"
)

type dialogueItem struct {
	text           string
	emoji, x, wide int
}
type dialogueLayout struct {
	rows                 [][]dialogueItem
	widest, size, height int
}

func (p *petWindow) dialogueLayout(text string, width, size int) dialogueLayout {
	out := dialogueLayout{size: size, height: size + max(4, size/3)}
	if text == "" || width <= 0 {
		return out
	}
	dc := p.textDC
	if dc == 0 {
		dc = p.surface.dc
	}
	prev := g32("SelectObject", dc, p.font(size, 600))
	defer g32("SelectObject", dc, prev)
	measure := func(g dialogueGlyph) int {
		if g.emoji >= 0 {
			return size + max(2, size/6)
		}
		var extent point
		if g32("GetTextExtentPoint32W", dc, addr(utf16(g.text)), uintptr(len(unicodeUTF16.Encode([]rune(g.text)))), addr(&extent)) != 0 {
			return int(extent.X)
		}
		return size
	}
	var row []dialogueItem
	x := 0
	finish := func() {
		out.rows = append(out.rows, row)
		out.widest = max(out.widest, x)
		row, x = nil, 0
	}
	glyphs := dialogueGlyphs(text)
	for i, g := range glyphs {
		if g.text == "\n" {
			finish()
			continue
		}
		w := measure(g)
		needed := w
		for _, next := range glyphs[i+1:] {
			if next.text == "" || !strings.Contains("，。、；：？！）》」』】〕…％", next.text) {
				break
			}
			needed += measure(next)
		}
		if x != 0 && x+needed > width {
			finish()
			if strings.TrimSpace(g.text) == "" {
				continue
			}
		}
		if g.emoji < 0 && len(row) > 0 && row[len(row)-1].emoji < 0 {
			row[len(row)-1].text += g.text
			row[len(row)-1].wide += w
		} else {
			row = append(row, dialogueItem{g.text, g.emoji, x, w})
		}
		x += w
	}
	finish()
	return out
}

func (p *petWindow) drawDialogue(r image.Rectangle, text dialogueLayout, ink uint32) {
	if len(text.rows) == 0 || r.Empty() {
		return
	}
	n := min(len(text.rows), max(0, r.Dy()/text.height))
	for i, row := range text.rows[:n] {
		y := r.Min.Y + i*text.height
		limit := r.Max.X
		if i == n-1 && n < len(text.rows) {
			limit -= text.size
			p.pixelText(image.Rect(limit, y, r.Max.X, y+text.height), "…", text.size, ink, 0x24)
		}
		for _, item := range row {
			x := r.Min.X + item.x
			if x >= limit {
				break
			}
			if item.emoji >= 0 && x+item.wide <= limit {
				sprite := p.approved.emoji[item.emoji]
				wide := min(item.wide-1, text.height)
				p.surface.approvedSprite(sprite, image.Rect(x, y+(text.height-wide)/2, x+wide, y+(text.height-wide)/2+wide), 255)
			} else if item.emoji < 0 {
				p.pixelText(image.Rect(x, y, min(limit, x+item.wide+2), y+text.height), item.text, text.size, ink, 0x24)
			}
		}
	}
}

func (p *petWindow) fitDialogue(r image.Rectangle, text string, size, minimum int) dialogueLayout {
	layout := p.dialogueLayout(text, r.Dx(), size)
	for len(layout.rows)*layout.height > r.Dy() && size > minimum {
		size--
		layout = p.dialogueLayout(text, r.Dx(), size)
	}
	return layout
}

func (d *pixelSurface) roundedFill(r image.Rectangle, radius int, color uint32) {
	radius = min(radius, min(r.Dx()/2, r.Dy()/2))
	if radius <= 0 {
		d.fill(r, color)
		return
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		n := min(y-r.Min.Y, r.Max.Y-1-y)
		inset := 0
		if n < radius {
			v := float64(radius-n) - .45
			inset = radius - int(math.Sqrt(float64(radius*radius)-v*v))
		}
		d.fill(image.Rect(r.Min.X+inset, y, r.Max.X-inset, y+1), color)
	}
}

const (
	dialogueEdge  uint32 = 0xff182039
	dialogueInk   uint32 = 0xff141820
	dialoguePaper uint32 = 0xffffffff
)

func (p *petWindow) whiteDialogue(r image.Rectangle, text dialogueLayout, pad, tail int) {
	d := &p.surface
	outline := max(1, p.ui/54)
	d.roundedFill(r, pad+5, dialogueEdge)
	d.roundedFill(r.Inset(outline), pad+4, dialoguePaper)
	x := r.Min.X + r.Dx()/2
	for i := 0; i < tail; i++ {
		wide := tail - i
		y := r.Max.Y - outline + i
		d.fill(image.Rect(x-wide-outline, y, x+wide+outline, y+1), dialogueEdge)
		if i < tail-outline {
			d.fill(image.Rect(x-wide+outline, y, x+wide-outline, y+1), dialoguePaper)
		}
	}
	p.drawDialogue(r.Inset(pad), text, dialogueInk)
}

// Blend already-premultiplied pixels. The cabinet is opaque, so the normal
// settled frame takes the direct-copy branch without alpha calculations.
func (d *pixelSurface) approvedSprite(img *image.RGBA, dest image.Rectangle, opacity uint8) {
	if img == nil || dest.Empty() || opacity == 0 {
		return
	}
	screen := dest.Intersect(image.Rect(0, 0, d.width, d.height))
	if screen.Empty() {
		return
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	for y := screen.Min.Y; y < screen.Max.Y; y++ {
		from := img.PixOffset(img.Rect.Min.X, img.Rect.Min.Y+(y-dest.Min.Y)*h/dest.Dy())
		for x := screen.Min.X; x < screen.Max.X; x++ {
			k := from + 4*((x-dest.Min.X)*w/dest.Dx())
			red, green, blue, alpha := uint32(img.Pix[k]), uint32(img.Pix[k+1]), uint32(img.Pix[k+2]), uint32(img.Pix[k+3])
			if alpha == 0 {
				continue
			}
			i := y*d.width + x
			if opacity != 255 {
				fade := uint32(opacity)
				red, green, blue, alpha = red*fade/255, green*fade/255, blue*fade/255, alpha*fade/255
			}
			if alpha == 255 {
				d.bits[i] = 0xff000000 | red<<16 | green<<8 | blue
				continue
			}
			old, inverse := d.bits[i], 255-alpha
			red += (old >> 16 & 255) * inverse / 255
			green += (old >> 8 & 255) * inverse / 255
			blue += (old & 255) * inverse / 255
			alpha += (old >> 24) * inverse / 255
			d.bits[i] = alpha<<24 | red<<16 | green<<8 | blue
		}
	}
}
