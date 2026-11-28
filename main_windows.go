package main

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

const (
	appName       = "DarkHourLogin"
	mainClass     = "DarkHourLoginMain"
	overlayClass  = "DarkHourLoginOverlay"
	runKey        = `Software\Microsoft\Windows\CurrentVersion\Run`
	cfgKey        = `Software\DarkHourLogin`
	wmTray        = WM_APP + 1
	wmDemo        = WM_APP + 2
	hotkeyLock    = 1
	cmdDemoLogin  = 1
	cmdDemoLock   = 2
	cmdWallpaper  = 3
	cmdAutostart  = 4
	cmdExit       = 5
	frameInterval = time.Second / 60
)

func init() { runtime.LockOSThread() }

type state int

const (
	stIdle state = iota
	stPlaying
	stHold // opaque cover shown while Windows is locked
)

// ---------- overlay window ----------

type Overlay struct {
	hwnd       uintptr
	x, y, w, h int
	memDC, bmp uintptr
	oldBmp     uintptr
	canvas     *Canvas
	visible    bool
}

func (o *Overlay) ensure() {
	x := int(int32(call(pGetSystemMetrics, 76)))
	y := int(int32(call(pGetSystemMetrics, 77)))
	w := int(call(pGetSystemMetrics, 78))
	h := int(call(pGetSystemMetrics, 79))
	if w <= 0 || h <= 0 {
		x, y = 0, 0
		w, h = int(call(pGetSystemMetrics, 0)), int(call(pGetSystemMetrics, 1))
	}
	if o.canvas != nil && w == o.w && h == o.h {
		o.x, o.y = x, y
		return
	}
	o.free()
	o.x, o.y, o.w, o.h = x, y, w, h
	screen := call(pGetDC, 0)
	o.memDC = call(pCreateCompatibleDC, screen)
	call(pReleaseDC, 0, screen)
	bmp, pix := newDIB(o.memDC, w, h)
	if bmp == 0 {
		// out of memory for a full virtual screen; fall back to primary monitor
		o.x, o.y = 0, 0
		o.w, o.h = int(call(pGetSystemMetrics, 0)), int(call(pGetSystemMetrics, 1))
		bmp, pix = newDIB(o.memDC, o.w, o.h)
	}
	o.bmp = bmp
	o.oldBmp = call(pSelectObject, o.memDC, bmp)
	o.canvas = &Canvas{W: o.w, H: o.h, Pix: pix}
}

func (o *Overlay) free() {
	if o.memDC != 0 {
		call(pSelectObject, o.memDC, o.oldBmp)
		call(pDeleteObject, o.bmp)
		call(pDeleteDC, o.memDC)
	}
	o.memDC, o.bmp, o.canvas = 0, 0, nil
}

func (o *Overlay) layout() Rect {
	pw, ph := float64(call(pGetSystemMetrics, 0)), float64(call(pGetSystemMetrics, 1))
	return Rect{float64(-o.x), float64(-o.y), pw, ph}
}

func (o *Overlay) present() {
	if o.canvas == nil {
		return
	}
	screen := call(pGetDC, 0)
	dst := POINT{int32(o.x), int32(o.y)}
	sz := SIZE{int32(o.w), int32(o.h)}
	src := POINT{}
	bf := BLENDFUNCTION{AC_SRC_OVER, 0, 255, AC_SRC_ALPHA}
	call(pUpdateLayeredWindow, o.hwnd, screen, uintptr(unsafe.Pointer(&dst)), uintptr(unsafe.Pointer(&sz)),
		o.memDC, uintptr(unsafe.Pointer(&src)), 0, uintptr(unsafe.Pointer(&bf)), ULW_ALPHA)
	call(pReleaseDC, 0, screen)
}

func (o *Overlay) show() {
	call(pSetWindowPos, o.hwnd, HWND_TOPMOST, uintptr(o.x), uintptr(o.y), uintptr(o.w), uintptr(o.h), SWP_SHOWWINDOW)
	call(pSetForegroundWindow, o.hwnd)
	o.visible = true
}

func (o *Overlay) hide() {
	call(pShowWindow, o.hwnd, SW_HIDE)
	o.visible = false
	o.free() // release ~W*H*4 bytes while idle
}

// ---------- app ----------

type App struct {
	inst       uintptr
	hwnd       uintptr
	ov         Overlay
	tr         *gdiText
	st         state
	scene      Scene
	start      time.Time
	onDone     func()
	locked     bool
	holdSince  time.Time
	nid        NOTIFYICONDATAW
	taskbarMsg uint32
}

var app App

func (a *App) info() Info {
	user := os.Getenv("USERNAME")
	return Info{Now: time.Now(), User: user, Layout: a.ov.layout()}
}

func (a *App) begin(sc Scene, onDone func()) {
	a.scene, a.onDone, a.st, a.start = sc, onDone, stPlaying, time.Now()
	sc.Render(a.ov.canvas, 0)
	a.ov.present()
	if !a.ov.visible {
		a.ov.show()
	}
}

func (a *App) playLogin() {
	a.ov.ensure()
	a.begin(NewLoginScene(a.ov.w, a.ov.h, a.info(), a.tr), a.finish)
}

func (a *App) playLock() {
	if a.st != stIdle {
		return
	}
	a.ov.ensure()
	a.begin(NewLockScene(a.ov.w, a.ov.h, a.info(), a.tr), func() {
		a.st, a.holdSince, a.scene = stHold, time.Now(), nil
		if call(pLockWorkStation) == 0 {
			a.finish()
		}
	})
}

// coverForLock puts an opaque sky over the desktop so it is already in
// place (behind the secure desktop) when the user unlocks.
func (a *App) coverForLock() {
	if a.st == stHold {
		return
	}
	a.ov.ensure()
	NewLoginScene(a.ov.w, a.ov.h, a.info(), a.tr).Render(a.ov.canvas, 0)
	a.ov.present()
	if !a.ov.visible {
		a.ov.show()
	}
	a.st, a.scene, a.onDone, a.holdSince = stHold, nil, nil, time.Now()
}

func (a *App) finish() {
	a.st, a.scene, a.onDone = stIdle, nil, nil
	a.ov.hide()
}

func (a *App) skip() {
	switch a.st {
	case stPlaying:
		if cb := a.onDone; cb != nil {
			a.onDone = nil
			cb()
		} else {
			a.finish()
		}
	case stHold:
		if !a.locked {
			a.finish()
		}
	}
}

func (a *App) tick() {
	switch a.st {
	case stPlaying:
		done := a.scene.Render(a.ov.canvas, time.Since(a.start).Seconds())
		a.ov.present()
		if done {
			if cb := a.onDone; cb != nil {
				a.onDone = nil
				cb()
			} else {
				a.finish()
			}
		}
	case stHold:
		// safety: never keep the screen covered if Windows did not lock
		if !a.locked && time.Since(a.holdSince) > 4*time.Second {
			a.finish()
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// ---------- tray ----------

func makeIcon() uintptr {
	const n = 32
	dc := call(pCreateCompatibleDC, 0)
	defer call(pDeleteDC, dc)
	bmp, pix := newDIB(dc, n, n)
	if bmp == 0 {
		return 0
	}
	c := &Canvas{W: n, H: n, Pix: pix}
	clear(pix)
	c.FillSolid([]Vec{{4, 2}, {30, 2}, {28, 30}, {2, 30}}, RGB{10, 40, 120}, 1)
	drawMoon(c, 16, 15, 9, 0.62, 1, false)
	c.FillSolid([]Vec{{3, 26}, {29, 26}, {28.5, 29}, {2.5, 29}}, colCyan, 1)
	mask := call(pCreateBitmap, n, n, 1, 1, 0)
	ii := ICONINFO{FIcon: 1, HbmMask: mask, HbmColor: bmp}
	icon := call(pCreateIconIndirect, uintptr(unsafe.Pointer(&ii)))
	call(pDeleteObject, mask)
	call(pDeleteObject, bmp)
	return icon
}

func (a *App) addTray() {
	a.nid = NOTIFYICONDATAW{HWnd: a.hwnd, UID: 1, UFlags: NIF_MESSAGE | NIF_ICON | NIF_TIP, UCallbackMessage: wmTray}
	a.nid.CbSize = uint32(unsafe.Sizeof(a.nid))
	a.nid.HIcon = makeIcon()
	tip, _ := syscall.UTF16FromString("DarkHour Login — Ctrl+Alt+L: блокировка")
	copy(a.nid.SzTip[:len(a.nid.SzTip)-1], tip)
	call(pShellNotifyIconW, NIM_ADD, uintptr(unsafe.Pointer(&a.nid)))
}

func (a *App) showMenu() {
	m := call(pCreatePopupMenu)
	defer call(pDestroyMenu, m)
	add := func(flags, id uintptr, text string) {
		call(pAppendMenuW, m, flags, id, uintptr(unsafe.Pointer(u16(text))))
	}
	add(MF_STRING, cmdDemoLogin, "Показать анимацию входа")
	add(MF_STRING, cmdDemoLock, "Заблокировать с анимацией\tCtrl+Alt+L")
	add(MF_SEPARATOR, 0, "")
	add(MF_STRING, cmdWallpaper, "Сделать обои для экрана блокировки…")
	auto := uintptr(MF_STRING)
	if autostartEnabled() {
		auto |= MF_CHECKED
	}
	add(auto, cmdAutostart, "Запускать вместе с Windows")
	add(MF_SEPARATOR, 0, "")
	add(MF_STRING, cmdExit, "Выход")
	var pt POINT
	call(pGetCursorPos, uintptr(unsafe.Pointer(&pt)))
	call(pSetForegroundWindow, a.hwnd)
	cmd := call(pTrackPopupMenu, m, TPM_RETURNCMD|TPM_RIGHTBUTTON, uintptr(pt.X), uintptr(pt.Y), 0, a.hwnd, 0)
	call(pPostMessageW, a.hwnd, WM_NULL, 0, 0)
	switch cmd {
	case cmdDemoLogin:
		a.playLogin()
	case cmdDemoLock:
		a.playLock()
	case cmdWallpaper:
		a.saveWallpaper()
	case cmdAutostart:
		setAutostart(!autostartEnabled())
	case cmdExit:
		call(pShellNotifyIconW, NIM_DELETE, uintptr(unsafe.Pointer(&a.nid)))
		call(pPostQuitMessage, 0)
	}
}

func msgBox(text string, flags uintptr) {
	call(pMessageBoxW, 0, uintptr(unsafe.Pointer(u16(text))), uintptr(unsafe.Pointer(u16("DarkHour Login"))), flags)
}

func (a *App) saveWallpaper() {
	w, h := int(call(pGetSystemMetrics, 0)), int(call(pGetSystemMetrics, 1))
	info := Info{Now: time.Now(), Layout: Rect{0, 0, float64(w), float64(h)}}
	bd := NewBackdrop(w, h, info.Layout, info.Now)
	c := NewCanvas(w, h)
	bd.Draw(c, 1.0)
	u := float64(h) / 100
	ghost := a.tr.Mask("MEMENTO MORI", int(26*u), true)
	c.Text(ghost, float64(w)*0.95-float64(ghost.TW), 30*u, colCyan, 0.05)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i, p := range c.Pix {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = uint8(p>>16), uint8(p>>8), uint8(p), 255
	}
	dir := filepath.Join(os.Getenv("USERPROFILE"), "Pictures")
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		exe, _ := os.Executable()
		dir = filepath.Dir(exe)
	}
	path := filepath.Join(dir, "DarkHourLockScreen.png")
	f, err := os.Create(path)
	if err == nil {
		err = png.Encode(f, img)
		f.Close()
	}
	if err != nil {
		msgBox("Не удалось сохранить обои: "+err.Error(), MB_ICONERROR)
		return
	}
	call(pShellExecuteW, 0, uintptr(unsafe.Pointer(u16("open"))), uintptr(unsafe.Pointer(u16("ms-settings:lockscreen"))), 0, 0, 1)
	msgBox("Обои сохранены:\n"+path+"\n\nВ открывшихся настройках: «Персонализация экрана блокировки» → «Фото» → «Обзор фотографий» и выбери этот файл.\n(Фаза луны на обоях — сегодняшняя.)", MB_ICONINFO)
}

// ---------- registry ----------

func regOpen(sub string) (uintptr, bool) {
	var k uintptr
	r := call(pRegCreateKeyExW, HKEY_CURRENT_USER, uintptr(unsafe.Pointer(u16(sub))), 0, 0, 0, KEY_ALL, 0, uintptr(unsafe.Pointer(&k)), 0)
	return k, r == 0
}

func regHas(sub, name string) bool {
	k, ok := regOpen(sub)
	if !ok {
		return false
	}
	defer call(pRegCloseKey, k)
	var typ, size uint32
	return call(pRegQueryValueExW, k, uintptr(unsafe.Pointer(u16(name))), 0, uintptr(unsafe.Pointer(&typ)), 0, uintptr(unsafe.Pointer(&size))) == 0
}

func regSetString(sub, name, val string) {
	k, ok := regOpen(sub)
	if !ok {
		return
	}
	defer call(pRegCloseKey, k)
	data, _ := syscall.UTF16FromString(val)
	call(pRegSetValueExW, k, uintptr(unsafe.Pointer(u16(name))), 0, REG_SZ, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2))
}

func regDelete(sub, name string) {
	k, ok := regOpen(sub)
	if !ok {
		return
	}
	defer call(pRegCloseKey, k)
	call(pRegDeleteValueW, k, uintptr(unsafe.Pointer(u16(name))))
}

func autostartEnabled() bool { return regHas(runKey, appName) }

func setAutostart(on bool) {
	if on {
		exe, _ := os.Executable()
		regSetString(runKey, appName, fmt.Sprintf("\"%s\" --boot", exe))
	} else {
		regDelete(runKey, appName)
	}
}

// ---------- window procs ----------

func mainProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch uint32(msg) {
	case WM_WTSSESSION_CHANGE:
		switch wp {
		case WTS_SESSION_LOCK:
			app.locked = true
			app.coverForLock()
		case WTS_SESSION_UNLOCK:
			app.locked = false
			app.playLogin()
		}
		return 0
	case WM_HOTKEY:
		if wp == hotkeyLock {
			app.playLock()
		}
		return 0
	case wmTray:
		switch uint32(lp) & 0xFFFF {
		case WM_RBUTTONUP, WM_CONTEXTMENU:
			app.showMenu()
		case WM_LBUTTONDBLCLK:
			app.playLogin()
		}
		return 0
	case wmDemo:
		app.playLogin()
		return 0
	case WM_DESTROY:
		call(pShellNotifyIconW, NIM_DELETE, uintptr(unsafe.Pointer(&app.nid)))
		call(pPostQuitMessage, 0)
		return 0
	}
	if app.taskbarMsg != 0 && uint32(msg) == app.taskbarMsg {
		call(pShellNotifyIconW, NIM_ADD, uintptr(unsafe.Pointer(&app.nid)))
		return 0
	}
	return call(pDefWindowProcW, hwnd, msg, wp, lp)
}

func overlayProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch uint32(msg) {
	case WM_KEYDOWN, WM_SYSKEYDOWN, WM_LBUTTONDOWN, WM_RBUTTONDOWN:
		app.skip()
		return 0
	case WM_CLOSE:
		app.skip()
		return 0
	}
	return call(pDefWindowProcW, hwnd, msg, wp, lp)
}

func registerClass(name string, proc uintptr) {
	wc := WNDCLASSEXW{
		LpfnWndProc:   proc,
		HInstance:     app.inst,
		HCursor:       call(pLoadCursorW, 0, 32512 /*IDC_ARROW*/),
		LpszClassName: u16(name),
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	call(pRegisterClassExW, uintptr(unsafe.Pointer(&wc)))
}

func main() {
	boot := false
	for _, a := range os.Args[1:] {
		switch a {
		case "--boot":
			boot = true
		case "--uninstall":
			setAutostart(false)
			regDelete(cfgKey, "Configured")
			msgBox("Автозапуск DarkHour Login удалён.", MB_ICONINFO)
			return
		}
	}

	_, _, err := pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(u16("Local\\DarkHourLogin_Mutex"))))
	if err == syscall.Errno(183) { // ERROR_ALREADY_EXISTS
		if h := call(pFindWindowW, uintptr(unsafe.Pointer(u16(mainClass))), 0); h != 0 {
			call(pPostMessageW, h, wmDemo, 0, 0)
		}
		return
	}

	if pSetProcessDpiAwarenessCtx.Find() == nil {
		call(pSetProcessDpiAwarenessCtx, ^uintptr(3)) // PER_MONITOR_AWARE_V2 (-4)
	} else {
		call(pSetProcessDPIAware)
	}
	call(pTimeBeginPeriod, 1)

	app.inst = call(pGetModuleHandleW, 0)
	app.tr = newGDIText()
	registerClass(mainClass, syscall.NewCallback(mainProc))
	registerClass(overlayClass, syscall.NewCallback(overlayProc))

	app.hwnd = call(pCreateWindowExW, 0, uintptr(unsafe.Pointer(u16(mainClass))), uintptr(unsafe.Pointer(u16(appName))),
		WS_OVERLAPPED, 0, 0, 0, 0, 0, 0, app.inst, 0)
	app.ov.hwnd = call(pCreateWindowExW, WS_EX_LAYERED|WS_EX_TOPMOST|WS_EX_TOOLWINDOW,
		uintptr(unsafe.Pointer(u16(overlayClass))), uintptr(unsafe.Pointer(u16(appName))),
		WS_POPUP, 0, 0, 1, 1, 0, 0, app.inst, 0)
	if app.hwnd == 0 || app.ov.hwnd == 0 {
		msgBox("Не удалось создать окно.", MB_ICONERROR)
		return
	}

	app.taskbarMsg = uint32(call(pRegisterWindowMessageW, uintptr(unsafe.Pointer(u16("TaskbarCreated")))))
	call(pWTSRegisterSessionNotification, app.hwnd, 0)
	if call(pRegisterHotKey, app.hwnd, hotkeyLock, MOD_CONTROL|MOD_ALT|MOD_NOREPEAT, 'L') == 0 {
		// hotkey taken by another app; tray menu still works
	}
	app.addTray()

	if !regHas(cfgKey, "Configured") {
		setAutostart(true)
		regSetString(cfgKey, "Configured", "1")
	} else if autostartEnabled() {
		setAutostart(true) // refresh path if the exe was moved
	}

	// on Windows sign-in (autostart) and on manual launch: play the entry
	app.playLogin()
	_ = boot

	var msg MSG
	for {
		if app.st != stIdle {
			frameStart := time.Now()
			for call(pPeekMessageW, uintptr(unsafe.Pointer(&msg)), 0, 0, 0, PM_REMOVE) != 0 {
				if msg.Message == WM_QUIT {
					return
				}
				call(pTranslateMessage, uintptr(unsafe.Pointer(&msg)))
				call(pDispatchMessageW, uintptr(unsafe.Pointer(&msg)))
			}
			app.tick()
			if d := frameInterval - time.Since(frameStart); d > 0 && app.st == stPlaying {
				time.Sleep(d)
			}
			continue
		}
		r := int32(call(pGetMessageW, uintptr(unsafe.Pointer(&msg)), 0, 0, 0))
		if r <= 0 {
			return
		}
		call(pTranslateMessage, uintptr(unsafe.Pointer(&msg)))
		call(pDispatchMessageW, uintptr(unsafe.Pointer(&msg)))
	}
}
