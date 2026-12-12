//go:build windows

package main

import (
	"image"
	"syscall"
	"time"
	"unsafe"
)

const (
	windowStyleIndex    = ^uintptr(15) // GWL_STYLE
	windowExStyleIndex  = ^uintptr(19) // GWL_EXSTYLE
	windowExTopmost     = 0x8
	windowStyleCaption  = 0x00c00000
	windowStyleMaximize = 0x01000000
)

var (
	extendedWindowBounds = syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmGetWindowAttribute")
	queryShellState      = shell32.NewProc("SHQueryUserNotificationState")
)

type petWindowLayer struct {
	panel     uintptr
	top, hide bool
	valid     bool
}

func (p *petWindow) makeTop() {
	p.checkLayerAt = time.Time{}
	p.refreshWindowLayer(time.Now())
}

func (p *petWindow) refreshWindowLayer(now time.Time) {
	if now.Before(p.checkLayerAt) {
		return
	}
	p.checkLayerAt = now.Add(200 * time.Millisecond)
	fullscreen := p.cfg.Top && !p.manuallyHidden && p.fullscreenOnPetDisplay(w32("GetForegroundWindow"))
	p.applyWindowLayer(fullscreen)
}

func (p *petWindow) applyWindowLayer(fullscreen bool) {
	prev := p.windowLayer
	hide := p.manuallyHidden || fullscreen
	layer := petWindowLayer{panel: p.panel.hwnd, top: p.cfg.Top && !hide, hide: hide, valid: true}
	p.windowLayer = layer
	if hide {
		for _, hwnd := range [...]uintptr{layer.panel, p.hwnd} {
			if hwnd != 0 && w32("IsWindowVisible", hwnd) != 0 {
				w32("ShowWindow", hwnd, 0) // SW_HIDE
			}
		}
	}
	if layer == prev {
		return
	}
	const flags = 0x0213 // SWP_NOOWNERZORDER | SWP_NOACTIVATE | SWP_NOMOVE | SWP_NOSIZE
	top := ^uintptr(1)   // HWND_NOTOPMOST
	if layer.top {
		top = ^uintptr(0) // HWND_TOPMOST
	}
	for _, hwnd := range [...]uintptr{p.hwnd, layer.panel} {
		if hwnd == 0 {
			continue
		}
		w32("SetWindowPos", hwnd, top, 0, 0, 0, 0, flags)
	}
	if prev.hide && !hide {
		p.showDesktopWindows()
	}
}

func (p *petWindow) showDesktopWindows() {
	if p.windowLayer.hide {
		return
	}
	p.render(time.Now(), true)
	w32("ShowWindow", p.hwnd, 4) // SW_SHOWNOACTIVATE
	if p.panel.hwnd != 0 {
		w32("ShowWindow", p.panel.hwnd, 4)
	}
}

func (p *petWindow) fullscreenOnPetDisplay(hwnd uintptr) bool {
	anchor := winPoint(p.anchor.Sub(image.Pt(0, 1)))
	monitor := w32("MonitorFromPoint", uintptr(*(*uint64)(unsafe.Pointer(&anchor))), 2)
	info := winMonitor{Size: uint32(unsafe.Sizeof(winMonitor{}))}
	if w32("GetMonitorInfoW", monitor, addr(&info)) == 0 {
		return false
	}
	root := w32("GetAncestor", hwnd, 2) // GA_ROOT
	if root != 0 {
		hwnd = root
	}
	shell, desktop := w32("GetShellWindow"), w32("GetDesktopWindow")
	external := func(h uintptr) bool {
		return h != 0 && h != p.hwnd && h != p.panel.hwnd && h != shell && h != desktop &&
			w32("IsWindowVisible", h) != 0 && w32("IsIconic", h) == 0
	}
	if external(hwnd) {
		if fullscreenWindow(hwnd, info.Monitor, info.Work) {
			return true
		}
		owner := w32("GetAncestor", hwnd, 3) // GA_ROOTOWNER
		if owner != hwnd && external(owner) && fullscreenWindow(owner, info.Monitor, info.Work) {
			return true
		}
	}
	// The shell can report exclusive Direct3D fullscreen even when the game
	// does not expose a foreground window with measurable desktop bounds.
	const runningD3DFullscreen = 3
	var state uint32
	result, _, _ := queryShellState.Call(addr(&state))
	if result != 0 || state != runningD3DFullscreen {
		return false
	}
	return hwnd == 0 || w32("MonitorFromWindow", hwnd, 0) == monitor
}

func fullscreenWindow(hwnd uintptr, display, work rect) bool {
	var client rect
	var origin point
	if w32("GetClientRect", hwnd, addr(&client)) != 0 && w32("ClientToScreen", hwnd, addr(&origin)) != 0 {
		client = rect{origin.X, origin.Y, origin.X + client.R, origin.Y + client.B}
		if coversDisplay(client, display, 0) {
			return true
		}
	}
	var bounds rect
	result, _, _ := extendedWindowBounds.Call(hwnd, 9, addr(&bounds), unsafe.Sizeof(bounds)) // DWMWA_EXTENDED_FRAME_BOUNDS
	if result != 0 && w32("GetWindowRect", hwnd, addr(&bounds)) == 0 {
		return false
	}
	style := w32("GetWindowLongPtrW", hwnd, windowStyleIndex)
	return coversDisplay(bounds, display, style) || borderlessWorkArea(client, work, style)
}

func borderlessWorkArea(client, work rect, style uintptr) bool {
	const thickFrame = 0x00040000
	return style&wsPopup != 0 && style&(windowStyleCaption|thickFrame) == 0 && coversDisplay(client, work, 0)
}

func coversDisplay(window, display rect, style uintptr) bool {
	if style&windowStyleMaximize != 0 && style&windowStyleCaption == windowStyleCaption {
		return false // A regular maximized window may fill the monitor when the taskbar auto-hides.
	}
	const edgeGap = 2
	return window.L <= display.L+edgeGap && window.T <= display.T+edgeGap && window.R >= display.R-edgeGap && window.B >= display.B-edgeGap
}
