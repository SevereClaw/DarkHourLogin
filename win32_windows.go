package main

import (
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	wtsapi32 = syscall.NewLazyDLL("wtsapi32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")
	winmm    = syscall.NewLazyDLL("winmm.dll")

	pRegisterClassExW          = user32.NewProc("RegisterClassExW")
	pCreateWindowExW           = user32.NewProc("CreateWindowExW")
	pDefWindowProcW            = user32.NewProc("DefWindowProcW")
	pGetMessageW               = user32.NewProc("GetMessageW")
	pPeekMessageW              = user32.NewProc("PeekMessageW")
	pTranslateMessage          = user32.NewProc("TranslateMessage")
	pDispatchMessageW          = user32.NewProc("DispatchMessageW")
	pPostQuitMessage           = user32.NewProc("PostQuitMessage")
	pPostMessageW              = user32.NewProc("PostMessageW")
	pShowWindow                = user32.NewProc("ShowWindow")
	pSetWindowPos              = user32.NewProc("SetWindowPos")
	pUpdateLayeredWindow       = user32.NewProc("UpdateLayeredWindow")
	pGetDC                     = user32.NewProc("GetDC")
	pReleaseDC                 = user32.NewProc("ReleaseDC")
	pGetSystemMetrics          = user32.NewProc("GetSystemMetrics")
	pRegisterHotKey            = user32.NewProc("RegisterHotKey")
	pLockWorkStation           = user32.NewProc("LockWorkStation")
	pSetForegroundWindow       = user32.NewProc("SetForegroundWindow")
	pLoadCursorW               = user32.NewProc("LoadCursorW")
	pCreatePopupMenu           = user32.NewProc("CreatePopupMenu")
	pAppendMenuW               = user32.NewProc("AppendMenuW")
	pTrackPopupMenu            = user32.NewProc("TrackPopupMenu")
	pDestroyMenu               = user32.NewProc("DestroyMenu")
	pGetCursorPos              = user32.NewProc("GetCursorPos")
	pMessageBoxW               = user32.NewProc("MessageBoxW")
	pSetProcessDPIAware        = user32.NewProc("SetProcessDPIAware")
	pSetProcessDpiAwarenessCtx = user32.NewProc("SetProcessDpiAwarenessContext")
	pFindWindowW               = user32.NewProc("FindWindowW")
	pRegisterWindowMessageW    = user32.NewProc("RegisterWindowMessageW")
	pCreateIconIndirect        = user32.NewProc("CreateIconIndirect")
	pDestroyWindow             = user32.NewProc("DestroyWindow")

	pCreateCompatibleDC    = gdi32.NewProc("CreateCompatibleDC")
	pCreateDIBSection      = gdi32.NewProc("CreateDIBSection")
	pSelectObject          = gdi32.NewProc("SelectObject")
	pDeleteObject          = gdi32.NewProc("DeleteObject")
	pDeleteDC              = gdi32.NewProc("DeleteDC")
	pCreateFontW           = gdi32.NewProc("CreateFontW")
	pSetTextColor          = gdi32.NewProc("SetTextColor")
	pSetBkMode             = gdi32.NewProc("SetBkMode")
	pTextOutW              = gdi32.NewProc("TextOutW")
	pGetTextExtentPoint32W = gdi32.NewProc("GetTextExtentPoint32W")
	pCreateBitmap          = gdi32.NewProc("CreateBitmap")
	pGdiFlush              = gdi32.NewProc("GdiFlush")

	pCreateMutexW     = kernel32.NewProc("CreateMutexW")
	pGetModuleHandleW = kernel32.NewProc("GetModuleHandleW")
	pDeleteFileW      = kernel32.NewProc("DeleteFileW")

	pShellNotifyIconW = shell32.NewProc("Shell_NotifyIconW")
	pShellExecuteW    = shell32.NewProc("ShellExecuteW")

	pWTSRegisterSessionNotification = wtsapi32.NewProc("WTSRegisterSessionNotification")

	pRegCreateKeyExW  = advapi32.NewProc("RegCreateKeyExW")
	pRegSetValueExW   = advapi32.NewProc("RegSetValueExW")
	pRegQueryValueExW = advapi32.NewProc("RegQueryValueExW")
	pRegDeleteValueW  = advapi32.NewProc("RegDeleteValueW")
	pRegCloseKey      = advapi32.NewProc("RegCloseKey")

	pTimeBeginPeriod = winmm.NewProc("timeBeginPeriod")
	pPlaySoundW      = winmm.NewProc("PlaySoundW")
)

const (
	WS_POPUP             = 0x80000000
	WS_OVERLAPPED        = 0x00000000
	WS_EX_LAYERED        = 0x00080000
	WS_EX_TOPMOST        = 0x00000008
	WS_EX_TOOLWINDOW     = 0x00000080
	WM_DESTROY           = 0x0002
	WM_CLOSE             = 0x0010
	WM_NULL              = 0x0000
	WM_QUIT              = 0x0012
	WM_KEYDOWN           = 0x0100
	WM_SYSKEYDOWN        = 0x0104
	WM_COMMAND           = 0x0111
	WM_LBUTTONDOWN       = 0x0201
	WM_RBUTTONDOWN       = 0x0204
	WM_RBUTTONUP         = 0x0205
	WM_LBUTTONDBLCLK     = 0x0203
	WM_CONTEXTMENU       = 0x007B
	WM_HOTKEY            = 0x0312
	WM_WTSSESSION_CHANGE = 0x02B1
	WM_APP               = 0x8000
	WTS_SESSION_LOCK     = 7
	WTS_SESSION_UNLOCK   = 8
	PM_REMOVE            = 1
	SW_HIDE              = 0
	SW_SHOWNA            = 8
	SWP_NOACTIVATE       = 0x0010
	SWP_SHOWWINDOW       = 0x0040
	HWND_TOPMOST         = ^uintptr(0) // -1
	ULW_ALPHA            = 2
	AC_SRC_OVER          = 0
	AC_SRC_ALPHA         = 1
	MF_STRING            = 0
	MF_SEPARATOR         = 0x800
	MF_CHECKED           = 0x8
	TPM_RETURNCMD        = 0x100
	TPM_RIGHTBUTTON      = 0x2
	NIM_ADD              = 0
	NIM_MODIFY           = 1
	NIM_DELETE           = 2
	NIF_MESSAGE          = 1
	NIF_ICON             = 2
	NIF_TIP              = 4
	MOD_ALT              = 1
	MOD_CONTROL          = 2
	MOD_NOREPEAT         = 0x4000
	HKEY_CURRENT_USER    = 0x80000001
	KEY_ALL              = 0x0001 | 0x0002 // query | set
	REG_SZ               = 1
	REG_DWORD            = 4
	MB_ICONINFO          = 0x40
	MB_ICONERROR         = 0x10
)

type POINT struct{ X, Y int32 }
type SIZE struct{ CX, CY int32 }

type MSG struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
	Private uint32
}

type WNDCLASSEXW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type BITMAPINFOHEADER struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type BITMAPINFO struct {
	Header BITMAPINFOHEADER
	Colors [1]uint32
}

type BLENDFUNCTION struct {
	BlendOp, BlendFlags, SourceConstantAlpha, AlphaFormat byte
}

type NOTIFYICONDATAW struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         [16]byte
	HBalloonIcon     uintptr
}

type ICONINFO struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

// call keeps pointer arguments converted in its argument list alive and
// heap-allocated for the duration of the call, like LazyProc.Call.
//
//go:uintptrescapes
func call(p *syscall.LazyProc, a ...uintptr) uintptr {
	r, _, _ := p.Call(a...)
	return r
}

func u16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

// newDIB creates a top-down 32-bit DIB section and returns the bitmap and
// a slice aliasing its pixels.
func newDIB(dc uintptr, w, h int) (uintptr, []uint32) {
	bi := BITMAPINFO{Header: BITMAPINFOHEADER{
		BiSize: uint32(unsafe.Sizeof(BITMAPINFOHEADER{})), BiWidth: int32(w), BiHeight: -int32(h),
		BiPlanes: 1, BiBitCount: 32,
	}}
	var bits unsafe.Pointer
	bmp := call(pCreateDIBSection, dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		return 0, nil
	}
	return bmp, unsafe.Slice((*uint32)(bits), w*h)
}
