//go:build windows

package main

import (
	"image"
	"syscall"
	"time"
	"unsafe"
)

const (
	wmTrayIcon = 0x8004
	petTrayID  = 1
)

type notifyIconData struct {
	Size               uint32
	Window             uintptr
	ID, Flags, Message uint32
	Icon               uintptr
	Tip                [128]uint16
	State, StateMask   uint32
	Info               [256]uint16
	Version            uint32
	Title              [64]uint16
	InfoFlags          uint32
	GUID               [16]byte
	BalloonIcon        uintptr
}

type petTray struct {
	icon            uintptr
	explorerEvent   uint32
	added, version4 bool
	retryAt         time.Time
}

var shellNotifyIcon = shell32.NewProc("Shell_NotifyIconW")

func createEmojiIcon(sprite image.Image) uintptr {
	const size = 32
	if sprite == nil || sprite.Bounds().Empty() {
		return 0
	}
	var pixels pixelSurface
	if !pixels.size(size, size) {
		return 0
	}
	defer pixels.close()
	clear(pixels.bits)
	pixels.sprite(sprite, sprite.Bounds(), 0, 0, size, size)
	// The color DIB contains 32-bit alpha. A monochrome mask is still required by ICONINFO.
	var maskBits [size * size / 8]byte
	mask := g32("CreateBitmap", size, size, 1, 1, addr(&maskBits[0]))
	if mask == 0 {
		return 0
	}
	defer g32("DeleteObject", mask)
	g32("SelectObject", pixels.dc, pixels.previous)
	info := struct {
		IsIcon, X, Y uint32
		Mask, Color  uintptr
	}{IsIcon: 1, Mask: mask, Color: pixels.bitmap}
	return w32("CreateIconIndirect", addr(&info))
}

func (p *petWindow) startTray() {
	p.tray.explorerEvent = uint32(w32("RegisterWindowMessageW", addr(utf16("TaskbarCreated"))))
	p.tray.icon = createEmojiIcon(p.approved.emoji[emojiSmile])
	p.ensureTray(time.Now())
}

func (p *petWindow) ensureTray(now time.Time) {
	tray := &p.tray
	if tray.icon == 0 || tray.added || now.Before(tray.retryAt) {
		return
	}
	tray.retryAt = now.Add(3 * time.Second)
	data := notifyIconData{Window: p.hwnd, ID: petTrayID, Flags: 0x87, Message: wmTrayIcon, Icon: tray.icon}
	data.Size = uint32(unsafe.Sizeof(data))
	tip, _ := syscall.UTF16FromString("鲸鱼娘 · 点击唤醒桌宠")
	copy(data.Tip[:], tip)
	if result, _, _ := shellNotifyIcon.Call(0, addr(&data)); result != 0 { // NIM_ADD
		tray.added = true
		data.Version = 4
		result, _, _ = shellNotifyIcon.Call(4, addr(&data)) // NIM_SETVERSION
		tray.version4 = result != 0
	}
}

func (p *petWindow) closeTray() {
	if p.tray.added {
		data := notifyIconData{Window: p.hwnd, ID: petTrayID}
		data.Size = uint32(unsafe.Sizeof(data))
		shellNotifyIcon.Call(2, addr(&data)) // NIM_DELETE
	}
	if p.tray.icon != 0 {
		w32("DestroyIcon", p.tray.icon)
	}
	p.tray = petTray{}
}

func (p *petWindow) minimizeToTray(now time.Time) {
	p.menu = false
	if !p.tray.added {
		p.ensureTray(now)
		if !p.tray.added {
			p.notify("任务栏图标暂时不可用，请稍后再收起桌宠。")
			p.render(now, true)
			return
		}
	}
	p.manuallyHidden = true
	p.makeTop()
}

func (p *petWindow) trayCallback(w, l uintptr, now time.Time) {
	id := w
	if p.tray.version4 {
		id = (l >> 16) & 0xffff
	}
	if id != petTrayID || !p.tray.added {
		return
	}
	switch l & 0xffff {
	case wmLeftUp, 0x0400, 0x0401: // WM_LBUTTONUP, NIN_SELECT, NIN_KEYSELECT
		p.manuallyHidden = false
		p.makeTop()
		if !p.windowLayer.hide {
			p.activity(now)
			p.showDesktopWindows()
		}
	}
}
