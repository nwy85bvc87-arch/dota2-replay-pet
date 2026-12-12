// Command petsprites packs the approved desktop art into aligned runtime strips.
package main

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
)

const frames, frameHeight = 4, 256

type track struct {
	name                  string
	width, height, ground int
}

var sheets = [...]struct {
	name   string
	tracks [2]track
}{
	{"daily", [2]track{{"idle", 196, 248, 254}, {"dragging", 244, 224, 238}}},
	{"rest", [2]track{{"sleep", 220, 218, 254}, {"wake", 216, 248, 254}}},
	{"terminal", [2]track{{"downloading", 256, 222, 254}, {"watching", 256, 222, 254}}},
	{"review", [2]track{{"searching", 218, 248, 254}, {"scoring", 218, 248, 254}}},
	{"feedback", [2]track{{"cached", 256, 222, 254}, {"error", 240, 222, 254}}},
}

type frame struct {
	area, core image.Rectangle
	anchor     image.Point
}

func main() {
	for _, sheet := range sheets {
		f, err := os.Open(filepath.Join("assets", "pet", "source", sheet.name+".png"))
		if err != nil {
			log.Fatal(err)
		}
		img, err := png.Decode(f)
		f.Close()
		if err != nil {
			log.Fatal(err)
		}
		var rows [2][]frame
		var scales [2]float64
		for y, t := range sheet.tracks {
			rows[y], scales[y], err = spriteRow(img, y, t)
			if err != nil {
				log.Fatal(err)
			}
		}
		if sheet.name == "terminal" {
			// Keep the shared laptop the same physical size during the handoff.
			scale := min(scales[0], scales[1])
			scales = [2]float64{scale, scale}
		}
		for y, t := range sheet.tracks {
			if err := writeTrack(img, t, rows[y], scales[y]); err != nil {
				log.Fatal(err)
			}
		}
	}
	for _, write := range []func() error{writeRestTrack, writeSearchTrack, writeThinkingTrack} {
		if err := write(); err != nil {
			log.Fatal(err)
		}
	}
}

func spriteRow(img image.Image, y int, t track) ([]frame, float64, error) {
	b := img.Bounds()
	row := make([]frame, 0, frames)
	reach, tallest := 0, 0
	for x := 0; x < frames; x++ {
		area := image.Rect(x*b.Dx()/frames, y*b.Dy()/2, (x+1)*b.Dx()/frames, (y+1)*b.Dy()/2).Add(b.Min)
		core := opaqueBounds(img, area)
		if core.Empty() {
			return nil, 0, fmt.Errorf("%s frame %d has no visible pixels", t.name, x+1)
		}
		center := area.Min.X + area.Dx()/2
		reach = max(reach, center-core.Min.X, core.Max.X-center)
		tallest = max(tallest, core.Dy())
		row = append(row, frame{area, core, image.Pt(center, core.Max.Y)})
	}
	return row, min(float64(t.width/2-4)/float64(reach), float64(t.height)/float64(tallest)), nil
}

func opaqueBounds(img image.Image, area image.Rectangle) image.Rectangle {
	lo, hi := area.Max, area.Min
	for y := area.Min.Y; y < area.Max.Y; y++ {
		for x := area.Min.X; x < area.Max.X; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a >= 0xa000 {
				lo = image.Pt(min(lo.X, x), min(lo.Y, y))
				hi = image.Pt(max(hi.X, x+1), max(hi.Y, y+1))
			}
		}
	}
	if lo.X >= hi.X || lo.Y >= hi.Y {
		return image.Rectangle{}
	}
	return image.Rectangle{Min: lo, Max: hi}
}

func writeTrack(img image.Image, t track, row []frame, scale float64) error {
	strip := image.NewNRGBA(image.Rect(0, 0, t.width*frames, frameHeight))
	for index, src := range row {
		clipped := src.core.Inset(-3).Intersect(src.area)
		for y := 0; y < frameHeight; y++ {
			sy := src.anchor.Y + int(math.Floor(float64(y-t.ground)/scale))
			for x := 0; x < t.width; x++ {
				sx := src.anchor.X + int(math.Floor(float64(x-t.width/2)/scale))
				if !image.Pt(sx, sy).In(clipped) {
					continue
				}
				pixel := color.NRGBAModel.Convert(img.At(sx, sy)).(color.NRGBA)
				// Keep anti-aliased edges while clearing nearly invisible matte
				// left by the export, which can intercept desktop clicks.
				if pixel.A > 24 {
					strip.SetNRGBA(index*t.width+x, y, pixel)
				}
			}
		}
	}
	return saveTrack(t.name, strip)
}

func writeSearchTrack() error {
	img, err := loadImage(filepath.Join("assets", "pet", "source", "search-back.png"))
	if err != nil {
		return err
	}
	b := img.Bounds()
	w, h := b.Dx()/2, b.Dy()/2
	var row []frame
	var shared image.Rectangle
	for i := range frames {
		at := b.Min.Add(image.Pt(i%2*w, i/2*h))
		tile := image.Rectangle{Min: at, Max: at.Add(image.Pt(w, h))}
		core := opaqueBounds(img, tile)
		if core.Empty() {
			return fmt.Errorf("search frame %d has no visible pixels", i+1)
		}
		shared = shared.Union(core.Sub(at))
		row = append(row, frame{area: tile, core: core})
	}
	for i := range row {
		// Put the character above the pivot. The chest stays fixed to her left.
		row[i].anchor = row[i].area.Min.Add(image.Pt(328, shared.Max.Y))
	}
	return writeTrack(img, track{"search-back", 256, 238, 254}, row, 238/float64(shared.Dy()))
}

func writeThinkingTrack() error {
	img, err := loadImage(filepath.Join("assets", "pet", "desk-scoring.png"))
	if err != nil {
		return err
	}
	w := img.Bounds().Dx() / frames
	strip := image.NewNRGBA(img.Bounds())
	// Keep the approved chin, hand, clipboard and silhouette. Redraw only
	// the eyelids over the base pose, with a quicker close and a softer open.
	eyes := [][]image.Point{
		{{80, 95}, {87, 92}, {97, 92}, {103, 94}, {104, 103}, {99, 109}, {90, 110}, {84, 106}, {81, 101}},
		{{119, 92}, {126, 88}, {134, 85}, {139, 86}, {142, 92}, {141, 100}, {138, 104}, {130, 105}, {124, 102}},
	}
	lids := [][]image.Point{
		{{83, 102}, {87, 105}, {93, 106}, {99, 104}, {102, 101}},
		{{121, 97}, {125, 100}, {131, 100}, {136, 98}, {140, 94}},
	}
	for i, opening := range []float64{1, .63, 0, .80} {
		at := image.Pt(i*w, 0)
		draw.Draw(strip, image.Rect(0, 0, w, frameHeight).Add(at), img, image.Point{}, draw.Src)
		if opening < 1 {
			for j, eye := range eyes {
				paintEyelid(strip, img, at, eye, opening)
				if opening == 0 {
					paintClosedLash(strip, at, lids[j])
				}
			}
		}
	}
	return saveTrack("thinking", strip)
}

func paintEyelid(dst *image.NRGBA, src image.Image, at image.Point, eye []image.Point, opening float64) {
	for x := 80; x <= 142; x++ {
		top, bottom := 116, 81
		for i, a := range eye {
			b := eye[(i+1)%len(eye)]
			if x < min(a.X, b.X) || x > max(a.X, b.X) || a.X == b.X {
				continue
			}
			y := a.Y + (x-a.X)*(b.Y-a.Y)/(b.X-a.X)
			top, bottom = min(top, y), max(bottom, y)
		}
		if bottom <= top {
			continue
		}
		closedTop := bottom - int(math.Round(float64(bottom-top)*opening))
		for y := top; y <= bottom; y++ {
			var c color.Color = src.At(110, 100+(y-top)/3)
			if opening > 0 && y >= closedTop {
				sy := top + int(math.Round(float64(y-closedTop)/opening))
				c = src.At(x, min(sy, bottom))
			}
			dst.Set(at.X+x, y, c)
		}
	}
}

func paintClosedLash(dst *image.NRGBA, at image.Point, contour []image.Point) {
	ink := color.NRGBA{R: 24, G: 20, B: 48, A: 255}
	for i := 1; i < len(contour); i++ {
		a, b := contour[i-1], contour[i]
		for x := a.X; x <= b.X; x++ {
			y := a.Y + int(math.Round(float64(x-a.X)*float64(b.Y-a.Y)/float64(b.X-a.X)))
			dst.SetNRGBA(at.X+x, y, ink)
			if x > contour[0].X && x < contour[len(contour)-1].X {
				dst.SetNRGBA(at.X+x, y+1, ink)
			}
		}
	}
}

func loadImage(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

func saveTrack(name string, strip image.Image) error {
	path := filepath.Join("assets", "pet", "desk-"+name+".png")
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, strip); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// The seated and standing poses use the same silhouette scale and footing.
// Keep the eyes and head at their drawn size as the body settles or rises.
func writeRestTrack() error {
	const width = 232
	var source [3]image.Image
	for i, name := range []string{"idle", "sleep", "wake"} {
		f, err := os.Open(filepath.Join("assets", "pet", "desk-"+name+".png"))
		if err != nil {
			return err
		}
		source[i], err = png.Decode(f)
		f.Close()
		if err != nil {
			return err
		}
	}
	atlas := image.NewNRGBA(image.Rect(0, 0, 7*width, 3*frameHeight))
	place := func(row, col, from, frame, offsetX, rise int) {
		img := source[from]
		w := img.Bounds().Dx() / frames
		rect := image.Rect(col*width+offsetX, row*frameHeight, col*width+offsetX+w, (row+1)*frameHeight)
		src := image.Pt(w*frame, 0)
		if rise == 0 {
			draw.Draw(atlas, rect, img, src, draw.Src)
			return
		}
		const neck, ground = 156, 254
		for y := 0; y < frameHeight; y++ {
			sy := y - rise
			if y >= neck+rise && y < ground {
				sy = neck + int(math.Round(float64(y-neck-rise)*float64(ground-neck)/float64(ground-neck-rise)))
			}
			if y >= ground {
				sy = y
			}
			if sy >= 0 && sy < frameHeight {
				target := image.Rect(rect.Min.X, rect.Min.Y+y, rect.Max.X, rect.Min.Y+y+1)
				draw.Draw(atlas, target, img, src.Add(image.Pt(0, sy)), draw.Src)
			}
		}
	}
	for i := range frames {
		place(0, i, 0, i, 18, 0)
		place(1, 3+i, 1, i, 9, 0)
	}
	place(1, 0, 0, 2, 18, 0)
	place(1, 1, 2, 0, 11, -9)
	place(1, 2, 2, 0, 11, 0)
	place(2, 0, 1, 0, 9, 0) // Replaced at runtime by the last displayed sleep frame.
	for i, rise := range []int{0, -5, -8, -12} {
		place(2, 1+i, 2, i, 11, rise)
	}
	place(2, 5, 0, 0, 18, 0)
	return saveTrack("rest", atlas)
}
