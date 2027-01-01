package main

import (
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	appName       = "DarkHourLogin"
	mainClass     = "DarkHourLoginMain"
	overlayClass  = "DarkHourLoginOverlay"
	runKey        = `Software\Microsoft\Windows\CurrentVersion\Run`
	serializeKey  = `Software\Microsoft\Windows\CurrentVersion\Explorer\Serialize`
	cfgKey        = `Software\DarkHourLogin`
	wmTray        = WM_APP + 1
	wmOpen        = WM_APP + 2 // a second start of the exe: show the launcher
	wmConfigured  = WM_APP + 5 // first-run setup finished
	hotkeyLock    = 1
	cmdDemoLogin  = 1
	cmdDemoLock   = 2
	cmdWallpaper  = 3
	cmdAutostart  = 4
	cmdExit       = 5
	cmdSound      = 6
	cmdCPU        = 7
	cmdCheckUpd   = 8
	cmdAutoUpd    = 9
	cmdSaver      = 10
	cmdSettings   = 11
	frameInterval = time.Second / 60
)

func init() { runtime.LockOSThread() }

type state int

const (
	stIdle state = iota
	stPlaying
	stHold // opaque cover shown while Windows is locked
)

// ---------- backends ----------

type Backend interface {
	Renderer
	Prepare() bool
	Origin() (int, int)
	Present()
	Show()
	Hide()
	Throttle() bool
}

func virtualScreen() (x, y, w, h int) {
	x = int(int32(call(pGetSystemMetrics, 76)))
	y = int(int32(call(pGetSystemMetrics, 77)))
	w = int(call(pGetSystemMetrics, 78))
	h = int(call(pGetSystemMetrics, 79))
	if w <= 0 || h <= 0 {
		x, y = 0, 0
		w, h = int(call(pGetSystemMetrics, 0)), int(call(pGetSystemMetrics, 1))
	}
	return
}

// SoftBackend: CPU renderer into a per-pixel-alpha layered window (fallback).
type SoftBackend struct {
	hwnd       uintptr
	x, y, w, h int
	memDC, bmp uintptr
	oldBmp     uintptr
	r          *SoftRenderer
	visible    bool
}

func (o *SoftBackend) Prepare() bool {
	x, y, w, h := virtualScreen()
	o.x, o.y = x, y
	if o.r != nil && w == o.w && h == o.h {
		return true
	}
	o.free()
	o.w, o.h = w, h
	screen := call(pGetDC, 0)
	o.memDC = call(pCreateCompatibleDC, screen)
	call(pReleaseDC, 0, screen)
	bmp, pix := newDIB(o.memDC, w, h)
	if bmp == 0 {
		o.x, o.y = 0, 0
		o.w, o.h = int(call(pGetSystemMetrics, 0)), int(call(pGetSystemMetrics, 1))
		bmp, pix = newDIB(o.memDC, o.w, o.h)
		if bmp == 0 {
			return false
		}
	}
	o.bmp = bmp
	o.oldBmp = call(pSelectObject, o.memDC, bmp)
	o.r = NewSoftRenderer(&Canvas{W: o.w, H: o.h, Pix: pix})
	return true
}

func (o *SoftBackend) free() {
	if o.memDC != 0 {
		call(pSelectObject, o.memDC, o.oldBmp)
		call(pDeleteObject, o.bmp)
		call(pDeleteDC, o.memDC)
	}
	o.memDC, o.bmp, o.r = 0, 0, nil
}

func (o *SoftBackend) Origin() (int, int)         { return o.x, o.y }
func (o *SoftBackend) Size() (int, int)           { return o.w, o.h }
func (o *SoftBackend) Clear()                     { o.r.Clear() }
func (o *SoftBackend) Draw(t Texture, v []Vertex) { o.r.Draw(t, v) }
func (o *SoftBackend) Upload(c *Canvas) Texture   { return o.r.Upload(c) }
func (o *SoftBackend) Release(t Texture)          {}
func (o *SoftBackend) CopyScreen() Texture        { return o.r.CopyScreen() }
func (o *SoftBackend) Throttle() bool             { return true }

func (o *SoftBackend) Present() {
	if o.r == nil {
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

func (o *SoftBackend) Show() {
	if !o.visible {
		call(pSetWindowPos, o.hwnd, HWND_TOPMOST, uintptr(o.x), uintptr(o.y), uintptr(o.w), uintptr(o.h), SWP_SHOWWINDOW)
		call(pSetForegroundWindow, o.hwnd)
		o.visible = true
	}
}

func (o *SoftBackend) Hide() {
	call(pShowWindow, o.hwnd, SW_HIDE)
	o.visible = false
	o.free()
}

// ---------- app ----------

type App struct {
	inst       uintptr
	hwnd       uintptr
	be         Backend
	gl         *GLBackend
	soft       *SoftBackend
	tr         *gdiText
	st         state
	scene      Scene
	start      time.Time
	onDone     func()
	locked     bool
	holdSince  time.Time
	nid        NOTIFYICONDATAW
	taskbarMsg uint32
	hotkeyOK   bool
	rate       float64 // animation speed of the current scene
	refocus    bool    // the scene covered the active launcher: give the focus back
	saver      bool    // running as the screen saver (DarkHourLogin.scr /s)
}

var app App

func (a *App) pickBackend() {
	if a.be != nil {
		a.be.Hide()
	}
	a.be = a.soft
	if !regHas(cfgKey, "ForceCPU") {
		if a.gl == nil {
			a.gl, _ = NewGLBackend(a.inst)
		}
		if a.gl != nil {
			a.be = a.gl
		}
	}
}

func (a *App) prepare() bool {
	if a.be.Prepare() {
		return true
	}
	if a.be != Backend(a.soft) { // GL can't handle this screen size
		a.be = a.soft
		return a.be.Prepare()
	}
	return false
}

func (a *App) info() Info {
	ox, oy := a.be.Origin()
	pw, ph := float64(call(pGetSystemMetrics, 0)), float64(call(pGetSystemMetrics, 1))
	return Info{Now: time.Now(), User: displayName(), Layout: Rect{float64(-ox), float64(-oy), pw, ph}}
}

func windowsUser() string { return os.Getenv("USERNAME") }

func displayName() string {
	if n := strings.TrimSpace(cfg.Name); n != "" {
		return n
	}
	return windowsUser()
}

func loadSettings() {
	mediaDir = filepath.Dir(saverPath())
	applySettings(parseSettings(regGetString(cfgKey, "Settings")))
}

func saveSettings() { regSetString(cfgKey, "Settings", cfg.encode()) }

func (a *App) registerHotkey() {
	call(pUnregisterHotKey, a.hwnd, hotkeyLock)
	a.hotkeyOK = cfg.HotKey != 0 &&
		call(pRegisterHotKey, a.hwnd, hotkeyLock, uintptr(cfg.HotMod)|MOD_NOREPEAT, uintptr(cfg.HotKey)) != 0
	a.updateTip()
}

// soundBank keeps the synthesized effects for the current speed and volume.
type soundBank struct {
	sync.Mutex
	speed   int
	volume  int
	lockT   track
	logT    [animRandom]track
	own     [2]string // the user's own lock and login sounds
	lock    []byte
	login   [animRandom][]byte
	playing []byte // PlaySound reads it asynchronously: keep it alive
}

var sounds soundBank

// build prepares the sounds for c; only what changed is made again.
func (b *soundBank) build(c Settings) {
	b.Lock()
	defer b.Unlock()
	if own := [2]string{c.LockSound, c.LoginSound}; b.speed != c.Speed || b.volume != c.Volume || b.own != own {
		if b.speed != c.Speed {
			b.lockT, b.logT = nil, [animRandom]track{}
		}
		b.speed, b.volume, b.own = c.Speed, c.Volume, own
		b.lock, b.login = nil, [animRandom][]byte{}
	}
	volume := float64(c.Volume) / 100
	if b.lock == nil {
		if b.lock = userSound(c.LockSound, volume); b.lock == nil {
			if b.lockT == nil {
				b.lockT = lockTrack(c.speed())
			}
			b.lock = wav(b.lockT, volume)
		}
	}
	for i := range b.login {
		if b.login[i] != nil || c.LoginAnim != i && c.LoginAnim != animRandom {
			continue
		}
		if b.login[i] = userSound(c.LoginSound, volume); b.login[i] == nil {
			if b.logT[i] == nil {
				b.logT[i] = loginTrack(c.speed(), i)
			}
			b.login[i] = wav(b.logT[i], volume)
		}
	}
}

func (b *soundBank) rebuild() { go b.build(cfg) }

func (b *soundBank) forLock() []byte {
	b.build(cfg)
	return b.lock
}

func (b *soundBank) forLogin(anim int) []byte {
	b.build(cfg)
	return b.login[anim]
}

func playSound(b []byte) {
	if len(b) == 0 || cfg.Volume == 0 || regHas(cfgKey, "Muted") {
		return
	}
	call(pPlaySoundW, uintptr(unsafe.Pointer(&b[0])), 0, 0x1|0x2|0x4) // ASYNC|NODEFAULT|MEMORY
	sounds.playing = b
}

func stopSound() { call(pPlaySoundW, 0, 0, 0) }

func (a *App) begin(sc Scene, onDone func(), snd []byte) {
	if a.scene != nil {
		a.scene.Release()
	}
	a.scene, a.onDone, a.st, a.rate = sc, onDone, stPlaying, cfg.speed()
	if a.saver {
		a.rate = 1
	}
	a.refocus = a.refocus || launcher.active
	sc.Render(0)
	a.be.Present()
	a.be.Show()
	playSound(snd)
	a.start = time.Now()
}

func (a *App) playLogin() {
	if !a.prepare() {
		return
	}
	sc := NewLoginScene(a.be, a.tr, a.info())
	a.begin(sc, a.finish, sounds.forLogin(sc.anim))
}

func (a *App) playLock() {
	if a.st != stIdle || !a.prepare() {
		return
	}
	a.begin(NewLockScene(a.be, a.tr, a.info()), func() {
		a.st, a.holdSince = stHold, time.Now()
		if !lockNow() {
			a.finish()
		}
	}, sounds.forLock())
}

// coverForLock puts an opaque sky over the desktop so it is already in
// place (behind the secure desktop) when the user unlocks.
func (a *App) coverForLock() {
	if a.st == stHold || !a.prepare() {
		return
	}
	if a.scene != nil {
		a.scene.Release()
		a.scene = nil
	}
	holdFrame(a.be, a.tr, a.info())
	a.be.Present()
	a.be.Show()
	a.st, a.onDone, a.holdSince = stHold, nil, time.Now()
}

func (a *App) finish() {
	if a.scene != nil {
		a.scene.Release()
	}
	a.st, a.scene, a.onDone = stIdle, nil, nil
	a.be.Hide()
	if a.refocus {
		a.refocus = false
		call(pSetForegroundWindow, launcher.hwnd)
	}
	if upd.pending {
		a.tryApplyUpdate()
	}
}

func (a *App) skip() {
	switch a.st {
	case stPlaying:
		stopSound()
		if cb := a.onDone; cb != nil {
			a.onDone = nil
			cb()
		} else {
			a.finish()
		}
	case stHold:
		if boot.waiting { // a click/key reached us, so the desktop is visible
			boot.waiting, a.locked = false, false
		}
		if !a.locked {
			a.finish()
		}
	}
}

func (a *App) tick() {
	switch a.st {
	case stPlaying:
		frame := time.Now()
		done := a.scene.Render(time.Since(a.start).Seconds() * a.rate)
		a.be.Present()
		if done {
			if cb := a.onDone; cb != nil {
				a.onDone = nil
				cb()
			} else {
				a.finish()
			}
			return
		}
		if a.be.Throttle() {
			iv := time.Second / 60
			if a.be == Backend(a.soft) {
				iv = time.Second / 30
			}
			if d := iv - time.Since(frame); d > 0 {
				time.Sleep(d)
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
	a.setTip()
	call(pShellNotifyIconW, NIM_ADD, uintptr(unsafe.Pointer(&a.nid)))
}

func (a *App) setTip() {
	s := "DarkHour Login"
	if a.hotkeyOK {
		s += " — " + hotkeyName(cfg.HotMod, cfg.HotKey) + ": блокировка"
	}
	tip, _ := syscall.UTF16FromString(s)
	clear(a.nid.SzTip[:])
	copy(a.nid.SzTip[:len(a.nid.SzTip)-1], tip)
}

func (a *App) updateTip() {
	if a.nid.HWnd != 0 {
		a.setTip()
		call(pShellNotifyIconW, NIM_MODIFY, uintptr(unsafe.Pointer(&a.nid)))
	}
}

func (a *App) showMenu() {
	m := call(pCreatePopupMenu)
	defer call(pDestroyMenu, m)
	add := func(flags, id uintptr, text string) {
		call(pAppendMenuW, m, flags, id, uintptr(unsafe.Pointer(u16(text))))
	}
	add(MF_STRING, cmdSettings, "Настройки…")
	add(MF_SEPARATOR, 0, "")
	add(MF_STRING, cmdDemoLogin, "Показать анимацию входа")
	lock := "Заблокировать с анимацией"
	if a.hotkeyOK {
		lock += "\t" + hotkeyName(cfg.HotMod, cfg.HotKey)
	}
	add(MF_STRING, cmdDemoLock, lock)
	add(MF_SEPARATOR, 0, "")
	add(MF_STRING, cmdWallpaper, "Сделать обои для экрана блокировки…")
	auto := uintptr(MF_STRING)
	if autostartEnabled() {
		auto |= MF_CHECKED
	}
	add(auto, cmdAutostart, "Запускать вместе с Windows")
	sv := uintptr(MF_STRING)
	if saverEnabled() {
		sv |= MF_CHECKED
	}
	add(sv, cmdSaver, "Анимированный экран блокировки")
	snd := uintptr(MF_STRING)
	if !regHas(cfgKey, "Muted") {
		snd |= MF_CHECKED
	}
	add(snd, cmdSound, "Звук")
	cpu := uintptr(MF_STRING)
	if regHas(cfgKey, "ForceCPU") {
		cpu |= MF_CHECKED
	}
	add(cpu, cmdCPU, "Режим совместимости (без видеокарты)")
	add(MF_SEPARATOR, 0, "")
	add(MF_STRING|0x1 /*MF_GRAYED*/, 0, "Версия "+version)
	add(MF_STRING, cmdCheckUpd, "Проверить обновления")
	au := uintptr(MF_STRING)
	if autoUpdateEnabled() {
		au |= MF_CHECKED
	}
	add(au, cmdAutoUpd, "Автообновление")
	add(MF_SEPARATOR, 0, "")
	add(MF_STRING, cmdExit, "Выход")
	var pt POINT
	call(pGetCursorPos, uintptr(unsafe.Pointer(&pt)))
	call(pSetForegroundWindow, a.hwnd)
	cmd := call(pTrackPopupMenu, m, TPM_RETURNCMD|TPM_RIGHTBUTTON, uintptr(pt.X), uintptr(pt.Y), 0, a.hwnd, 0)
	call(pPostMessageW, a.hwnd, WM_NULL, 0, 0)
	defer launcher.refresh()
	switch cmd {
	case cmdSettings:
		launcher.open()
	case cmdDemoLogin:
		a.playLogin()
	case cmdDemoLock:
		a.playLock()
	case cmdWallpaper:
		a.saveWallpaper()
	case cmdAutostart:
		launcher.SetAutostart(!launcher.Autostart())
	case cmdSaver:
		toggleSaver(!saverEnabled())
	case cmdCheckUpd:
		a.manualUpdateCheck()
	case cmdAutoUpd:
		launcher.SetAutoUpdate(!autoUpdateEnabled())
	case cmdSound:
		launcher.SetMuted(!launcher.Muted())
	case cmdCPU:
		if a.st == stIdle {
			launcher.SetForceCPU(!launcher.ForceCPU())
			a.playLogin()
		}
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
	refreshPalette(info.Now)
	c := NewBackdrop(w, h, info.Layout, info.Now).bg
	u := float64(h) / 100
	ghost := a.tr.Mask(cfg.ghost(), int(26*u), true)
	c.Text(ghost, float64(w)*0.95-float64(ghost.TW), 30*u, colCyan, 0.05)
	dir := filepath.Join(os.Getenv("USERPROFILE"), "Pictures")
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		exe, _ := os.Executable()
		dir = filepath.Dir(exe)
	}
	path := filepath.Join(dir, "DarkHourLockScreen.png")
	f, err := os.Create(path)
	if err == nil {
		err = png.Encode(f, rgbaOf(c))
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

func regSetDWORD(sub, name string, val uint32) {
	k, ok := regOpen(sub)
	if !ok {
		return
	}
	defer call(pRegCloseKey, k)
	call(pRegSetValueExW, k, uintptr(unsafe.Pointer(u16(name))), 0, REG_DWORD, uintptr(unsafe.Pointer(&val)), 4)
}

func regDelete(sub, name string) {
	k, ok := regOpen(sub)
	if !ok {
		return
	}
	defer call(pRegCloseKey, k)
	call(pRegDeleteValueW, k, uintptr(unsafe.Pointer(u16(name))))
}

// Windows holds back HKCU\...\Run programs for several seconds after the
// desktop appears (and on Windows 11 until the system is "idle"), so the
// login animation started way too late. These per-user Explorer values turn
// that delay off. We only touch values the user had not set themselves and
// remember that, so turning autostart off restores the previous behaviour.
var startupTweaks = []string{"StartupDelayInMSec", "WaitForIdleState"}

func tuneStartupDelay(on bool) {
	for _, name := range startupTweaks {
		flag := "Set" + name
		if on {
			if !regHas(serializeKey, name) {
				regSetDWORD(serializeKey, name, 0)
				regSetString(cfgKey, flag, "1")
			}
		} else if regHas(cfgKey, flag) {
			regDelete(serializeKey, name)
			regDelete(cfgKey, flag)
		}
	}
}

// unblockSelf removes the "downloaded from the internet" mark
// (Zone.Identifier stream) from our exe. With the mark Windows shows
// "Open File - Security Warning: Run?" when autostart launches the program
// at sign-in, and the animation waits until the user clicks it.
func unblockSelf() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	call(pDeleteFileW, uintptr(unsafe.Pointer(u16(exe+":Zone.Identifier"))))
}

// ---------- window procs ----------

func mainProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch uint32(msg) {
	case WM_WTSSESSION_CHANGE:
		switch wp {
		case WTS_SESSION_LOCK:
			boot.waiting = false
			app.locked = true
			if cfg.OnUnlock {
				app.coverForLock()
			} else if app.st != stIdle {
				app.finish()
			}
		case WTS_SESSION_UNLOCK:
			boot.waiting = false
			app.locked = false
			if cfg.OnUnlock {
				app.playLogin()
			} else if app.st != stIdle {
				app.finish()
			}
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
			launcher.open()
		}
		return 0
	case WM_TIMER:
		if wp == bootTimer {
			app.bootTick()
		}
		return 0
	case wmOpen:
		launcher.open()
		return 0
	case wmConfigured:
		launcher.refresh()
		return 0
	case wmUpdate:
		app.onUpdateMsg(wp == 1)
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
	case WM_MOUSEMOVE:
		if app.saver && saverInput(msg, lp) {
			app.skip()
		}
		return 0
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

func setDPIAware() {
	if pSetProcessDpiAwarenessCtx.Find() == nil {
		call(pSetProcessDpiAwarenessCtx, ^uintptr(3)) // PER_MONITOR_AWARE_V2 (-4)
	} else {
		call(pSetProcessDPIAware)
	}
}

func newOverlayProc() uintptr { return syscall.NewCallback(overlayProc) }

// openRunning asks the running program to show its launcher.
func openRunning() bool {
	h := call(pFindWindowW, uintptr(unsafe.Pointer(u16(mainClass))), 0)
	if h == 0 {
		return false
	}
	call(pAllowSetForegroundWindow, uintptr(0xFFFFFFFF) /*ASFW_ANY*/)
	return call(pPostMessageW, h, wmOpen, 0, 0) != 0
}

func main() {
	if isSaverExe() {
		saverMain()
		return
	}
	updatedTo := ""
	isBoot := false
	for _, a := range os.Args[1:] {
		if strings.HasPrefix(a, "--updated=") {
			updatedTo = strings.TrimPrefix(a, "--updated=")
		}
		switch a {
		case "--boot":
			isBoot = true
		case "--uninstall":
			setAutostart(false, true)
			disableSaver()
			regDelete(cfgKey, "Configured")
			msgBox("Автозапуск DarkHour Login удалён.", MB_ICONINFO)
			return
		}
	}

	unblockSelf()

	if updatedTo != "" {
		time.Sleep(1500 * time.Millisecond) // let the old instance release hotkey and tray
	}
	mh, _, err := pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(u16("Local\\DarkHourLogin_Mutex"))))
	mutexHandle = mh
	if err == syscall.Errno(183) { // ERROR_ALREADY_EXISTS
		if isBoot {
			return // already running (e.g. started by both task and Run key)
		}
		openRunning()
		return
	}

	setDPIAware()
	loadSettings()

	app.inst = call(pGetModuleHandleW, 0)
	app.tr = newGDIText()
	registerClass(mainClass, syscall.NewCallback(mainProc))
	registerClass(overlayClass, newOverlayProc())

	app.hwnd = call(pCreateWindowExW, 0, uintptr(unsafe.Pointer(u16(mainClass))), uintptr(unsafe.Pointer(u16(appName))),
		WS_OVERLAPPED, 0, 0, 0, 0, 0, 0, app.inst, 0)
	app.soft = &SoftBackend{}
	app.soft.hwnd = call(pCreateWindowExW, WS_EX_LAYERED|WS_EX_TOPMOST|WS_EX_TOOLWINDOW,
		uintptr(unsafe.Pointer(u16(overlayClass))), uintptr(unsafe.Pointer(u16(appName))),
		WS_POPUP, 0, 0, 1, 1, 0, 0, app.inst, 0)
	if app.hwnd == 0 || app.soft.hwnd == 0 {
		msgBox("Не удалось создать окно.", MB_ICONERROR)
		return
	}

	app.taskbarMsg = uint32(call(pRegisterWindowMessageW, uintptr(unsafe.Pointer(u16("TaskbarCreated")))))
	call(pWTSRegisterSessionNotification, app.hwnd, 0)
	app.registerHotkey()
	app.addTray()
	sounds.build(cfg)
	app.pickBackend()

	go cleanupOldExe()
	used := map[string]bool{cfg.Image: true, cfg.LoginSound: true, cfg.LockSound: true}
	for _, p := range parseProfiles(regGetString(cfgKey, "Profiles")) {
		used[p.Look.Image], used[p.Look.LoginSound], used[p.Look.LockSound] = true, true, true
	}
	pruneMedia(used)
	go func() {
		configureAutostart(isBoot)
		configureSaver()
		call(pPostMessageW, app.hwnd, wmConfigured, 0, 0)
	}()
	startUpdateLoop(app.hwnd)
	if updatedTo != "" {
		app.balloon("DarkHour Login", "Обновлено до "+updatedTo)
	} else if isBoot && !cfg.OnBoot {
		// sit in the tray
	} else if isBoot {
		// Windows sign-in: we start while "Welcome" is still shown, so wait
		// for the desktop under a cover and play the entry right as it appears
		app.startBootWait()
	} else {
		launcher.open()
	}

	messageLoop()
}

func messageLoop() {
	var msg MSG
	for {
		if app.st != stIdle {
			frameStart := time.Now()
			for call(pPeekMessageW, uintptr(unsafe.Pointer(&msg)), 0, 0, 0, PM_REMOVE) != 0 {
				if msg.Message == WM_QUIT {
					return
				}
				if launcher.filter(&msg) {
					continue
				}
				call(pTranslateMessage, uintptr(unsafe.Pointer(&msg)))
				call(pDispatchMessageW, uintptr(unsafe.Pointer(&msg)))
			}
			app.tick()
			iv := frameInterval
			if sc, ok := app.scene.(*IdleScene); ok && app.saver && !sc.flying {
				iv = time.Second / 30 // runs for hours: keep the GPU cool
			}
			if d := iv - time.Since(frameStart); d > 0 && app.st == stPlaying {
				time.Sleep(d)
			}
			continue
		}
		r := int32(call(pGetMessageW, uintptr(unsafe.Pointer(&msg)), 0, 0, 0))
		if r <= 0 {
			return
		}
		if launcher.filter(&msg) {
			continue
		}
		call(pTranslateMessage, uintptr(unsafe.Pointer(&msg)))
		call(pDispatchMessageW, uintptr(unsafe.Pointer(&msg)))
	}
}
