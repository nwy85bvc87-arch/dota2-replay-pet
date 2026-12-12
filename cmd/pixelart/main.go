// Command pixelart builds the original, indexed-color animation sheets and sound cues.
package main

import (
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

var palette = []color.Color{
	color.RGBA{}, rgb(0x132344), rgb(0x24406c), rgb(0x4164a5), rgb(0x5795d1),
	rgb(0x78c3f1), rgb(0xb0eaf4), rgb(0xffe2c8), rgb(0xebae9f), rgb(0xfa9fad),
	rgb(0xf5f6ef), rgb(0x558f9a), rgb(0xf5bf64), rgb(0xffe69b), rgb(0x9b5c73),
	rgb(0xd6849e), rgb(0xf5b1bc), rgb(0xffd3d0), rgb(0xe77780), rgb(0x984760),
	rgb(0x35b8b3), rgb(0x65e5cf), rgb(0xc4cdec), rgb(0x857bb1), rgb(0x505883),
}

func rgb(n uint32) color.RGBA { return color.RGBA{uint8(n >> 16), uint8(n >> 8), uint8(n), 255} }

type canvas struct {
	img          *image.Paletted
	ox, oy, w, h int
}

func (b canvas) px(x, y, k int) {
	if x >= 0 && x < b.w && y >= 0 && y < b.h {
		b.img.SetColorIndex(b.ox+x, b.oy+y, uint8(k))
	}
}
func (b canvas) box(x, y, w, h, k int) {
	for j := y; j < y+h; j++ {
		for i := x; i < x+w; i++ {
			b.px(i, j, k)
		}
	}
}
func (b canvas) poly(k int, xy ...int) {
	for y := 0; y < b.h; y++ {
		for x := 0; x < b.w; x++ {
			in := false
			j := len(xy) - 2
			for i := 0; i < len(xy); i += 2 {
				xi, yi, xj, yj := xy[i], xy[i+1], xy[j], xy[j+1]
				if (yi > y) != (yj > y) && float64(x) < float64(xj-xi)*float64(y-yi)/float64(yj-yi)+float64(xi) {
					in = !in
				}
				j = i
			}
			if in {
				b.px(x, y, k)
			}
		}
	}
}
func (b canvas) oval(x, y, rx, ry, k int) {
	for j := -ry; j <= ry; j++ {
		for i := -rx; i <= rx; i++ {
			if i*i*ry*ry+j*j*rx*rx <= rx*rx*ry*ry {
				b.px(x+i, y+j, k)
			}
		}
	}
}
func (b canvas) outlined(x, y, rx, ry, k int) { b.oval(x, y, rx, ry, 1); b.oval(x, y, rx-1, ry-1, k) }
func (b canvas) spark(x, y, k int)            { b.box(x-1, y, 3, 1, k); b.box(x, y-1, 1, 3, k) }

func whale(b canvas, mode, f int) {
	crouch := mode == 5 || mode == 6 || mode == 2
	y := 0
	if crouch {
		y = 4
	}
	if mode == 1 {
		y = -4
	}
	if mode == 2 && f >= 3 {
		y++
	}
	if mode == 3 {
		y = 3 - max(0, f-1)
	}
	if mode == 7 && f >= 5 {
		y = -1
	}
	blink := mode == 2 || mode == 0 && f == 5 || mode == 4 && f == 5 || mode == 9 && f == 2
	// Braided ponytail and whale-shaped split tip.
	b.poly(1, 18, 24+y, 13, 28+y, 9, 36+y, 9, 42+y, 4, 48+y, 1, 47+y, 3, 55+y, 11, 59+y, 20, 55+y, 24, 46+y, 29, 32+y)
	b.poly(3, 18, 27+y, 15, 31+y, 11, 38+y, 11, 43+y, 5, 51+y, 9, 54+y, 16, 52+y, 18, 48+y, 23, 45+y, 27, 32+y)
	b.poly(5, 19, 31+y, 15, 36+y, 16, 42+y, 10, 51+y, 13, 51+y, 19, 45+y, 22, 37+y, 24, 31+y)
	b.box(11, 42+y, 7, 2, 12)
	b.poly(1, 6, 51+y, 1, 50+y, 2, 55+y, 5, 58+y, 11, 59+y, 16, 56+y, 17, 52+y, 12, 53+y, 9, 55+y)
	b.poly(4, 6, 53+y, 3, 52+y, 4, 55+y, 8, 57+y, 12, 57+y, 15, 54+y, 10, 55+y)
	// Boots, coat and gold piping.
	step := 0
	if mode == 1 || mode == 10 {
		step = f%3 - 1
	}
	b.poly(1, 24, 49+y, 41, 49+y, 45, 55+y, 45, 59+y+step, 40, 62+y+step, 33, 60+y, 27, 62+y-step, 21, 59+y-step, 22, 54+y)
	b.box(23, 55+y-step, 8, 4, 2)
	b.box(36, 56+y+step, 8, 3, 2)
	b.box(24, 56+y-step, 4, 1, 4)
	b.box(39, 57+y+step, 3, 1, 4)
	b.poly(1, 25, 36+y, 41, 36+y, 47, 44+y, 45, 50+y, 47, 55+y, 21, 55+y, 22, 49+y, 19, 46+y)
	b.poly(2, 26, 38+y, 40, 38+y, 44, 44+y, 42, 49+y, 44, 54+y, 23, 54+y, 25, 48+y, 21, 46+y)
	b.poly(3, 25, 39+y, 29, 39+y, 31, 45+y, 26, 52+y, 24, 51+y, 26, 47+y, 22, 45+y)
	b.poly(6, 28, 37+y, 37, 37+y, 34, 45+y, 30, 43+y)
	b.box(33, 45+y, 1, 8, 12)
	b.box(30, 49+y, 1, 1, 13)
	b.box(37, 49+y, 3, 1, 4)
	// Arms use different silhouettes on the drag, claw and item-holding frames.
	switch mode {
	case 1, 10:
		arm := f%3 - 1
		b.poly(1, 25, 40+y, 20, 41+y, 14, 34+y+arm, 10, 36+y+arm, 11, 41+y+arm, 20, 48+y, 25, 47+y)
		b.poly(4, 23, 42+y, 20, 43+y, 15, 37+y+arm, 12, 39+y+arm, 20, 46+y, 24, 45+y)
		b.box(11, 35+y+arm, 4, 3, 7)
		b.poly(1, 41, 40+y, 46, 40+y, 51, 33+y-arm, 55, 34+y-arm, 55, 39+y-arm, 48, 47+y, 42, 47+y)
		b.poly(4, 43, 42+y, 46, 42+y, 52, 36+y-arm, 54, 37+y-arm, 47, 45+y, 43, 45+y)
		b.box(52, 34+y-arm, 3, 3, 7)
	case 4, 7, 8, 9:
		b.poly(1, 41, 39+y, 46, 40+y, 50, 36+y, 52, 36+y, 54, 40+y, 47, 49+y, 42, 48+y)
		b.poly(4, 43, 41+y, 46, 42+y, 50, 38+y, 52, 40+y, 47, 46+y, 43, 46+y)
		b.box(49, 36+y, 4, 3, 7)
	default:
		b.box(21, 43+y, 4, 4, 3)
		b.box(43, 43+y, 3, 4, 3)
		b.box(25, 46+y, 4, 3, 7)
		b.box(39, 46+y, 4, 3, 7)
	}
	// Face, side locks and eye animation.
	b.poly(1, 19, 16+y, 25, 10+y, 42, 10+y, 50, 17+y, 50, 31+y, 45, 39+y, 37, 42+y, 27, 40+y, 20, 34+y)
	b.poly(4, 20, 16+y, 27, 12+y, 41, 12+y, 48, 18+y, 48, 33+y, 44, 36+y, 39, 36+y, 25, 38+y, 21, 33+y)
	b.poly(7, 25, 22+y, 31, 18+y, 42, 19+y, 47, 24+y, 47, 32+y, 43, 37+y, 36, 40+y, 30, 38+y, 26, 34+y)
	b.poly(8, 26, 30+y, 29, 32+y, 30, 35+y, 36, 38+y, 43, 36+y, 45, 33+y, 45, 36+y, 39, 39+y, 33, 39+y, 27, 35+y)
	b.poly(3, 20, 16+y, 26, 12+y, 44, 15+y, 49, 19+y, 49, 25+y, 44, 22+y, 44, 27+y, 38, 23+y, 36, 18+y, 34, 26+y, 30, 24+y, 28, 31+y, 25, 29+y, 25, 35+y, 21, 32+y)
	b.poly(5, 22, 17+y, 31, 14+y, 39, 17+y, 32, 20+y, 30, 23+y, 28, 23+y, 25, 28+y, 23, 30+y)
	b.poly(6, 22, 21+y, 27, 19+y, 25, 24+y, 22, 26+y)
	b.box(22, 30+y, 3, 2, 12)
	if blink {
		b.box(30, 29+y, 5, 1, 1)
		b.box(41, 28+y, 4, 1, 1)
		b.box(30, 28+y, 1, 1, 1)
		b.box(44, 27+y, 1, 1, 1)
	} else {
		b.box(30, 27+y, 5, 5, 1)
		b.box(41, 26+y, 4, 5, 1)
		b.box(31, 29+y, 3, 2, 4)
		b.box(42, 28+y, 2, 2, 4)
		b.px(31, 27+y, 10)
		b.px(42, 26+y, 10)
	}
	b.box(29, 33+y, 3, 1, 9)
	b.box(43, 32+y, 3, 1, 9)
	if mode == 1 || mode == 3 && f < 3 || mode == 6 && f >= 5 {
		b.box(36, 33+y, 4, 3, 14)
		b.box(37, 34+y, 2, 1, 17)
	} else if mode == 9 {
		b.box(36, 35+y, 3, 1, 14)
		b.px(39, 36+y, 14)
	} else {
		b.box(36, 34+y, 4, 1, 14)
		b.box(37, 35+y, 2, 1, 9)
		b.px(40, 33+y, 14)
	}
	// Officer cap and whale badge.
	b.poly(1, 17, 18+y, 18, 12+y, 24, 6+y, 39, 3+y, 50, 5+y, 54, 9+y, 53, 15+y, 47, 19+y, 38, 19+y, 30, 21+y, 22, 21+y)
	b.poly(2, 19, 17+y, 22, 11+y, 28, 8+y, 40, 5+y, 49, 7+y, 52, 10+y, 51, 14+y, 45, 17+y, 36, 18+y, 30, 19+y, 23, 19+y)
	b.poly(3, 21, 15+y, 27, 10+y, 41, 7+y, 50, 9+y, 48, 12+y, 36, 12+y, 29, 16+y)
	b.box(24, 16+y, 11, 1, 12)
	b.box(20, 17+y, 8, 1, 13)
	b.box(39, 15+y, 9, 1, 12)
	b.poly(6, 40, 8+y, 44, 8+y, 46, 10+y, 48, 8+y, 50, 9+y, 47, 12+y, 43, 13+y, 39, 12+y, 38, 10+y)
	b.px(41, 10+y, 1)
	b.px(44, 7+y, 10)
	switch mode {
	case 2:
		for i := 0; i < 2; i++ {
			x, z := 49+i*6, 25-i*6-(f%3)
			b.box(x, z, 4, 1, 5)
			b.px(x+2, z+1, 5)
			b.px(x+1, z+2, 5)
			b.box(x, z+3, 4, 1, 5)
		}
	case 3:
		if f < 4 {
			b.spark(55, 20-f, 13)
			b.spark(15, 21+f, 6)
		}
	case 4:
		x := 52 + []int{0, 1, 2, 2, 0, -2, -2, -1}[f]
		b.box(x-3, 34+y, 3, 9, 1)
		b.box(x-2, 35+y, 1, 6, 12)
		b.outlined(x, 31+y, 7, 7, 3)
		b.outlined(x, 31+y, 5, 5, 6)
		b.box(x-3, 28+y, 3, 1, 10)
		b.px(x-3, 29+y, 10)
	case 5, 6:
		b.poly(1, 34, 45, 58, 45, 61, 60, 26, 60, 27, 57, 32, 57)
		b.poly(2, 35, 46, 57, 46, 59, 57, 33, 57)
		b.poly(3, 36, 47, 56, 47, 58, 56, 34, 56)
		b.box(28, 58, 31, 1, 4)
		b.box(44, 50, 6, 3, 5)
		b.box(45, 51, 4, 1, 6)
		for i := 0; i < 3; i++ {
			b.px(46+i*3, 43-(f+i*2)%6, 5+i%2)
		}
		if mode == 6 && f >= 5 {
			b.spark(55, 30, 13)
		}
	case 7:
		for i := 0; i < 3; i++ {
			if i <= f/2 {
				b.oval(54+i*3, 27-i, 1+i/2, 1+i/2, 6)
			}
		}
	case 8:
		b.spark(54, 33-f%3, 12)
		b.spark(59, 21+f%2, 6)
		b.spark(12, 20, 13)
	case 9:
		b.poly(5, 54, 22+f%2, 56, 26+f%2, 55, 29+f%2, 52, 28+f%2, 52, 26+f%2)
	}
}

func pig(b canvas, mode, f int) {
	x, y := 18, 19
	if mode == 0 {
		x += []int{0, 0, -1, 0, 1, 0, 0, 1}[f]
	}
	if mode == 1 {
		x += f%3 - 1
		y -= f % 2
	}
	if mode == 2 {
		y -= []int{0, 0, 1, 3, 4, 3, 1, 0}[f]
	}
	b.oval(18, 29, 13, 2, 24)
	b.poly(1, x-12, y-5, x-13, y-14, x-7, y-16, x-3, y-12, x+5, y-12, x+9, y-16, x+14, y-13, x+13, y-6)
	b.poly(16, x-11, y-7, x-11, y-13, x-7, y-14, x-4, y-10, x+5, y-10, x+9, y-14, x+12, y-12, x+11, y-6)
	b.poly(19, x-10, y-9, x-10, y-12, x-7, y-12, x-6, y-9, x+7, y-9, x+9, y-12, x+11, y-11, x+10, y-8)
	b.outlined(x, y, 14, 11, 16)
	b.oval(x, y-2, 11, 8, 17)
	b.box(x-7, y+7, 4, 2, 15)
	b.box(x+4, y+7, 4, 2, 15)
	b.box(x-8, y+8+f%2, 4, 3, 1)
	b.box(x+5, y+8+(f+1)%2, 4, 3, 1)
	b.box(x-7, y+8+f%2, 3, 2, 14)
	b.box(x+5, y+8+(f+1)%2, 3, 2, 14)
	b.oval(x, y+3, 6, 4, 15)
	b.oval(x, y+2, 5, 3, 18)
	b.box(x-3, y+1, 2, 2, 19)
	b.box(x+2, y+1, 2, 2, 19)
	b.box(x-10, y+1, 3, 1, 9)
	b.box(x+8, y+1, 3, 1, 9)
	switch mode {
	case 1:
		b.box(x-9, y-6, 4, 5, 10)
		b.box(x+5, y-6, 4, 5, 10)
		b.box(x-8, y-5, 2, 3, 1)
		b.box(x+6, y-5, 2, 3, 1)
		b.box(x+9, y-1+f%2, 2, 4, 5)
		b.px(x+10, y+3+f%2, 6)
	case 2:
		b.poly(1, x-10, y-2, x-7, y-6, x-4, y-2, x-7, y-4)
		b.poly(1, x+4, y-2, x+7, y-6, x+10, y-2, x+7, y-4)
		if f >= 3 && f <= 5 {
			b.spark(x+15, y-10, 13)
			b.spark(x-15, y-12, 6)
		}
	default:
		b.box(x-8, y-5, 2, 3, 1)
		b.box(x+6, y-5, 2, 3, 1)
		b.box(x-9, y-6, 2, 1, 14)
		b.box(x+7, y-6, 2, 1, 14)
		if f%3 == 0 {
			b.box(x+13, y-6, 2, 4, 5)
			b.px(x+14, y-6, 6)
		}
	}
}

func effects(b canvas, mode, f int) {
	if mode == 1 {
		y := 23 - f%3
		b.poly(1, 18, y, 25, y+5, 31, y-2, 37, y+5, 45, y, 41, y+16, 22, y+16)
		b.poly(12, 20, y+2, 26, y+7, 31, y, 37, y+7, 43, y+2, 39, y+14, 24, y+14)
		b.box(25, y+11, 14, 2, 13)
		b.box(30, y+6, 3, 4, 20)
		b.spark(19-f%3, 17+f%2, 13)
		b.spark(45+f%3, 20-f%2, 6)
		return
	}
	for i := 0; i < 8; i++ {
		angle := float64(i) * math.Pi / 4
		r := float64(3 + f*4)
		x, y := 32+int(r*math.Cos(angle)), 33+int(r*math.Sin(angle)*.76)
		size := max(2, 5+f/2-max(0, f-4)*2)
		b.oval(x, y, size, size-1, 24)
		b.oval(x-1, y-1, size-1, size-2, 23)
		b.oval(x-2, y-2, size-3, max(0, size-4), 22)
		if f > 2 && i%2 == 0 {
			b.spark(x+int(8*math.Cos(angle)), y+int(8*math.Sin(angle)), 13)
		}
	}
}

func sheet(file string, w, h, rows int, draw func(canvas, int, int)) {
	img := image.NewPaletted(image.Rect(0, 0, w*8, h*rows), palette)
	for y := 0; y < rows; y++ {
		for x := 0; x < 8; x++ {
			draw(canvas{img, x * w, y * h, w, h}, y, x)
		}
	}
	out, err := os.Create(filepath.Join("assets", "pet", file))
	must(err)
	must(png.Encode(out, img))
	must(out.Close())
}

func main() {
	must(os.MkdirAll(filepath.Join("assets", "pet"), 0755))
	sheet("whale.png", 64, 64, 11, whale)
	sheet("pigs.png", 36, 32, 3, pig)
	sheet("effects.png", 64, 64, 2, effects)
	icon := image.NewPaletted(image.Rect(0, 0, 64, 64), palette)
	whale(canvas{icon, 0, 0, 64, 64}, 0, 0)
	f, err := os.Create(filepath.Join("assets", "icon.png"))
	must(err)
	must(png.Encode(f, icon))
	must(f.Close())
	clips := map[string][]uint16{"talk": {620}, "smoke": {340, 282, 225}, "track": {370, 460}, "catch": {225, 150, 325}, "score": {360, 455, 550}, "crown": {525, 660, 785}}
	for name, notes := range clips {
		sound(name, notes)
	}
}
func must(err error) {
	if err != nil {
		panic(err)
	}
}
func sound(name string, notes []uint16) {
	const rate, length = 12000, 960
	n := len(notes) * length
	wav := make([]byte, 44+n*2)
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], rate)
	binary.LittleEndian.PutUint32(wav[28:], rate*2)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], uint32(n*2))
	for i, note := range notes {
		for j := 0; j < length; j++ {
			env := float64(min(j, 25, length-j)) / 25 * float64(length-j) / length
			v := int16(3800 * env)
			if int(note)*j*2/rate%2 == 0 {
				v = -v
			}
			binary.LittleEndian.PutUint16(wav[44+2*(i*length+j):], uint16(v))
		}
	}
	must(os.WriteFile(filepath.Join("assets", "pet", name+".wav"), wav, 0644))
}
