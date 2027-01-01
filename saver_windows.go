package main

// Animated lock screen. The Windows lock screen itself can only show a
// picture, so the animation runs as a password-protected screen saver:
// Windows starts it after idle time and on Ctrl+Alt+L, it plays a living P3
// night sky, and when the user touches a key or the mouse Windows asks for
// the password (then the login shatter plays as usual).
// The same exe works as the saver: a copy named DarkHourLogin.scr.

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"
)

var (
	pSystemParametersInfoW = user32.NewProc("SystemParametersInfoW")
	pSendMessageW          = user32.NewProc("SendMessageW")
	pGetDesktopWindow      = user32.NewProc("GetDesktopWindow")
	pShowCursor            = user32.NewProc("ShowCursor")
)

const (
	desktopKey    = `Control Panel\Desktop`
	WM_SYSCOMMAND = 0x0112
	WM_MOUSEMOVE  = 0x0200
	SC_SCREENSAVE = 0xF140
)

// saverNeverSec stands for "never start after idle": 9999 minutes (a week),
// the most the Windows dialog accepts. A zero timeout or an inactive saver
// could also stop Ctrl+Alt+L from starting it.
const saverNeverSec = 9999 * 60

var saverValues = []string{"SCRNSAVE.EXE", "ScreenSaveActive", "ScreenSaverIsSecure", "ScreenSaveTimeOut"}

func isSaverExe() bool {
	exe, _ := os.Executable()
	return strings.EqualFold(filepath.Ext(exe), ".scr")
}

func saverPath() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = filepath.Join(os.Getenv("USERPROFILE"), "AppData", "Local")
	}
	return filepath.Join(base, appName, appName+".scr")
}

// saverEnabled: we installed the saver and it is still the one Windows uses.
func saverEnabled() bool {
	return regHas(cfgKey, "Saver") && strings.EqualFold(regGetString(desktopKey, "SCRNSAVE.EXE"), saverPath())
}

func copySaver() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dst := saverPath()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	src, err := os.Open(exe)
	if err != nil {
		return err
	}
	defer src.Close()
	tmp := dst + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, src)
	f.Close()
	if err == nil {
		os.Remove(dst) // fails while the saver runs: then try next start
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func applySaverSettings() {
	// Windows keeps the timeout in memory, a registry write alone is not seen
	if s, _ := strconv.Atoi(regGetString(desktopKey, "ScreenSaveTimeOut")); s > 0 {
		call(pSystemParametersInfoW, 0x000F /*SPI_SETSCREENSAVETIMEOUT*/, uintptr(s), 0, 2 /*SPIF_SENDCHANGE*/)
	}
	call(pSystemParametersInfoW, 0x0011 /*SPI_SETSCREENSAVEACTIVE*/, 1, 0, 2 /*SPIF_SENDCHANGE*/)
}

func enableSaver() bool {
	if err := copySaver(); err != nil {
		return false
	}
	if !regHas(cfgKey, "Saver") { // remember what the user had
		for _, n := range saverValues {
			if regHas(desktopKey, n) {
				regSetString(cfgKey, "Prev_"+n, regGetString(desktopKey, n))
			} else {
				regDelete(cfgKey, "Prev_"+n)
			}
		}
	}
	regSetString(desktopKey, "SCRNSAVE.EXE", saverPath())
	regSetString(desktopKey, "ScreenSaveActive", "1")
	regSetString(desktopKey, "ScreenSaverIsSecure", "1")
	if to := regGetString(desktopKey, "ScreenSaveTimeOut"); to == "" || to == "0" {
		regSetString(desktopKey, "ScreenSaveTimeOut", "600") // 10 min
	}
	regSetString(cfgKey, "Saver", version)
	applySaverSettings()
	return true
}

func toggleSaver(on bool) {
	if !on {
		disableSaver()
	} else if !enableSaver() {
		msgBox("Не удалось установить анимированный экран блокировки.", MB_ICONERROR)
	}
}

func setSaverTimeout(sec int) {
	regSetString(desktopKey, "ScreenSaveTimeOut", strconv.Itoa(sec))
	call(pSystemParametersInfoW, 0x000F /*SPI_SETSCREENSAVETIMEOUT*/, uintptr(sec), 0, 2 /*SPIF_SENDCHANGE*/)
}

func disableSaver() {
	if regHas(cfgKey, "Saver") && strings.EqualFold(regGetString(desktopKey, "SCRNSAVE.EXE"), saverPath()) {
		for _, n := range saverValues {
			if regHas(cfgKey, "Prev_"+n) {
				regSetString(desktopKey, n, regGetString(cfgKey, "Prev_"+n))
			} else {
				regDelete(desktopKey, n)
			}
			regDelete(cfgKey, "Prev_"+n)
		}
		applySaverSettings()
	}
	regDelete(cfgKey, "Saver")
	os.Remove(saverPath())
}

// configureSaver runs in the background on every start: install on first
// run, refresh the .scr copy after updates.
func configureSaver() {
	switch {
	case !regHas(cfgKey, "SaverConfigured"):
		regSetString(cfgKey, "SaverConfigured", "1")
		enableSaver()
	case regHas(cfgKey, "Saver"):
		if !saverEnabled() {
			regDelete(cfgKey, "Saver") // the user picked another saver in Windows
			return
		}
		if _, err := os.Stat(saverPath()); err != nil || regGetString(cfgKey, "Saver") != version {
			if copySaver() == nil {
				regSetString(cfgKey, "Saver", version)
			}
		}
	}
}

func saverRunning() bool {
	var on int32
	call(pSystemParametersInfoW, 0x0072 /*SPI_GETSCREENSAVERRUNNING*/, 0, uintptr(unsafe.Pointer(&on)), 0)
	return on != 0
}

// lockNow locks the PC: through the animated saver when it is on (Windows
// asks for the password when it ends), otherwise directly.
func lockNow() bool {
	if !saverEnabled() {
		return call(pLockWorkStation) != 0
	}
	call(pSendMessageW, call(pGetDesktopWindow), WM_SYSCOMMAND, SC_SCREENSAVE, 0)
	go func() {
		// never leave the PC unlocked if the saver didn't start (policy etc.)
		time.Sleep(1500 * time.Millisecond)
		if !saverRunning() {
			call(pLockWorkStation)
		}
	}()
	return true
}

// ---------- saver process ----------

var saverMouse struct {
	set  bool
	x, y int16
}

// saverInput: true when this input should end the saver.
func saverInput(msg, lp uintptr) bool {
	if uint32(msg) != WM_MOUSEMOVE {
		return true
	}
	x, y := int16(lp&0xFFFF), int16(lp>>16&0xFFFF)
	if !saverMouse.set {
		saverMouse.set, saverMouse.x, saverMouse.y = true, x, y
		return false
	}
	dx, dy := int(x)-int(saverMouse.x), int(y)-int(saverMouse.y)
	return dx*dx+dy*dy > 12*12
}

// saverMain handles the standard screen saver command line:
// /s run, /p <hwnd> preview (not supported), /c settings.
func saverMain() {
	arg := ""
	if len(os.Args) > 1 {
		arg = strings.ToLower(strings.TrimLeft(os.Args[1], "/-"))
	}
	switch {
	case strings.HasPrefix(arg, "s"):
		runSaver()
	case strings.HasPrefix(arg, "p"):
		// no preview in the little monitor of the settings dialog
	default:
		if !openRunning() {
			msgBox("Анимированный экран блокировки DarkHour Login.\n\nЗапусти DarkHourLogin.exe, чтобы его настроить.", MB_ICONINFO)
		}
	}
}

func runSaver() {
	setDPIAware()
	app.saver = true
	loadSettings()
	app.inst = call(pGetModuleHandleW, 0)
	app.tr = newGDIText()
	registerClass(overlayClass, newOverlayProc())
	app.soft = &SoftBackend{}
	app.soft.hwnd = call(pCreateWindowExW, WS_EX_LAYERED|WS_EX_TOPMOST|WS_EX_TOOLWINDOW,
		uintptr(unsafe.Pointer(u16(overlayClass))), uintptr(unsafe.Pointer(u16(appName))),
		WS_POPUP, 0, 0, 1, 1, 0, 0, app.inst, 0)
	app.pickBackend()
	if !app.prepare() {
		return
	}
	call(pShowCursor, 0)
	app.begin(NewIdleScene(app.be, app.tr, app.info(), time.Now), func() { call(pPostQuitMessage, 0) }, nil)
	messageLoop()
}
