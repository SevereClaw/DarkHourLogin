package main

// Windows part of the launcher: the window, input, the text field and the
// system switches.

import (
	"os/exec"
	"strconv"
	"sync/atomic"
	"syscall"
	"unsafe"
)

var (
	pBeginPaint               = user32.NewProc("BeginPaint")
	pEndPaint                 = user32.NewProc("EndPaint")
	pInvalidateRect           = user32.NewProc("InvalidateRect")
	pAdjustWindowRectEx       = user32.NewProc("AdjustWindowRectEx")
	pAdjustWindowRectExForDpi = user32.NewProc("AdjustWindowRectExForDpi")
	pGetDpiForWindow          = user32.NewProc("GetDpiForWindow")
	pMonitorFromPoint         = user32.NewProc("MonitorFromPoint")
	pMonitorFromWindow        = user32.NewProc("MonitorFromWindow")
	pGetMonitorInfoW          = user32.NewProc("GetMonitorInfoW")
	pSetCapture               = user32.NewProc("SetCapture")
	pReleaseCapture           = user32.NewProc("ReleaseCapture")
	pTrackMouseEvent          = user32.NewProc("TrackMouseEvent")
	pGetKeyState              = user32.NewProc("GetKeyState")
	pIsWindowVisible          = user32.NewProc("IsWindowVisible")
	pIsIconic                 = user32.NewProc("IsIconic")
	pSetFocus                 = user32.NewProc("SetFocus")
	pSetWindowTextW           = user32.NewProc("SetWindowTextW")
	pGetWindowTextW           = user32.NewProc("GetWindowTextW")
	pUnregisterHotKey         = user32.NewProc("UnregisterHotKey")
	pAllowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
	pBitBlt                   = gdi32.NewProc("BitBlt")
	pSetBkColor               = gdi32.NewProc("SetBkColor")
	pCreateSolidBrush         = gdi32.NewProc("CreateSolidBrush")
	pOpenClipboard            = user32.NewProc("OpenClipboard")
	pCloseClipboard           = user32.NewProc("CloseClipboard")
	pEmptyClipboard           = user32.NewProc("EmptyClipboard")
	pSetClipboardData         = user32.NewProc("SetClipboardData")
	pGetClipboardData         = user32.NewProc("GetClipboardData")
	pGlobalAlloc              = kernel32.NewProc("GlobalAlloc")
	pGlobalLock               = kernel32.NewProc("GlobalLock")
	pGlobalUnlock             = kernel32.NewProc("GlobalUnlock")
	pGlobalSize               = kernel32.NewProc("GlobalSize")
	pGlobalFree               = kernel32.NewProc("GlobalFree")
	pRtlMoveMemory            = kernel32.NewProc("RtlMoveMemory")
	pGetSystemPowerStatus     = kernel32.NewProc("GetSystemPowerStatus")
	pGetOpenFileNameW         = syscall.NewLazyDLL("comdlg32.dll").NewProc("GetOpenFileNameW")
	pDwmSetWindowAttribute    = dwmapi.NewProc("DwmSetWindowAttribute")
)

const (
	launcherClass   = "DarkHourLoginLauncher"
	launcherStyle   = 0x00CA0000 | 0x02000000 // CAPTION|SYSMENU|MINIMIZEBOX|CLIPCHILDREN
	launcherTimer   = 1
	wmRefresh       = WM_APP + 4 // a background change finished
	WM_ACTIVATE     = 0x0006
	WM_SETFONT      = 0x0030
	WM_PAINT        = 0x000F
	WM_ERASEBKGND   = 0x0014
	WM_SETICON      = 0x0080
	WM_SYSCHAR      = 0x0106
	WM_CTLCOLOREDIT = 0x0133
	WM_LBUTTONUP    = 0x0202
	WM_CAPTURECHG   = 0x0215
	WM_MOUSELEAVE   = 0x02A3
	WM_DPICHANGED   = 0x02E0
)

type RECT struct{ Left, Top, Right, Bottom int32 }

type paintStruct struct {
	Hdc       uintptr
	Erase     int32
	Paint     RECT
	Restore   int32
	IncUpdate int32
	Reserved  [32]byte
}

type monitorInfo struct {
	CbSize        uint32
	Monitor, Work RECT
	Flags         uint32
}

type trackMouse struct {
	CbSize, Flags uint32
	Hwnd          uintptr
	HoverTime     uint32
}

// LauncherWindow owns the window and implements Host.
type LauncherWindow struct {
	hwnd     uintptr
	ui       *Launcher
	memDC    uintptr
	bmp, old uintptr
	w, h     int
	active   bool
	tracking bool
	saver    bool // cached: the registry is too slow for every frame

	edit      uintptr
	editFont  uintptr
	editBrush uintptr
	changed   func(string)

	autoBusy atomic.Bool // the logon task is being created or removed
	autoWant bool
}

var launcher LauncherWindow

func workArea(mon uintptr) RECT {
	mi := monitorInfo{}
	mi.CbSize = uint32(unsafe.Sizeof(mi))
	call(pGetMonitorInfoW, mon, uintptr(unsafe.Pointer(&mi)))
	return mi.Work
}

// open shows the launcher, creating the window on first use.
func (w *LauncherWindow) open() {
	if w.hwnd == 0 && !w.create() {
		return
	}
	w.saver = saverEnabled()
	w.ui.Refresh()
	if call(pIsIconic, w.hwnd) != 0 {
		call(pShowWindow, w.hwnd, 9 /*SW_RESTORE*/)
	} else {
		call(pShowWindow, w.hwnd, 5 /*SW_SHOW*/)
	}
	call(pSetForegroundWindow, w.hwnd)
	call(pSetTimer, w.hwnd, launcherTimer, 33, 0)
	w.frame()
}

func (w *LauncherWindow) create() bool {
	registerClass(launcherClass, syscall.NewCallback(launcherProc))
	w.hwnd = call(pCreateWindowExW, 0, uintptr(unsafe.Pointer(u16(launcherClass))), uintptr(unsafe.Pointer(u16("DarkHour Login"))),
		launcherStyle, 0, 0, 100, 100, 0, 0, app.inst, 0)
	if w.hwnd == 0 {
		return false
	}
	dark := int32(1)
	if pDwmSetWindowAttribute.Find() == nil {
		call(pDwmSetWindowAttribute, w.hwnd, 20 /*DWMWA_USE_IMMERSIVE_DARK_MODE*/, uintptr(unsafe.Pointer(&dark)), 4)
	}
	call(pSendMessageW, w.hwnd, WM_SETICON, 0, app.nid.HIcon)
	call(pSendMessageW, w.hwnd, WM_SETICON, 1, app.nid.HIcon)
	w.ui = NewLauncher(w, app.tr)

	// centre on the primary monitor
	mon := call(pMonitorFromPoint, 0, 1 /*MONITOR_DEFAULTTOPRIMARY*/)
	wa := workArea(mon)
	call(pSetWindowPos, w.hwnd, 0, uintptr(wa.Left), uintptr(wa.Top), 0, 0, 0x1|0x4|SWP_NOACTIVATE) // NOSIZE|NOZORDER
	dpi := 96
	if pGetDpiForWindow.Find() == nil {
		dpi = int(call(pGetDpiForWindow, w.hwnd))
	}
	ow, oh := w.resize(dpi, wa)
	x, y := int(wa.Left)+(int(wa.Right-wa.Left)-ow)/2, int(wa.Top)+(int(wa.Bottom-wa.Top)-oh)/2
	call(pSetWindowPos, w.hwnd, 0, uintptr(x), uintptr(y), uintptr(ow), uintptr(oh), 0x4|SWP_NOACTIVATE)
	return true
}

// resize rebuilds the pixel buffer for a DPI, shrinking the window when the
// screen is too small for it. Returns the outer window size.
func (w *LauncherWindow) resize(dpi int, wa RECT) (int, int) {
	var fr RECT
	if pAdjustWindowRectExForDpi.Find() == nil {
		call(pAdjustWindowRectExForDpi, uintptr(unsafe.Pointer(&fr)), launcherStyle, 0, 0, uintptr(dpi))
	} else {
		call(pAdjustWindowRectEx, uintptr(unsafe.Pointer(&fr)), launcherStyle, 0, 0)
	}
	fw, fh := int(fr.Right-fr.Left), int(fr.Bottom-fr.Top)
	k := float64(dpi) / 96
	k = min(k, float64(int(wa.Right-wa.Left)-fw)/launcherW, float64(int(wa.Bottom-wa.Top)-fh)/launcherH)
	k = max(k, 0.5)
	w.w, w.h = int(launcherW*k), int(launcherH*k)
	if w.memDC == 0 {
		w.memDC = call(pCreateCompatibleDC, 0)
	}
	bmp, pix := newDIB(w.memDC, w.w, w.h)
	if bmp != 0 {
		prev := call(pSelectObject, w.memDC, bmp)
		if w.bmp != 0 {
			call(pDeleteObject, w.bmp)
		} else {
			w.old = prev
		}
		w.bmp = bmp
		w.ui.Resize(&Canvas{W: w.w, H: w.h, Pix: pix}, k)
	}
	return w.w + fw, w.h + fh
}

func (w *LauncherWindow) close() {
	w.ui.stopCapture()
	w.EndEdit()
	call(pKillTimer, w.hwnd, launcherTimer)
	call(pShowWindow, w.hwnd, SW_HIDE)
	if !regHas(cfgKey, "TrayHint") {
		regSetString(cfgKey, "TrayHint", "1")
		app.balloon("DarkHour Login", "Программа работает в трее. Двойной клик по луне откроет настройки.")
	}
}

func (w *LauncherWindow) frame() {
	if w.hwnd == 0 || app.st != stIdle || call(pIsWindowVisible, w.hwnd) == 0 || call(pIsIconic, w.hwnd) != 0 {
		return
	}
	if !w.active && !w.ui.dirty { // the preview rests in the background
		return
	}
	if w.ui.Frame() {
		call(pInvalidateRect, w.hwnd, 0, 0)
	}
}

// refresh redraws after something changed outside the window.
func (w *LauncherWindow) refresh() {
	if w.hwnd != 0 {
		w.saver = saverEnabled()
		w.ui.Refresh()
	}
}

func modifiers() (m uint32) {
	for _, k := range [][2]uint32{{0x11, 2}, {0x12, 1}, {0x10, 4}, {0x5B, 8}, {0x5C, 8}} {
		if call(pGetKeyState, uintptr(k[0]))&0x8000 != 0 {
			m |= k[1]
		}
	}
	return
}

func launcherProc(hwnd, msg, wp, lp uintptr) uintptr {
	w := &launcher
	if w.ui == nil {
		return call(pDefWindowProcW, hwnd, msg, wp, lp)
	}
	x, y := float64(int16(lp&0xFFFF)), float64(int16(lp>>16&0xFFFF))
	switch uint32(msg) {
	case WM_TIMER:
		w.frame()
		return 0
	case wmRefresh:
		w.autoBusy.Store(false)
		w.refresh()
		return 0
	case WM_ERASEBKGND:
		return 1
	case WM_PAINT:
		var ps paintStruct
		dc := call(pBeginPaint, hwnd, uintptr(unsafe.Pointer(&ps)))
		call(pBitBlt, dc, 0, 0, uintptr(w.w), uintptr(w.h), w.memDC, 0, 0, 0x00CC0020 /*SRCCOPY*/)
		call(pEndPaint, hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case WM_ACTIVATE:
		w.active = wp&0xFFFF != 0
		if !w.active {
			w.ui.stopCapture()
			w.ui.Refresh()
		}
	case WM_MOUSEMOVE:
		if !w.tracking {
			tm := trackMouse{Flags: 2 /*TME_LEAVE*/, Hwnd: hwnd}
			tm.CbSize = uint32(unsafe.Sizeof(tm))
			w.tracking = call(pTrackMouseEvent, uintptr(unsafe.Pointer(&tm))) != 0
		}
		w.ui.MouseMove(x, y)
		return 0
	case WM_MOUSELEAVE:
		w.tracking = false
		w.ui.MouseLeave()
		return 0
	case WM_LBUTTONDOWN, WM_LBUTTONDBLCLK:
		call(pSetCapture, hwnd)
		w.ui.MouseDown(x, y)
		w.frame()
		return 0
	case WM_LBUTTONUP:
		call(pReleaseCapture)
		return 0
	case WM_CAPTURECHG:
		w.ui.MouseUp()
		return 0
	case WM_KEYDOWN, WM_SYSKEYDOWN:
		if w.key(uint32(wp)) {
			return 0
		}
	case WM_SYSCHAR:
		return 0 // no beep for Alt+letter
	case WM_COMMAND:
		if lp != 0 && lp == w.edit {
			switch wp >> 16 & 0xFFFF {
			case 0x0300: // EN_CHANGE
				if w.changed != nil {
					w.changed(w.editValue())
				}
			case 0x0200: // EN_KILLFOCUS
				w.hideEdit()
			}
		}
		return 0
	case WM_CTLCOLOREDIT:
		call(pSetTextColor, wp, colorref(colWhite))
		call(pSetBkColor, wp, colorref(colDeep))
		if w.editBrush != 0 {
			call(pDeleteObject, w.editBrush)
		}
		w.editBrush = call(pCreateSolidBrush, colorref(colDeep))
		return w.editBrush
	case WM_DPICHANGED:
		w.EndEdit()
		r := (*RECT)(unsafe.Add(unsafe.Pointer(nil), lp))
		ow, oh := w.resize(int(wp&0xFFFF), workArea(call(pMonitorFromWindow, hwnd, 2)))
		call(pSetWindowPos, hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(ow), uintptr(oh), 0x4|SWP_NOACTIVATE)
		return 0
	case WM_CLOSE:
		w.close()
		return 0
	}
	return call(pDefWindowProcW, hwnd, msg, wp, lp)
}

func (w *LauncherWindow) key(vk uint32) bool {
	if w.ui.capturing {
		if vk == 0x73 && modifiers() == MOD_ALT { // Alt+F4 always closes
			return false
		}
		w.ui.HotkeyPressed(modifiers(), vk)
		return true
	}
	switch vk {
	case 0x09:
		if modifiers()&4 != 0 {
			w.ui.Key(keyBackTab)
		} else {
			w.ui.Key(keyTab)
		}
	case 0x25, 0x28: // left, down
		w.ui.Key(keyLeft)
	case 0x26, 0x27: // up, right
		w.ui.Key(keyRight)
	case 0x0D, 0x20:
		w.ui.Key(keyEnter)
	case 0x2E:
		w.ui.Key(keyDelete)
	case 0x1B:
		w.close()
	default:
		return false
	}
	return true
}

// filter lets Enter, Esc and Tab leave the text field. true = message eaten.
func (w *LauncherWindow) filter(msg *MSG) bool {
	if w.edit == 0 || msg.Hwnd != w.edit || msg.Message != WM_KEYDOWN {
		return false
	}
	switch msg.WParam {
	case 0x0D, 0x1B:
		w.EndEdit()
	case 0x09:
		w.EndEdit()
		w.key(0x09)
	default:
		return false
	}
	return true
}

func colorref(c RGB) uintptr { return uintptr(c.R) | uintptr(c.G)<<8 | uintptr(c.B)<<16 }

// ---------- text field ----------

func (w *LauncherWindow) editValue() string {
	var buf [256]uint16
	n := call(pGetWindowTextW, w.edit, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf[:n])
}

func (w *LauncherWindow) EditText(r Rect, px int, text string, changed func(string)) {
	if w.edit == 0 {
		w.edit = call(pCreateWindowExW, 0, uintptr(unsafe.Pointer(u16("EDIT"))), 0,
			0x40000000|0x0080 /*WS_CHILD|ES_AUTOHSCROLL*/, 0, 0, 10, 10, w.hwnd, 1, app.inst, 0)
		if w.edit == 0 {
			w.ui.EditEnded()
			return
		}
		call(pSendMessageW, w.edit, 0x00C5 /*EM_LIMITTEXT*/, maxText, 0)
	}
	if w.editFont != 0 {
		call(pDeleteObject, w.editFont)
	}
	w.editFont = call(pCreateFontW, uintptr(-px), 0, 0, 0, 600, 0, 0, 0, 1, 0, 0, 5 /*CLEARTYPE*/, 0,
		uintptr(unsafe.Pointer(u16(uiFont))))
	call(pSendMessageW, w.edit, WM_SETFONT, w.editFont, 0)
	w.changed = nil // not a change made by the user
	call(pSetWindowTextW, w.edit, uintptr(unsafe.Pointer(u16(text))))
	w.changed = changed
	h := min(r.H, float64(px)*1.4)
	call(pSetWindowPos, w.edit, 0, uintptr(r.X), uintptr(r.Y+(r.H-h)/2), uintptr(r.W), uintptr(h), SWP_SHOWWINDOW)
	call(pSetFocus, w.edit)
	call(pSendMessageW, w.edit, 0x00B1 /*EM_SETSEL*/, 0, ^uintptr(0))
}

func (w *LauncherWindow) EndEdit() {
	if w.changed != nil {
		call(pSetFocus, w.hwnd) // ends in EN_KILLFOCUS -> hideEdit
		w.hideEdit()
	}
}

func (w *LauncherWindow) hideEdit() {
	if w.changed == nil {
		return
	}
	w.changed = nil
	call(pShowWindow, w.edit, SW_HIDE)
	w.ui.EditEnded()
}

// ---------- Host ----------

func (w *LauncherWindow) Save() {
	saveSettings()
	sounds.rebuild()
}

func (w *LauncherWindow) Autostart() bool {
	if w.autoBusy.Load() {
		return w.autoWant
	}
	return autostartEnabled()
}

func (w *LauncherWindow) SetAutostart(on bool) {
	if !w.autoBusy.CompareAndSwap(false, true) {
		return
	}
	w.autoWant = on
	go func() { // may wait for UAC
		setAutostart(on, true)
		call(pPostMessageW, w.hwnd, wmRefresh, 0, 0)
	}()
}

func (w *LauncherWindow) Saver() bool { return w.saver }

func (w *LauncherWindow) SetSaver(on bool) {
	toggleSaver(on)
	w.saver = saverEnabled()
}

func (w *LauncherWindow) SaverMinutes() int {
	s, _ := strconv.Atoi(regGetString(desktopKey, "ScreenSaveTimeOut"))
	if s <= 0 {
		s = 600
	}
	if s >= saverNeverSec {
		return saverNever
	}
	return min(max((s+30)/60, 1), 60)
}

func (w *LauncherWindow) SetSaverMinutes(m int) {
	if m >= saverNever {
		setSaverTimeout(saverNeverSec)
		return
	}
	setSaverTimeout(m * 60)
}

func setFlag(name string, on bool) {
	if on {
		regSetString(cfgKey, name, "1")
	} else {
		regDelete(cfgKey, name)
	}
}

func (w *LauncherWindow) Muted() bool      { return regHas(cfgKey, "Muted") }
func (w *LauncherWindow) SetMuted(on bool) { setFlag("Muted", on) }
func (w *LauncherWindow) AutoUpdate() bool { return autoUpdateEnabled() }
func (w *LauncherWindow) ForceCPU() bool   { return regHas(cfgKey, "ForceCPU") }
func (w *LauncherWindow) UserName() string { return windowsUser() }
func (w *LauncherWindow) PlayLogin()       { app.playLogin() }
func (w *LauncherWindow) PlayLock()        { app.playLock() }
func (w *LauncherWindow) SaveWallpaper()   { app.saveWallpaper() }
func (w *LauncherWindow) CheckUpdate()     { app.manualUpdateCheck() }
func (w *LauncherWindow) HotkeyOK() bool   { return app.hotkeyOK }

func (w *LauncherWindow) SetAutoUpdate(on bool) {
	setFlag("NoAutoUpdate", !on)
	if on {
		go checkUpdate(app.hwnd)
	}
}

func (w *LauncherWindow) SetForceCPU(on bool) {
	setFlag("ForceCPU", on)
	app.pickBackend()
}

func (w *LauncherWindow) PlaySaver() {
	cmd := exec.Command(saverPath(), "/s")
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}

func (w *LauncherWindow) CaptureHotkey(on bool) {
	if on {
		call(pUnregisterHotKey, app.hwnd, hotkeyLock)
	} else {
		app.registerHotkey()
	}
}

func (w *LauncherWindow) Profiles() string      { return regGetString(cfgKey, "Profiles") }
func (w *LauncherWindow) SaveProfiles(s string) { regSetString(cfgKey, "Profiles", s) }

type openFileName struct {
	Size                      uint32
	Owner, Instance           uintptr
	Filter, CustomFilter      *uint16
	MaxCustFilter, FilterIdx  uint32
	File                      *uint16
	MaxFile                   uint32
	FileTitle                 *uint16
	MaxFileTitle              uint32
	InitialDir, Title         *uint16
	Flags                     uint32
	FileOffset, FileExtension uint16
	DefExt                    *uint16
	CustData, Hook            uintptr
	TemplateName              *uint16
	Reserved                  uintptr
	Reserved2, FlagsEx        uint32
}

func (w *LauncherWindow) PickFile(title, filter, pattern string) string {
	call(pReleaseCapture)
	var flt []uint16 // pairs separated by NUL, ending with two
	for _, s := range []string{filter, pattern} {
		u, _ := syscall.UTF16FromString(s)
		flt = append(flt, u...)
	}
	flt = append(flt, 0)
	buf := make([]uint16, 4096)
	ofn := openFileName{Owner: w.hwnd, Filter: &flt[0], FilterIdx: 1, File: &buf[0], MaxFile: uint32(len(buf)), Title: u16(title),
		Flags: 0x80000 | 0x1000 | 0x800 | 0x8 | 0x4} // EXPLORER|FILEMUSTEXIST|PATHMUSTEXIST|NOCHANGEDIR|HIDEREADONLY
	ofn.Size = uint32(unsafe.Sizeof(ofn))
	if call(pGetOpenFileNameW, uintptr(unsafe.Pointer(&ofn))) == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

const cfUnicodeText = 13

func (w *LauncherWindow) Copy(text string) bool {
	if call(pOpenClipboard, w.hwnd) == 0 {
		return false
	}
	defer call(pCloseClipboard)
	u, _ := syscall.UTF16FromString(text)
	size := uintptr(len(u) * 2)
	h := call(pGlobalAlloc, 2 /*GMEM_MOVEABLE*/, size)
	if h == 0 {
		return false
	}
	call(pRtlMoveMemory, call(pGlobalLock, h), uintptr(unsafe.Pointer(&u[0])), size)
	call(pGlobalUnlock, h)
	call(pEmptyClipboard)
	if call(pSetClipboardData, cfUnicodeText, h) == 0 {
		call(pGlobalFree, h) // still ours when the clipboard refused it
		return false
	}
	return true
}

func (w *LauncherWindow) Paste() string {
	if call(pOpenClipboard, w.hwnd) == 0 {
		return ""
	}
	defer call(pCloseClipboard)
	h := call(pGetClipboardData, cfUnicodeText)
	if h == 0 {
		return ""
	}
	p := call(pGlobalLock, h)
	if p == 0 {
		return ""
	}
	defer call(pGlobalUnlock, h)
	buf := make([]uint16, min(call(pGlobalSize, h)/2, 1<<16)+1)
	call(pRtlMoveMemory, uintptr(unsafe.Pointer(&buf[0])), p, uintptr(len(buf)-1)*2)
	return syscall.UTF16ToString(buf)
}

func batteryState() power {
	var st struct {
		AC, Flag, Percent, Saver byte
		Life, FullLife           uint32
	}
	if call(pGetSystemPowerStatus, uintptr(unsafe.Pointer(&st))) == 0 || st.Flag == 255 || st.Flag&128 != 0 || st.Percent > 100 {
		return power{}
	}
	return power{percent: int(st.Percent), charging: st.AC == 1 && st.Percent < 100, ok: true}
}
