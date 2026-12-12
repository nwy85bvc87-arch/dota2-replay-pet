//go:build windows

package main

import (
	"os"
	"testing"
	"time"
	"unsafe"
)

func TestCoversDisplay(t *testing.T) {
	screen := rect{-1920, 0, 0, 1080}
	for _, tc := range []struct {
		name   string
		bounds rect
		style  uintptr
		want   bool
	}{
		{"borderless game", screen, wsPopup, true},
		{"one-pixel compositor inset", rect{-1919, 1, -1, 1079}, wsPopup, true},
		{"regular maximized with auto-hide", screen, windowStyleCaption | windowStyleMaximize, false},
		{"normal window", rect{-1900, 40, -900, 600}, windowStyleCaption, false},
		{"fullscreen on another display", rect{0, 0, 1920, 1080}, wsPopup, false},
	} {
		if got := coversDisplay(tc.bounds, screen, tc.style); got != tc.want {
			t.Errorf("%s: fullscreen=%t, want %t", tc.name, got, tc.want)
		}
	}
	work := rect{-1920, 0, 0, 1040}
	if !borderlessWorkArea(work, work, wsPopup) || borderlessWorkArea(work, work, wsPopup|windowStyleCaption) ||
		borderlessWorkArea(work, work, wsPopup|0x00040000) {
		t.Error("borderless work-area game was not distinguished from an ordinary maximized window")
	}
}

func TestNativeFullscreenLayer(t *testing.T) {
	if os.Getenv("DOTA_PET_NATIVE") == "" {
		t.Skip("opt-in test requires an interactive Windows desktop")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if err := runDesktopPet(func(p *petWindow) {
		defer w32("DestroyWindow", p.hwnd)
		p.closePanel()
		p.cfg.Top = true
		anchor := winPoint(p.anchor)
		monitor := w32("MonitorFromPoint", uintptr(*(*uint64)(unsafe.Pointer(&anchor))), 2)
		info := winMonitor{Size: uint32(unsafe.Sizeof(winMonitor{}))}
		if w32("GetMonitorInfoW", monitor, addr(&info)) == 0 {
			t.Error("cannot obtain physical display bounds")
			return
		}
		bounds := info.Monitor
		full := createWindow(0, "STATIC", "Fullscreen test", wsPopup, int(bounds.L), int(bounds.T), int(bounds.R-bounds.L), int(bounds.B-bounds.T), 0, 0, p.instance)
		normal := createWindow(0, "STATIC", "Normal window test", wsPopup, int(bounds.L)+20, int(bounds.T)+40, 270, 220, 0, 0, p.instance)
		if full == 0 || normal == 0 {
			t.Error("cannot create test windows")
			return
		}
		defer w32("DestroyWindow", full)
		defer w32("DestroyWindow", normal)
		p.openPanel("replay", false)
		isTop := func(hwnd uintptr) bool {
			return w32("GetWindowLongPtrW", hwnd, windowExStyleIndex)&windowExTopmost != 0
		}
		if p.panel.hwnd == 0 {
			t.Error("cannot open replay settings panel")
			return
		}
		w32("ShowWindow", full, 4) // SW_SHOWNOACTIVATE
		w32("ShowWindow", normal, 4)
		p.applyWindowLayer(p.fullscreenOnPetDisplay(full))
		if !p.windowLayer.hide || isTop(p.hwnd) || isTop(p.panel.hwnd) || w32("IsWindowVisible", p.hwnd) != 0 || w32("IsWindowVisible", p.panel.hwnd) != 0 {
			t.Error("pet and its panel remained visible in borderless fullscreen")
		}
		now := time.Now()
		p.checkLayerAt = now.Add(time.Second)
		p.tick(now)
		if w32("IsWindowVisible", p.hwnd) != 0 || w32("IsWindowVisible", p.panel.hwnd) != 0 {
			t.Error("the animation timer showed a hidden desktop pet or panel")
		}
		focus := w32("GetForegroundWindow")
		p.applyWindowLayer(p.fullscreenOnPetDisplay(normal))
		if p.windowLayer.hide || !isTop(p.hwnd) || !isTop(p.panel.hwnd) || w32("IsWindowVisible", p.hwnd) == 0 ||
			w32("IsWindowVisible", p.panel.hwnd) == 0 || w32("GetForegroundWindow") != focus {
			t.Error("foreground changed or desktop pet did not restore topmost mode")
		}
		p.cfg.Top = false
		p.makeTop()
		if isTop(p.hwnd) || isTop(p.panel.hwnd) {
			t.Error("desktop pet ignored the disabled topmost setting")
		}
	}); err != nil {
		t.Fatal(err)
	}
}

func TestNativeTrayRestoresMinimizedPet(t *testing.T) {
	if os.Getenv("DOTA_PET_NATIVE") == "" {
		t.Skip("opt-in test requires an interactive Windows desktop")
	}
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if err := runDesktopPet(func(p *petWindow) {
		defer w32("DestroyWindow", p.hwnd)
		p.closePanel()
		if !p.tray.added || p.tray.icon == 0 {
			t.Fatal("Explorer did not register the existing smile emoji as a tray icon")
		}
		p.cfg.Top = false
		p.makeTop()
		p.openPanel("replay", false)
		p.petAction("minimize", 0)
		if !p.manuallyHidden || w32("IsWindowVisible", p.hwnd) != 0 || w32("IsWindowVisible", p.panel.hwnd) != 0 || !p.tray.added {
			t.Fatal("manual minimize did not hide both windows and retain the tray icon")
		}
		p.machine.reset(sleeping, time.Now())
		notify := uintptr(0x0400) // NIN_SELECT
		if p.tray.version4 {
			notify |= petTrayID << 16
		}
		w32("SendMessageW", p.hwnd, wmTrayIcon, petTrayID, notify)
		if p.manuallyHidden || w32("IsWindowVisible", p.hwnd) == 0 || w32("IsWindowVisible", p.panel.hwnd) == 0 || p.machine.State != waking {
			t.Fatal("tray icon callback did not restore the windows and wake the pet")
		}
		w32("SendMessageW", p.hwnd, 0x0112, 0xf020, 0) // WM_SYSCOMMAND, SC_MINIMIZE
		if !p.manuallyHidden || w32("IsWindowVisible", p.hwnd) != 0 {
			t.Fatal("system minimize did not route to the tray")
		}
		w32("SendMessageW", p.hwnd, wmTrayIcon, petTrayID, notify)
		if p.manuallyHidden || w32("IsWindowVisible", p.hwnd) == 0 {
			t.Fatal("tray icon did not restore a window hidden by system minimize")
		}
	}); err != nil {
		t.Fatal(err)
	}
}
