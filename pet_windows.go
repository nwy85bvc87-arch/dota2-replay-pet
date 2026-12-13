//go:build windows

package main

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

var (
	user32     = syscall.NewLazyDLL("user32.dll")
	gdi32      = syscall.NewLazyDLL("gdi32.dll")
	kernel32   = syscall.NewLazyDLL("kernel32.dll")
	shell32    = syscall.NewLazyDLL("shell32.dll")
	comctl32   = syscall.NewLazyDLL("comctl32.dll")
	winmm      = syscall.NewLazyDLL("winmm.dll")
	monitorDPI = syscall.NewLazyDLL("shcore.dll").NewProc("GetDpiForMonitor")
	petCurrent *petWindow
)

func w32(name string, args ...uintptr) uintptr {
	r, _, _ := user32.NewProc(name).Call(args...)
	return r
}
func g32(name string, args ...uintptr) uintptr {
	r, _, _ := gdi32.NewProc(name).Call(args...)
	return r
}
func addr[T any](p *T) uintptr { return uintptr(unsafe.Pointer(p)) }
func utf16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return p
}
func hideProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
func lockMatch(dir string) (*os.File, error) {
	path := filepath.Join(dir, "match.lock")
	h, err := syscall.CreateFile(utf16(path), syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

type point struct{ X, Y int32 }
type rect struct{ L, T, R, B int32 }
type winMessage struct {
	hwnd    uintptr
	message uint32
	w, l    uintptr
	tick    uint32
	at      point
	private uint32
}
type winClass struct {
	Size, Style                   uint32
	Proc                          uintptr
	ClassExtra, WindowExtra       int32
	Instance, Icon, Cursor, Brush uintptr
	Menu, Name                    *uint16
	SmallIcon                     uintptr
}
type winMonitor struct {
	Size          uint32
	Monitor, Work rect
	Flags         uint32
}

const (
	petClass         = "DotaReplayPet3.Sprite"
	panelClass       = "DotaReplayPet3.Panel"
	petAppTitle      = "Dota 2 录像分析 " + petVersion
	wmTimer          = 0x0113
	wmJob            = 0x8003
	wmMouseMove      = 0x0200
	wmMouseLeave     = 0x02a3
	wmLeftDown       = 0x0201
	wmLeftUp         = 0x0202
	wmRightUp        = 0x0205
	wmClose          = 0x0010
	wmDestroy        = 0x0002
	wmDPIChanged     = 0x02e0
	wmDisplayChanged = 0x007e
	wmCommand        = 0x0111
	wmActivate       = 0x0006
	wmKeyDown        = 0x0100
	wmPaint          = 0x000f
	wmEraseBkgnd     = 0x0014
	wmPrintClient    = 0x0318
	wmEditColor      = 0x0133
	wmStaticColor    = 0x0138
	wsVisible        = 0x10000000
	wsPopup          = 0x80000000
	wsChild          = 0x40000000
	wsTab            = 0x10000
)

type paintState struct {
	DC                 uintptr
	Erase              int32
	Area               rect
	Restore, IncUpdate int32
	Reserved           [32]byte
}

func syscallCallback(fn any) uintptr { return syscall.NewCallback(fn) }

func main() {
	if len(os.Args) == 5 && os.Args[1] == "--parse" {
		id, err := strconv.ParseUint(os.Args[4], 10, 64)
		if err == nil {
			out, e := parseReplay(os.Args[2], id)
			err = e
			if err == nil {
				err = saveJSON(os.Args[3], out)
			}
		}
		if err != nil {
			os.Exit(2)
		}
		return
	}
	if err := startDesktopPet(); err != nil {
		w32("MessageBoxW", 0, addr(utf16(err.Error())), addr(utf16(petAppTitle)), 0x10)
	}
}

func registerPetClass(instance uintptr, name string, proc uintptr, brush uintptr) bool {
	icon := w32("LoadIconW", instance, 1)
	c := winClass{Size: uint32(unsafe.Sizeof(winClass{})), Proc: proc, Instance: instance, Icon: icon, SmallIcon: icon,
		Cursor: w32("LoadCursorW", 0, 32512), Brush: brush, Name: utf16(name)}
	return w32("RegisterClassExW", addr(&c)) != 0
}

func createWindow(ex uintptr, class, title string, style uintptr, x, y, w, h int, parent, id, instance uintptr) uintptr {
	return w32("CreateWindowExW", ex, addr(utf16(class)), addr(utf16(title)), style, uintptr(x), uintptr(y), uintptr(w), uintptr(h), parent, id, instance, 0)
}

func monitorAt(p point) (image.Rectangle, int) {
	mon := w32("MonitorFromPoint", uintptr(*(*uint64)(unsafe.Pointer(&p))), 2)
	info := winMonitor{Size: uint32(unsafe.Sizeof(winMonitor{}))}
	if w32("GetMonitorInfoW", mon, addr(&info)) == 0 {
		info.Work = rect{0, 0, int32(w32("GetSystemMetrics", 0)), int32(w32("GetSystemMetrics", 1))}
	}
	dx, dy := uint32(96), uint32(96)
	if monitorDPI.Find() == nil {
		monitorDPI.Call(mon, 0, addr(&dx), addr(&dy))
	}
	if dx < 72 || dx > 480 {
		dx = 96
	}
	return image.Rect(int(info.Work.L), int(info.Work.T), int(info.Work.R), int(info.Work.B)), int(dx)
}

func cursorNow() point                 { var p point; w32("GetCursorPos", addr(&p)); return p }
func localMouse(l uintptr) image.Point { return image.Pt(int(int16(l)), int(int16(l>>16))) }
func winPoint(p image.Point) point     { return point{int32(p.X), int32(p.Y)} }
func clampPoint(origin image.Point, size image.Point, work image.Rectangle) image.Point {
	return image.Pt(max(work.Min.X, min(origin.X, work.Max.X-size.X)), max(work.Min.Y, min(origin.Y, work.Max.Y-size.Y)))
}

type pixelSurface struct {
	dc, bitmap, previous uintptr
	bits                 []uint32
	width, height        int
}

func (d *pixelSurface) size(w, h int) bool {
	if d.dc != 0 && d.width == w && d.height == h {
		return true
	}
	d.close()
	if w < 1 || h < 1 || w > 4096 || h > 4096 {
		return false
	}
	dc := g32("CreateCompatibleDC", 0)
	if dc == 0 {
		return false
	}
	info := struct {
		Size         uint32
		W, H         int32
		Planes, Bits uint16
		Rest         [6]uint32
	}{Size: 40, W: int32(w), H: -int32(h), Planes: 1, Bits: 32}
	var b *uint32
	bmp := g32("CreateDIBSection", dc, addr(&info), 0, addr(&b), 0, 0)
	if bmp == 0 || b == nil {
		if bmp != 0 {
			g32("DeleteObject", bmp)
		}
		g32("DeleteDC", dc)
		return false
	}
	d.dc, d.bitmap, d.previous = dc, bmp, g32("SelectObject", dc, bmp)
	d.bits, d.width, d.height = unsafe.Slice(b, w*h), w, h
	return true
}
func (d *pixelSurface) close() {
	if d.dc == 0 {
		return
	}
	g32("SelectObject", d.dc, d.previous)
	g32("DeleteObject", d.bitmap)
	g32("DeleteDC", d.dc)
	*d = pixelSurface{}
}
func (d *pixelSurface) fill(r image.Rectangle, ink uint32) {
	r = r.Intersect(image.Rect(0, 0, d.width, d.height))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := d.bits[y*d.width+r.Min.X : y*d.width+r.Max.X]
		for i := range row {
			row[i] = ink
		}
	}
}

func (d *pixelSurface) pixelBox(r image.Rectangle, edge, ink uint32, u int) {
	d.fill(image.Rect(r.Min.X+u, r.Min.Y, r.Max.X-u, r.Max.Y), edge)
	d.fill(image.Rect(r.Min.X, r.Min.Y+u, r.Max.X, r.Max.Y-u), edge)
	d.fill(r.Inset(u), ink)
}

func (d *pixelSurface) sprite(img image.Image, source image.Rectangle, x, y, w, h int) {
	if img == nil || w <= 0 || h <= 0 {
		return
	}
	for iy := max(0, -y); iy < min(h, d.height-y); iy++ {
		for ix := max(0, -x); ix < min(w, d.width-x); ix++ {
			pr, pg, pb, pa := img.At(source.Min.X+ix*source.Dx()/w, source.Min.Y+iy*source.Dy()/h).RGBA()
			a := uint32(pa >> 8)
			if a == 0 {
				continue
			}
			index := (y+iy)*d.width + (x + ix)
			if a == 255 {
				d.bits[index] = 0xff000000 | uint32(pr>>8)<<16 | uint32(pg>>8)<<8 | uint32(pb>>8)
				continue
			}
			old := d.bits[index]
			keep := 255 - a
			merge := func(s uint32, bits int) uint32 { return s + (old>>bits&255)*keep/255 }
			d.bits[index] = merge(a, 24)<<24 | merge(uint32(pr>>8), 16)<<16 | merge(uint32(pg>>8), 8)<<8 | merge(uint32(pb>>8), 0)
		}
	}
}

func (d *pixelSurface) present(hwnd uintptr, origin image.Point) bool {
	dest, src, sz := winPoint(origin), point{}, point{int32(d.width), int32(d.height)}
	blend := uint32(0x01ff0000)
	return w32("UpdateLayeredWindow", hwnd, 0, addr(&dest), addr(&sz), d.dc, addr(&src), 0, addr(&blend), 2) != 0
}

func rgbref(ink uint32) uintptr { return uintptr(ink>>16&255 | ink&0xff00 | ink&255<<16) }

type labelStyle struct{ size, weight int }

func (p *petWindow) font(size, weight int) uintptr {
	key := labelStyle{size, weight}
	if handle := p.fonts[key]; handle != 0 {
		return handle
	}
	h := g32("CreateFontW", uintptr(-size), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0, addr(utf16("Microsoft YaHei UI")))
	p.fonts[key] = h
	return h
}
func (p *petWindow) pixelText(r image.Rectangle, text string, size int, ink uint32, flags uintptr) {
	if text == "" || r.Empty() {
		return
	}
	d := &p.surface
	rr := rect{int32(r.Min.X), int32(r.Min.Y), int32(r.Max.X), int32(r.Max.Y)}
	old := g32("SelectObject", d.dc, p.font(size, 600))
	g32("SetTextColor", d.dc, rgbref(ink))
	g32("SetBkMode", d.dc, 1)
	w32("DrawTextW", d.dc, addr(utf16(text)), ^uintptr(0), addr(&rr), flags|0x800)
	g32("SelectObject", d.dc, old)
	// DrawText can clear alpha in the touched DIB pixels. Text areas have opaque backgrounds.
	r = r.Intersect(image.Rect(0, 0, d.width, d.height))
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			d.bits[y*d.width+x] |= 0xff000000
		}
	}
}

func shellOpen(path string) bool {
	v, _, _ := shell32.NewProc("ShellExecuteW").Call(0, addr(utf16("open")), addr(utf16(path)), 0, 0, 1)
	return v > 32
}

func applyWinDPI() {
	proc := user32.NewProc("SetProcessDpiAwarenessContext")
	if proc.Find() != nil || w32("SetProcessDpiAwarenessContext", ^uintptr(3)) == 0 {
		w32("SetProcessDPIAware")
	}
}

func playChip(name string, volume int) []byte {
	if volume < 1 {
		return nil
	}
	data, err := petAssets.ReadFile("assets/pet/audio-v2/" + name + ".wav")
	if err != nil || len(data) < 44 {
		return nil
	}
	for i := 44; i+1 < len(data); i += 2 {
		n := int16(binary.LittleEndian.Uint16(data[i:]))
		binary.LittleEndian.PutUint16(data[i:], uint16(int16(int(n)*volume/100)))
	}
	ok, _, _ := winmm.NewProc("PlaySoundW").Call(addr(&data[0]), 0, 0x0005)
	runtime.KeepAlive(data)
	if ok == 0 {
		return nil
	}
	return data
}

func colorBrush(r, g, b uint8) uintptr {
	return g32("CreateSolidBrush", rgbref(uint32(color.RGBA{r, g, b, 255}.R)<<16|uint32(g)<<8|uint32(b)))
}

func prettyBytes(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}
