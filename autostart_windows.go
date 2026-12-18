package main

// Autostart via a Task Scheduler "at log on" task. Unlike HKCU\...\Run,
// which Explorer only processes after the shell is up (and throttles), a
// logon task starts the moment the user signs in, while Windows still shows
// "Welcome". The program then waits on a cover frame until the desktop is
// actually visible and plays the entry animation right on time.
// If the task can't be created, the Run key is used as a fallback.

import (
	"encoding/xml"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

var (
	pShellExecuteExW     = shell32.NewProc("ShellExecuteExW")
	pWaitForSingleObject = kernel32.NewProc("WaitForSingleObject")
	pGetExitCodeProcess  = kernel32.NewProc("GetExitCodeProcess")
	pOpenInputDesktop    = user32.NewProc("OpenInputDesktop")
	pCloseDesktop        = user32.NewProc("CloseDesktop")
	pGetUserObjectInfoW  = user32.NewProc("GetUserObjectInformationW")
	pSetTimer            = user32.NewProc("SetTimer")
	pKillTimer           = user32.NewProc("KillTimer")
)

const (
	WM_TIMER     = 0x0113
	bootTimer    = 7
	bootMaxWait  = 60 * time.Second // give up waiting for the desktop
	shellMaxWait = 6 * time.Second  // after the switch, wait for the taskbar
)

type shellExecuteInfo struct {
	CbSize       uint32
	FMask        uint32
	Hwnd         uintptr
	LpVerb       *uint16
	LpFile       *uint16
	LpParameters *uint16
	LpDirectory  *uint16
	NShow        int32
	HInstApp     uintptr
	LpIDList     uintptr
	LpClass      *uint16
	HkeyClass    uintptr
	DwHotKey     uint32
	HIcon        uintptr
	HProcess     uintptr
}

func schtasksPath() string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "System32", "schtasks.exe")
}

// taskName is per user: task names in the root folder are machine-wide.
func taskName() string {
	name := os.Getenv("USERNAME")
	if u, err := user.Current(); err == nil {
		name = u.Username[strings.LastIndex(u.Username, `\`)+1:]
	}
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	return appName + " (" + name + ")"
}

func xmlEsc(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func taskXML(exe string) string {
	uid := os.Getenv("USERDOMAIN") + `\` + os.Getenv("USERNAME")
	if u, err := user.Current(); err == nil && u.Uid != "" {
		uid = u.Uid // SID: survives account renames
	}
	uid = xmlEsc(uid)
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Description>DarkHour Login: анимация входа сразу после входа в Windows.</Description></RegistrationInfo>
  <Triggers>
    <LogonTrigger><Enabled>true</Enabled><UserId>` + uid + `</UserId></LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author"><UserId>` + uid + `</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>false</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings><StopOnIdleEnd>false</StopOnIdleEnd><RestartOnIdle>false</RestartOnIdle></IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>4</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec><Command>` + xmlEsc(exe) + `</Command><Arguments>--boot</Arguments></Exec>
  </Actions>
</Task>
`
}

// runSchtasks runs schtasks silently; with elevate it asks UAC (used only
// when the user explicitly turns autostart on, never at sign-in).
func runSchtasks(elevate bool, args ...string) bool {
	if !elevate {
		cmd := exec.Command(schtasksPath(), args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
		return cmd.Run() == nil
	}
	var params []string
	for _, a := range args {
		params = append(params, syscall.EscapeArg(a))
	}
	sei := shellExecuteInfo{
		FMask:        0x40 | 0x400, // SEE_MASK_NOCLOSEPROCESS | SEE_MASK_FLAG_NO_UI
		LpVerb:       u16("runas"),
		LpFile:       u16(schtasksPath()),
		LpParameters: u16(strings.Join(params, " ")),
		NShow:        0, // SW_HIDE
	}
	sei.CbSize = uint32(unsafe.Sizeof(sei))
	if call(pShellExecuteExW, uintptr(unsafe.Pointer(&sei))) == 0 || sei.HProcess == 0 {
		return false // declined UAC
	}
	defer call(pCloseHandle, sei.HProcess)
	call(pWaitForSingleObject, sei.HProcess, 60000)
	var code uint32 = 1
	call(pGetExitCodeProcess, sei.HProcess, uintptr(unsafe.Pointer(&code)))
	return code == 0
}

func installTask(exe string, elevate bool) bool {
	f, err := os.CreateTemp("", "darkhour-*.xml")
	if err != nil {
		return false
	}
	path := f.Name()
	defer os.Remove(path)
	u := utf16.Encode([]rune(taskXML(exe)))
	buf := make([]byte, 2, 2+len(u)*2)
	buf[0], buf[1] = 0xFF, 0xFE // UTF-16 LE BOM
	for _, c := range u {
		buf = append(buf, byte(c), byte(c>>8))
	}
	_, err = f.Write(buf)
	f.Close()
	if err != nil {
		return false
	}
	args := []string{"/Create", "/TN", taskName(), "/XML", path, "/F"}
	if runSchtasks(false, args...) {
		return true
	}
	return elevate && runSchtasks(true, args...)
}

func deleteTask(elevate bool) {
	args := []string{"/Delete", "/TN", taskName(), "/F"}
	if !runSchtasks(false, args...) && elevate {
		runSchtasks(true, args...)
	}
}

func autostartEnabled() bool { return regHas(cfgKey, "Task") || regHas(runKey, appName) }

// setAutostart turns autostart on or off. elevate allows a UAC prompt if the
// logon task needs admin rights to be created or removed.
func setAutostart(on, elevate bool) {
	exe, _ := os.Executable()
	if !on {
		if regHas(cfgKey, "Task") {
			deleteTask(elevate)
			regDelete(cfgKey, "Task")
		}
		regDelete(runKey, appName)
		tuneStartupDelay(false)
		return
	}
	if installTask(exe, elevate) {
		regSetString(cfgKey, "Task", exe)
		regDelete(runKey, appName) // one launcher only
		tuneStartupDelay(false)    // the Run-key workaround is not needed any more
		return
	}
	regDelete(cfgKey, "Task")
	regSetString(runKey, appName, "\""+exe+"\" --boot")
	tuneStartupDelay(true)
}

func regGetString(sub, name string) string {
	k, ok := regOpen(sub)
	if !ok {
		return ""
	}
	defer call(pRegCloseKey, k)
	var typ, size uint32
	if call(pRegQueryValueExW, k, uintptr(unsafe.Pointer(u16(name))), 0, uintptr(unsafe.Pointer(&typ)), 0, uintptr(unsafe.Pointer(&size))) != 0 || size < 2 {
		return ""
	}
	buf := make([]uint16, size/2)
	call(pRegQueryValueExW, k, uintptr(unsafe.Pointer(u16(name))), 0, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	return syscall.UTF16ToString(buf)
}

// configureAutostart runs in the background after start-up, so it never
// delays the animation. A UAC prompt is allowed only on a manual launch.
func configureAutostart(boot bool) {
	for i := 0; i < 150 && app.st == stPlaying; i++ {
		time.Sleep(200 * time.Millisecond)
	}
	exe, _ := os.Executable()
	switch {
	case !regHas(cfgKey, "Configured"):
		setAutostart(true, !boot)
		regSetString(cfgKey, "Configured", "1")
		regSetString(cfgKey, "TaskTried", "1")
	case regHas(cfgKey, "Task"):
		if !strings.EqualFold(regGetString(cfgKey, "Task"), exe) {
			setAutostart(true, false) // exe was moved
		}
	case regHas(runKey, appName):
		// older versions used the Run key: move to the logon task once
		elevate := !boot && !regHas(cfgKey, "TaskTried")
		if elevate {
			regSetString(cfgKey, "TaskTried", "1")
		}
		setAutostart(true, elevate)
	}
}

// ---------- waiting for the desktop at sign-in ----------

// desktopVisible reports whether the user's own desktop is on screen.
// While Windows shows "Welcome" or the lock screen, the input desktop is the
// secure Winlogon desktop and OpenInputDesktop fails for us.
func desktopVisible() bool {
	h := call(pOpenInputDesktop, 0, 0, 0x0001 /*DESKTOP_READOBJECTS*/)
	if h == 0 {
		return false
	}
	defer call(pCloseDesktop, h)
	var buf [64]uint16
	var need uint32
	if call(pGetUserObjectInfoW, h, 2 /*UOI_NAME*/, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2), uintptr(unsafe.Pointer(&need))) == 0 {
		return true
	}
	return strings.EqualFold(syscall.UTF16ToString(buf[:]), "Default")
}

var boot struct {
	waiting bool
	since   time.Time
	shown   time.Time // when the desktop became visible
}

// startBootWait covers the screen and polls until the desktop shows up.
func (a *App) startBootWait() {
	a.coverForLock()
	if a.st != stHold {
		a.playLogin()
		return
	}
	a.locked = true // keep the cover: no safety timeout
	boot.waiting, boot.since = true, time.Now()
	call(pSetTimer, a.hwnd, bootTimer, 50, 0)
}

func (a *App) bootTick() {
	if !boot.waiting {
		call(pKillTimer, a.hwnd, bootTimer)
		return
	}
	if boot.shown.IsZero() {
		if !desktopVisible() && time.Since(boot.since) < bootMaxWait {
			return
		}
		boot.shown = time.Now()
	}
	// the screen is ours now; give Explorer a moment to draw the taskbar
	// and wallpaper so the shatter reveals a ready desktop
	if call(pFindWindowW, uintptr(unsafe.Pointer(u16("Shell_TrayWnd"))), 0) == 0 && time.Since(boot.shown) < shellMaxWait {
		return
	}
	a.endBootWait()
}

func (a *App) endBootWait() {
	if !boot.waiting {
		return
	}
	boot.waiting = false
	call(pKillTimer, a.hwnd, bootTimer)
	a.locked = false
	a.playLogin()
}
