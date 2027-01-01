package main

// The window of the tray menu: a layered popup that closes on a choice, Esc
// or a click anywhere else.

import (
	"math"
	"syscall"
	"unsafe"
)

var (
	pGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")
	pGetDpiForMonitor = syscall.NewLazyDLL("shcore.dll").NewProc("GetDpiForMonitor")
)

const (
	menuClass = "DarkHourLoginMenu"
	menuTimer = 1
)

type MenuWindow struct {
	hwnd     uintptr
	ui       *TrayMenu
	k        float64
	x, y     int
	open     bool
	tracking bool
}

var trayMenu MenuWindow

func (w *MenuWindow) show() {
	if w.hwnd == 0 {
		registerClass(menuClass, syscall.NewCallback(menuProc))
		w.hwnd = call(pCreateWindowExW, WS_EX_LAYERED|WS_EX_TOPMOST|WS_EX_TOOLWINDOW,
			uintptr(unsafe.Pointer(u16(menuClass))), uintptr(unsafe.Pointer(u16("DarkHour Login"))),
			WS_POPUP, 0, 0, 1, 1, 0, 0, app.inst, 0)
		if w.hwnd == 0 {
			return
		}
	}
	launcher.saver = saverEnabled()
	w.ui = NewTrayMenu(&launcher, app.tr)

	var pt POINT
	call(pGetCursorPos, uintptr(unsafe.Pointer(&pt)))
	mon := call(pMonitorFromPoint, uintptr(uint32(pt.X))|uintptr(uint32(pt.Y))<<32, 2 /*MONITOR_DEFAULTTONEAREST*/)
	wa := workArea(mon)
	dx, dy := uint32(96), uint32(96)
	if pGetDpiForMonitor.Find() == nil {
		call(pGetDpiForMonitor, mon, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy)))
	}
	w.k = max(0.5, min(float64(dx)/96, float64(wa.Bottom-wa.Top)/w.ui.h))

	// up and to the right of the cursor, kept inside the work area
	mw, mh := w.size()
	w.x, w.y = int(pt.X), int(pt.Y)-mh
	if w.y < int(wa.Top) {
		w.y = int(pt.Y)
	}
	w.x = max(int(wa.Left), min(w.x, int(wa.Right)-mw))
	w.y = max(int(wa.Top), min(w.y, int(wa.Bottom)-mh))

	w.open = true
	w.paint()
	call(pSetWindowPos, w.hwnd, HWND_TOPMOST, uintptr(w.x), uintptr(w.y), uintptr(mw), uintptr(mh), SWP_SHOWWINDOW)
	call(pSetForegroundWindow, w.hwnd)
	call(pSetFocus, w.hwnd)
	call(pSetTimer, w.hwnd, menuTimer, 50, 0)
}

func (w *MenuWindow) size() (int, int) {
	return int(math.Ceil(menuW * w.k)), int(math.Ceil(w.ui.h * w.k))
}

func (w *MenuWindow) hide() {
	if !w.open {
		return
	}
	w.open, w.tracking = false, false
	call(pKillTimer, w.hwnd, menuTimer)
	call(pShowWindow, w.hwnd, SW_HIDE)
}

func (w *MenuWindow) paint() {
	if !w.open {
		return
	}
	mw, mh := w.size()
	dc := call(pCreateCompatibleDC, 0)
	defer call(pDeleteDC, dc)
	bmp, pix := newDIB(dc, mw, mh)
	if bmp == 0 {
		return
	}
	defer call(pDeleteObject, bmp)
	old := call(pSelectObject, dc, bmp)
	defer call(pSelectObject, dc, old)
	w.ui.Draw(&Canvas{W: mw, H: mh, Pix: pix}, w.k)
	dst, sz, src := POINT{int32(w.x), int32(w.y)}, SIZE{int32(mw), int32(mh)}, POINT{}
	bf := BLENDFUNCTION{AC_SRC_OVER, 0, 255, AC_SRC_ALPHA}
	call(pUpdateLayeredWindow, w.hwnd, 0, uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&sz)), dc,
		uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&bf)), ULW_ALPHA)
}

func (w *MenuWindow) setHot(i int) {
	if i != w.ui.hot {
		w.ui.hot = i
		w.paint()
	}
}

func (w *MenuWindow) choose(i int) {
	if i < 0 || !w.open {
		return
	}
	it := w.ui.items[i]
	if !it.keep {
		call(pSetForegroundWindow, app.hwnd)
		w.hide()
	}
	app.menuCommand(it.cmd)
	w.paint()
}

// clickedOutside: a fallback for when Windows did not make us the active
// window, so there is no WM_ACTIVATE when the user clicks elsewhere.
func (w *MenuWindow) clickedOutside() bool {
	if call(pGetAsyncKeyState, 1)&0x8000 == 0 && call(pGetAsyncKeyState, 2)&0x8000 == 0 {
		return false
	}
	var pt POINT
	call(pGetCursorPos, uintptr(unsafe.Pointer(&pt)))
	mw, mh := w.size()
	x, y := int(pt.X)-w.x, int(pt.Y)-w.y
	return x < 0 || y < 0 || x >= mw || y >= mh
}

func menuProc(hwnd, msg, wp, lp uintptr) uintptr {
	w := &trayMenu
	if !w.open {
		return call(pDefWindowProcW, hwnd, msg, wp, lp)
	}
	x, y := float64(int16(lp&0xFFFF)), float64(int16(lp>>16&0xFFFF))
	switch uint32(msg) {
	case WM_ACTIVATE:
		if wp&0xFFFF == 0 {
			w.hide()
		}
		return 0
	case WM_TIMER:
		if w.clickedOutside() {
			w.hide()
		}
		return 0
	case WM_MOUSEMOVE:
		if !w.tracking {
			tm := trackMouse{Flags: 2 /*TME_LEAVE*/, Hwnd: hwnd}
			tm.CbSize = uint32(unsafe.Sizeof(tm))
			w.tracking = call(pTrackMouseEvent, uintptr(unsafe.Pointer(&tm))) != 0
		}
		w.setHot(w.ui.hit(x, y))
		return 0
	case WM_MOUSELEAVE:
		w.tracking = false
		w.setHot(-1)
		return 0
	case WM_LBUTTONUP, WM_RBUTTONUP:
		w.choose(w.ui.hit(x, y))
		return 0
	case WM_KEYDOWN:
		switch wp {
		case 0x26:
			w.ui.move(-1)
			w.paint()
		case 0x28:
			w.ui.move(1)
			w.paint()
		case 0x0D, 0x20:
			w.choose(w.ui.hot)
		case 0x1B:
			w.hide()
		}
		return 0
	case WM_CLOSE:
		w.hide()
		return 0
	}
	return call(pDefWindowProcW, hwnd, msg, wp, lp)
}
