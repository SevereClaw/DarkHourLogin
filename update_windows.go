package main

// Auto-update from GitHub Releases: check on start and every 6 hours,
// download DarkHourLogin.exe, swap it in while idle and restart.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	releasesAPI = "https://api.github.com/repos/SevereClaw/DarkHourLogin/releases/latest"
	wmUpdate    = WM_APP + 3 // wParam: 1 = update ready, 0 = check result (no update)
)

var (
	pCloseHandle = kernel32.NewProc("CloseHandle")
	mutexHandle  uintptr
)

type updater struct {
	pending  bool   // downloaded, waiting for idle
	newTag   string // tag of the downloaded build
	checking bool
	manual   bool
	lastErr  string
}

var upd updater

func parseVer(s string) []int {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	var out []int
	for _, p := range strings.Split(s, ".") {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil
		}
		out = append(out, n)
	}
	return out
}

func newer(remote, local string) bool {
	r, l := parseVer(remote), parseVer(local)
	if r == nil || l == nil {
		return false
	}
	for i := 0; i < max(len(r), len(l)); i++ {
		var a, b int
		if i < len(r) {
			a = r[i]
		}
		if i < len(l) {
			b = l[i]
		}
		if a != b {
			return a > b
		}
	}
	return false
}

func autoUpdateEnabled() bool { return !regHas(cfgKey, "NoAutoUpdate") }

// startUpdateLoop runs checks in the background (network off the UI thread).
func startUpdateLoop(hwnd uintptr) {
	go func() {
		time.Sleep(20 * time.Second)
		for {
			if autoUpdateEnabled() {
				checkUpdate(hwnd)
			}
			time.Sleep(6 * time.Hour)
		}
	}()
}

func checkUpdate(hwnd uintptr) {
	if upd.checking || upd.pending {
		if upd.pending {
			call(pPostMessageW, hwnd, wmUpdate, 1, 0)
		}
		return
	}
	upd.checking = true
	defer func() { upd.checking = false }()
	tag, url, err := latestRelease()
	if err != nil {
		upd.lastErr = err.Error()
		call(pPostMessageW, hwnd, wmUpdate, 0, 0)
		return
	}
	upd.lastErr = ""
	if version == "dev" || !newer(tag, version) || url == "" {
		call(pPostMessageW, hwnd, wmUpdate, 0, 0)
		return
	}
	if err := download(url); err != nil {
		upd.lastErr = err.Error()
		call(pPostMessageW, hwnd, wmUpdate, 0, 0)
		return
	}
	upd.newTag = tag
	upd.pending = true
	call(pPostMessageW, hwnd, wmUpdate, 1, 0)
}

var httpClient = &http.Client{Timeout: 2 * time.Minute}

func latestRelease() (tag, url string, err error) {
	req, _ := http.NewRequest("GET", releasesAPI, nil)
	req.Header.Set("User-Agent", "DarkHourLogin/"+version)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", "", fmt.Errorf("GitHub: HTTP %d", resp.StatusCode)
	}
	var rel struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return "", "", err
	}
	for _, a := range rel.Assets {
		if strings.EqualFold(a.Name, "DarkHourLogin.exe") {
			return rel.Tag, a.URL, nil
		}
	}
	return rel.Tag, "", nil
}

func exePaths() (exe, newPath, oldPath string) {
	exe, _ = os.Executable()
	return exe, exe + ".new", exe + ".old"
}

func download(url string) error {
	_, np, _ := exePaths()
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "DarkHourLogin/"+version)
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("download: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	if len(data) < 500<<10 || data[0] != 'M' || data[1] != 'Z' {
		return fmt.Errorf("download: not a valid exe")
	}
	return os.WriteFile(np, data, 0o755)
}

// applyUpdate swaps the exe and restarts. Must run on the UI thread when idle.
func applyUpdate() bool {
	exe, np, op := exePaths()
	os.Remove(op)
	if err := os.Rename(exe, op); err != nil {
		upd.lastErr = err.Error()
		return false
	}
	if err := os.Rename(np, exe); err != nil {
		os.Rename(op, exe)
		upd.lastErr = err.Error()
		return false
	}
	// let the new instance take the single-instance mutex
	if mutexHandle != 0 {
		call(pCloseHandle, mutexHandle)
		mutexHandle = 0
	}
	cmd := exec.Command(exe, "--updated="+upd.newTag)
	if err := cmd.Start(); err != nil {
		// roll back
		os.Rename(exe, np)
		os.Rename(op, exe)
		upd.lastErr = err.Error()
		return false
	}
	return true
}

func cleanupOldExe() {
	_, np, op := exePaths()
	for i := 0; i < 10; i++ { // old process may still be exiting
		if err := os.Remove(op); err == nil || os.IsNotExist(err) {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if !upd.pending {
		os.Remove(np)
	}
}

// balloon shows a tray notification.
func (a *App) balloon(title, text string) {
	nid := a.nid
	nid.UFlags = 0x10 // NIF_INFO
	t, _ := syscall.UTF16FromString(title)
	m, _ := syscall.UTF16FromString(text)
	copy(nid.SzInfoTitle[:len(nid.SzInfoTitle)-1], t)
	copy(nid.SzInfo[:len(nid.SzInfo)-1], m)
	nid.DwInfoFlags = 1 // NIIF_INFO
	call(pShellNotifyIconW, NIM_MODIFY, uintptr(unsafe.Pointer(&nid)))
}

// onUpdateMsg handles results posted by the background checker.
func (a *App) onUpdateMsg(ready bool) {
	manual := upd.manual
	upd.manual = false
	if !ready {
		if manual {
			if upd.lastErr != "" {
				a.balloon("DarkHour Login", "Не удалось проверить обновления: "+upd.lastErr)
			} else {
				a.balloon("DarkHour Login", "У тебя последняя версия ("+version+").")
			}
		}
		return
	}
	a.tryApplyUpdate()
}

func (a *App) manualUpdateCheck() {
	upd.manual = true
	go checkUpdate(a.hwnd)
}

func (a *App) tryApplyUpdate() {
	if !upd.pending || a.st != stIdle {
		return // retried from finish()
	}
	if applyUpdate() {
		call(pShellNotifyIconW, NIM_DELETE, uintptr(unsafe.Pointer(&a.nid)))
		call(pPostQuitMessage, 0)
		return
	}
	upd.pending = false
	a.balloon("DarkHour Login", "Не удалось установить обновление: "+upd.lastErr)
}
