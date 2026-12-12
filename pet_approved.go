package main

import (
	"embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"sync"
)

//go:embed assets/approved/*.png
var approvedFiles embed.FS

const (
	sceneWidth, plateHeight, boardInset = 1080, 1024, 455
	dialogueSeam, dialogueExtra         = 204, 112
	sceneHeight                         = plateHeight + dialogueExtra
)

var reviewPanelColor = color.RGBA{32, 46, 105, 255}

var approvedSlots = [5]struct {
	x, left, right int
	ink            uint32
}{
	{181, 98, 264, 0xff83f4ff},
	{353, 272, 437, 0xffffdc79},
	{521, 443, 613, 0xffff9aca},
	{695, 619, 789, 0xff89efd0},
	{880, 795, 969, 0xffd5a9ff},
}

type approvedVisuals struct {
	plate, button, idle, fog *image.RGBA
	maid                     []*image.RGBA
	pigs                     []*image.RGBA
	caught                   [5]*image.RGBA
	emoji                    []*image.RGBA
	reviewPortraits          []*image.RGBA
}

var loadApprovedVisuals = sync.OnceValues(func() (*approvedVisuals, error) {
	decode := func(name string) (image.Image, error) {
		f, err := approvedFiles.Open("assets/approved/" + name + ".png")
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return png.Decode(f)
	}
	plate, err := decode("plate")
	if err != nil {
		return nil, err
	}
	if plate.Bounds().Size() != image.Pt(1536, 1024) {
		return nil, fmt.Errorf("机台底图尺寸无效")
	}
	out := &approvedVisuals{
		plate:  copySprite(plate, image.Rect(boardInset, 0, boardInset+sceneWidth, plateHeight)),
		button: cutRevealArtwork(copySprite(plate, image.Rect(1300, 938, 1536, 1024)), image.Rect(2, 2, 228, 77)),
		fog:    approvedFog(),
	}
	solid := func(r image.Rectangle, c color.RGBA) {
		draw.Draw(out.plate, r, image.NewUniform(c), image.Point{}, draw.Src)
	}
	mirrorBlankCorner := func(r image.Rectangle) {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				out.plate.SetRGBA(x, y, out.plate.RGBAAt(sceneWidth-1-x, y))
			}
		}
	}
	// These fields contain placeholder names, portraits, and numbers in the
	// approved still. Prepare a clean plate before the entrance fade.
	solid(image.Rect(285, 86, 1038, dialogueSeam), reviewPanelColor)
	// The former speaker was baked into the still. The cleared side of the
	// bubble and the blank header supply its mirrored outline and backdrop.
	mirrorBlankCorner(image.Rect(0, 0, 278, dialogueSeam))
	for _, s := range approvedSlots {
		solid(image.Rect(s.left+5, 700, s.right-5, 872), color.RGBA{31, 45, 105, 255})
	}
	// The reference sheet's pale paper and border sit outside these cutouts.
	// Remove the connected paper from the cleaned plate before extending the bubble.
	out.plate = extendReviewPlate(cutRevealArtwork(out.plate, image.Rect(14, 6, 1066, 938)))
	idle, err := decode("idle")
	if err != nil {
		return nil, err
	}
	out.idle = trimSprite(idle, idle.Bounds())
	if out.idle == nil {
		return nil, fmt.Errorf("待机素材缺失")
	}
	for _, sheet := range []struct {
		name   string
		x, y   int
		target *[]*image.RGBA
	}{
		{"whale", 4, 1, &out.maid},
		{"pigs", 5, 2, &out.pigs},
		{"emoji", 4, 3, &out.emoji},
		{"review-portraits", 4, 2, &out.reviewPortraits},
	} {
		img, err := decode(sheet.name)
		if err != nil {
			return nil, err
		}
		*sheet.target, err = splitApprovedSheet(img, sheet.x, sheet.y)
		if err != nil {
			return nil, fmt.Errorf("%s 图集：%w", sheet.name, err)
		}
	}
	for i, s := range approvedSlots {
		if i == 2 {
			out.caught[i] = out.pigs[7]
		} else {
			out.caught[i] = recolorPigTag(out.pigs[7], false, s.ink)
		}
	}
	// The central sprite of the approved second row is the captured reaction.
	// Reuse another approved smile at that position whenever it remains on the floor.
	out.pigs[7] = recolorPigTag(out.pigs[5], true, approvedSlots[2].ink)
	return out, nil
})

func cutRevealArtwork(src *image.RGBA, artwork image.Rectangle) *image.RGBA {
	out := image.NewRGBA(src.Bounds())
	draw.Draw(out, artwork, src, artwork.Min, draw.Src)
	var paper []image.Point
	visit := func(p image.Point) {
		if !p.In(artwork) {
			return
		}
		c := out.RGBAAt(p.X, p.Y)
		if c.A == 0 || c.R < 150 || c.G < 166 || c.B < 200 || int(c.G)-int(c.R) > 38 {
			return
		}
		out.SetRGBA(p.X, p.Y, color.RGBA{})
		paper = append(paper, p)
	}
	for x := artwork.Min.X; x < artwork.Max.X; x++ {
		visit(image.Pt(x, artwork.Min.Y))
		visit(image.Pt(x, artwork.Max.Y-1))
	}
	for y := artwork.Min.Y; y < artwork.Max.Y; y++ {
		visit(image.Pt(artwork.Min.X, y))
		visit(image.Pt(artwork.Max.X-1, y))
	}
	// Only remove paper connected to the exterior. The rim, glass, and pale
	// highlights enclosed by the machine and speech bubble stay intact.
	for i := 0; i < len(paper); i++ {
		p := paper[i]
		visit(p.Add(image.Pt(-1, 0)))
		visit(p.Add(image.Pt(1, 0)))
		visit(p.Add(image.Pt(0, -1)))
		visit(p.Add(image.Pt(0, 1)))
	}
	removeRevealSpecks(out, artwork)
	return out
}

func removeRevealSpecks(img *image.RGBA, artwork image.Rectangle) {
	// The reference paper was antialiased against the outside of the strokes.
	// Keep diagonal connections in the pixel art, and clear detached flecks.
	seen := image.NewAlpha(artwork)
	var pixels []image.Point
	visit := func(p image.Point) {
		if p.In(artwork) && seen.AlphaAt(p.X, p.Y).A == 0 && img.RGBAAt(p.X, p.Y).A != 0 {
			seen.SetAlpha(p.X, p.Y, color.Alpha{A: 255})
			pixels = append(pixels, p)
		}
	}
	for y := artwork.Min.Y; y < artwork.Max.Y; y++ {
		for x := artwork.Min.X; x < artwork.Max.X; x++ {
			pixels = pixels[:0]
			visit(image.Pt(x, y))
			for i := 0; i < len(pixels); i++ {
				p := pixels[i]
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						visit(p.Add(image.Pt(dx, dy)))
					}
				}
			}
			if len(pixels) < 40 {
				for _, p := range pixels {
					img.SetRGBA(p.X, p.Y, color.RGBA{})
				}
			}
		}
	}
}

func extendReviewPlate(src *image.RGBA) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, sceneWidth, sceneHeight))
	bandEnd := dialogueSeam + dialogueExtra
	draw.Draw(out, image.Rect(0, 0, sceneWidth, dialogueSeam), src, image.Point{}, draw.Src)
	draw.Draw(out, image.Rect(0, bandEnd, sceneWidth, sceneHeight), src, image.Pt(0, dialogueSeam), draw.Src)
	draw.Draw(out, image.Rect(47, dialogueSeam, 1038, bandEnd), image.NewUniform(reviewPanelColor), image.Point{}, draw.Src)
	// Extend the straight sides separately so the existing bottom corners
	// stay rounded without stretching the mascot above the left side.
	const sideSeam = 158
	sides := [][2]int{{0, 47}, {1038, sceneWidth}}
	for _, side := range sides {
		left, right := side[0], side[1]
		from := image.Pt(left, sideSeam)
		for y := sideSeam; y < sideSeam+dialogueExtra; y++ {
			draw.Draw(out, image.Rect(left, y, right, y+1), src, from, draw.Src)
		}
		draw.Draw(out, image.Rect(left, sideSeam+dialogueExtra, right, bandEnd), src, from, draw.Src)
	}
	return out
}

func splitApprovedSheet(img image.Image, cols, rows int) ([]*image.RGBA, error) {
	b := img.Bounds()
	frames := make([]*image.RGBA, 0, cols*rows)
	for y := range rows {
		for x := range cols {
			r := image.Rect(x*b.Dx()/cols, y*b.Dy()/rows, (x+1)*b.Dx()/cols, (y+1)*b.Dy()/rows).Add(b.Min)
			frame := trimSprite(img, r)
			if frame == nil {
				return nil, fmt.Errorf("第 %d 格缺失", len(frames)+1)
			}
			frames = append(frames, frame)
		}
	}
	return frames, nil
}

func copySprite(img image.Image, r image.Rectangle) *image.RGBA {
	out := image.NewRGBA(image.Rectangle{Max: r.Size()})
	draw.Draw(out, out.Bounds(), img, r.Min, draw.Src)
	return out
}

func trimSprite(img image.Image, bounds image.Rectangle) *image.RGBA {
	minimum, maximum := bounds.Max, bounds.Min
	found := false
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			_, _, _, alpha := img.At(x, y).RGBA()
			if alpha < 37000 {
				continue
			}
			minimum = image.Pt(min(minimum.X, x), min(minimum.Y, y))
			maximum = image.Pt(max(maximum.X, x+1), max(maximum.Y, y+1))
			found = true
		}
	}
	if !found {
		return nil
	}
	return copySprite(img, (image.Rectangle{Min: minimum, Max: maximum}).Inset(-3).Intersect(bounds))
}

func recolorPigTag(src *image.RGBA, fromCyan bool, rgb uint32) *image.RGBA {
	out := copySprite(src, src.Bounds())
	w, h := out.Bounds().Dx(), out.Bounds().Dy()
	for y := h / 7; y < h*46/100; y++ {
		for x := w / 2; x < w*86/100; x++ {
			index := out.PixOffset(x, y)
			p := out.Pix[index : index+4]
			if p[3] < 230 {
				continue
			}
			r, g, b := int(p[0]), int(p[1]), int(p[2])
			cyan := b > 135 && g > 125 && b-r > 32
			coral := r > 145 && r-g > 44 && r-b > 27 && g > 60
			if fromCyan && !cyan || !fromCyan && !coral {
				continue
			}
			ref := max(r, g, b)
			for c, shift := range []uint{16, 8, 0} {
				v := int(rgb >> shift & 255)
				p[c] = uint8(min(int(p[3]), v*ref/255))
			}
		}
	}
	return out
}

func approvedFog() *image.RGBA {
	const size = 192
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			d := math.Hypot(float64(x)/96-1, float64(y)/96-1)
			a := max(0, min(1, (1-d)/.30))
			fade := a * a * (3 - 2*a)
			alpha := uint8(255 * fade)
			base := uint8(247 * fade)
			out.SetRGBA(x, y, color.RGBA{base, uint8(252 * fade), alpha, alpha})
		}
	}
	return out
}
