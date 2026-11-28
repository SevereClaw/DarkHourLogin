package main

// OpenGL 1.1 backend: a transparent (DWM-composited) fullscreen window,
// everything drawn on the GPU. Only plain opengl32.dll entry points are used.

import (
	"math"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	opengl32 = syscall.NewLazyDLL("opengl32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")

	pwglCreateContext    = opengl32.NewProc("wglCreateContext")
	pwglMakeCurrent      = opengl32.NewProc("wglMakeCurrent")
	pwglDeleteContext    = opengl32.NewProc("wglDeleteContext")
	pwglGetProcAddress   = opengl32.NewProc("wglGetProcAddress")
	pglViewport          = opengl32.NewProc("glViewport")
	pglMatrixMode        = opengl32.NewProc("glMatrixMode")
	pglLoadIdentity      = opengl32.NewProc("glLoadIdentity")
	pglOrtho             = opengl32.NewProc("glOrtho")
	pglEnable            = opengl32.NewProc("glEnable")
	pglDisable           = opengl32.NewProc("glDisable")
	pglBlendFunc         = opengl32.NewProc("glBlendFunc")
	pglClearColor        = opengl32.NewProc("glClearColor")
	pglClear             = opengl32.NewProc("glClear")
	pglGenTextures       = opengl32.NewProc("glGenTextures")
	pglDeleteTextures    = opengl32.NewProc("glDeleteTextures")
	pglBindTexture       = opengl32.NewProc("glBindTexture")
	pglTexParameteri     = opengl32.NewProc("glTexParameteri")
	pglTexImage2D        = opengl32.NewProc("glTexImage2D")
	pglCopyTexSubImage2D = opengl32.NewProc("glCopyTexSubImage2D")
	pglEnableClientState = opengl32.NewProc("glEnableClientState")
	pglVertexPointer     = opengl32.NewProc("glVertexPointer")
	pglTexCoordPointer   = opengl32.NewProc("glTexCoordPointer")
	pglColorPointer      = opengl32.NewProc("glColorPointer")
	pglDrawArrays        = opengl32.NewProc("glDrawArrays")
	pglPixelStorei       = opengl32.NewProc("glPixelStorei")
	pglGetIntegerv       = opengl32.NewProc("glGetIntegerv")
	pglGetError          = opengl32.NewProc("glGetError")
	pglFinish            = opengl32.NewProc("glFinish")

	pChoosePixelFormat   = gdi32.NewProc("ChoosePixelFormat")
	pSetPixelFormat      = gdi32.NewProc("SetPixelFormat")
	pDescribePixelFormat = gdi32.NewProc("DescribePixelFormat")
	pSwapBuffers         = gdi32.NewProc("SwapBuffers")
	pCreateRectRgn       = gdi32.NewProc("CreateRectRgn")

	pDwmEnableBlurBehindWindow = dwmapi.NewProc("DwmEnableBlurBehindWindow")
	pDwmIsCompositionEnabled   = dwmapi.NewProc("DwmIsCompositionEnabled")
)

const (
	GL_TEXTURE_2D          = 0x0DE1
	GL_BLEND               = 0x0BE2
	GL_ONE                 = 1
	GL_ONE_MINUS_SRC_ALPHA = 0x0303
	GL_COLOR_BUFFER_BIT    = 0x4000
	GL_TRIANGLES           = 4
	GL_FLOAT               = 0x1406
	GL_VERTEX_ARRAY        = 0x8074
	GL_COLOR_ARRAY         = 0x8076
	GL_TEXTURE_COORD_ARRAY = 0x8078
	GL_PROJECTION          = 0x1701
	GL_MODELVIEW           = 0x1700
	GL_TEXTURE_MIN_FILTER  = 0x2801
	GL_TEXTURE_MAG_FILTER  = 0x2800
	GL_LINEAR              = 0x2601
	GL_TEXTURE_WRAP_S      = 0x2802
	GL_TEXTURE_WRAP_T      = 0x2803
	GL_CLAMP_TO_EDGE       = 0x812F
	GL_RGBA                = 0x1908
	GL_BGRA                = 0x80E1
	GL_UNSIGNED_BYTE       = 0x1401
	GL_UNPACK_ALIGNMENT    = 0x0CF5
	GL_DEPTH_TEST          = 0x0B71
	GL_CULL_FACE           = 0x0B44
	GL_MAX_TEXTURE_SIZE    = 0x0D33

	PFD_DRAW_TO_WINDOW      = 0x4
	PFD_SUPPORT_OPENGL      = 0x20
	PFD_DOUBLEBUFFER        = 0x1
	PFD_SUPPORT_COMPOSITION = 0x8000
)

type PIXELFORMATDESCRIPTOR struct {
	NSize, NVersion                                    uint16
	DwFlags                                            uint32
	IPixelType, CColorBits                             byte
	CRedBits, CRedShift, CGreenBits, CGreenShift       byte
	CBlueBits, CBlueShift, CAlphaBits, CAlphaShift     byte
	CAccumBits, CAccumRed, CAccumGreen, CAccumBlue     byte
	CAccumAlpha, CDepthBits, CStencilBits, CAuxBuffers byte
	ILayerType, BReserved                              byte
	DwLayerMask, DwVisibleMask, DwDamageMask           uint32
}

type DWM_BLURBEHIND struct {
	DwFlags                uint32
	FEnable                int32
	HRgnBlur               uintptr
	FTransitionOnMaximized int32
}

func f32(v float64) uintptr { return uintptr(math.Float32bits(float32(v))) }
func f64(v float64) uintptr { return uintptr(math.Float64bits(v)) }

type glTex struct {
	id   uint32
	w, h int
	flip bool
}

func (t *glTex) Size() (int, int) { return t.w, t.h }

// GLBackend owns the overlay window, its GL context and the screen texture.
type GLBackend struct {
	hwnd, dc, rc uintptr
	x, y, w, h   int
	white        *glTex
	screen       *glTex
	scratch      []Vertex
	maxTex       int
	swapInterval uintptr
	visible      bool
}

func NewGLBackend(inst uintptr) (*GLBackend, bool) {
	if opengl32.Load() != nil || dwmapi.Load() != nil {
		return nil, false
	}
	var comp int32
	call(pDwmIsCompositionEnabled, uintptr(unsafe.Pointer(&comp)))
	if comp == 0 {
		return nil, false
	}
	wc := WNDCLASSEXW{
		Style:         0x20, // CS_OWNDC
		LpfnWndProc:   syscall.NewCallback(overlayProc),
		HInstance:     inst,
		HCursor:       call(pLoadCursorW, 0, 32512),
		LpszClassName: u16("DarkHourLoginGL"),
	}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	call(pRegisterClassExW, uintptr(unsafe.Pointer(&wc)))
	g := &GLBackend{}
	g.hwnd = call(pCreateWindowExW, WS_EX_TOPMOST|WS_EX_TOOLWINDOW,
		uintptr(unsafe.Pointer(u16("DarkHourLoginGL"))), uintptr(unsafe.Pointer(u16(appName))),
		WS_POPUP, 0, 0, 16, 16, 0, 0, inst, 0)
	if g.hwnd == 0 {
		return nil, false
	}
	g.dc = call(pGetDC, g.hwnd)
	pfd := PIXELFORMATDESCRIPTOR{NVersion: 1,
		DwFlags:    PFD_DRAW_TO_WINDOW | PFD_SUPPORT_OPENGL | PFD_DOUBLEBUFFER | PFD_SUPPORT_COMPOSITION,
		CColorBits: 24, CAlphaBits: 8}
	pfd.NSize = uint16(unsafe.Sizeof(pfd))
	pf := call(pChoosePixelFormat, g.dc, uintptr(unsafe.Pointer(&pfd)))
	if pf == 0 {
		g.destroy()
		return nil, false
	}
	var got PIXELFORMATDESCRIPTOR
	call(pDescribePixelFormat, g.dc, pf, unsafe.Sizeof(got), uintptr(unsafe.Pointer(&got)))
	if got.CAlphaBits == 0 || call(pSetPixelFormat, g.dc, pf, uintptr(unsafe.Pointer(&pfd))) == 0 {
		g.destroy()
		return nil, false
	}
	g.rc = call(pwglCreateContext, g.dc)
	if g.rc == 0 || call(pwglMakeCurrent, g.dc, g.rc) == 0 {
		g.destroy()
		return nil, false
	}
	// per-pixel transparency through DWM (the GLFW technique)
	rgn := call(pCreateRectRgn, 0, 0, ^uintptr(0), ^uintptr(0))
	bb := DWM_BLURBEHIND{DwFlags: 1 | 2, FEnable: 1, HRgnBlur: rgn}
	hr := call(pDwmEnableBlurBehindWindow, g.hwnd, uintptr(unsafe.Pointer(&bb)))
	call(pDeleteObject, rgn)
	if int32(hr) < 0 {
		g.destroy()
		return nil, false
	}
	var mt int32
	call(pglGetIntegerv, GL_MAX_TEXTURE_SIZE, uintptr(unsafe.Pointer(&mt)))
	g.maxTex = int(mt)
	if p := call(pwglGetProcAddress, uintptr(unsafe.Pointer(syscall.StringBytePtr("wglSwapIntervalEXT")))); p > 3 {
		g.swapInterval = p
		syscall.SyscallN(p, 1)
	}
	call(pglDisable, GL_DEPTH_TEST)
	call(pglDisable, GL_CULL_FACE)
	call(pglEnable, GL_TEXTURE_2D)
	call(pglEnable, GL_BLEND)
	call(pglBlendFunc, GL_ONE, GL_ONE_MINUS_SRC_ALPHA)
	call(pglPixelStorei, GL_UNPACK_ALIGNMENT, 4)
	call(pglEnableClientState, GL_VERTEX_ARRAY)
	call(pglEnableClientState, GL_COLOR_ARRAY)
	call(pglEnableClientState, GL_TEXTURE_COORD_ARRAY)
	wc1 := NewCanvas(1, 1)
	wc1.Pix[0] = 0xFFFFFFFF
	g.white = g.Upload(wc1).(*glTex)
	call(pglGetError)
	return g, true
}

func (g *GLBackend) destroy() {
	if g.rc != 0 {
		call(pwglMakeCurrent, 0, 0)
		call(pwglDeleteContext, g.rc)
	}
	if g.hwnd != 0 {
		call(pDestroyWindow, g.hwnd)
	}
}

// Prepare sizes the window to the virtual screen. Returns false when the
// screen is too large for a GL texture.
func (g *GLBackend) Prepare() bool {
	x, y, w, h := virtualScreen()
	h++ // one extra row keeps Windows from treating us as exclusive fullscreen
	if g.maxTex > 0 && (w > g.maxTex || h > g.maxTex) {
		return false
	}
	g.x, g.y = x, y
	if w != g.w || h != g.h {
		g.w, g.h = w, h
		if g.screen != nil {
			g.Release(g.screen)
			g.screen = nil
		}
	}
	call(pSetWindowPos, g.hwnd, HWND_TOPMOST, uintptr(x), uintptr(y), uintptr(w), uintptr(h), SWP_NOACTIVATE)
	call(pglViewport, 0, 0, uintptr(w), uintptr(h))
	call(pglMatrixMode, GL_PROJECTION)
	call(pglLoadIdentity)
	call(pglOrtho, f64(0), f64(float64(w)), f64(float64(h)), f64(0), f64(-1), f64(1))
	call(pglMatrixMode, GL_MODELVIEW)
	call(pglLoadIdentity)
	return true
}

func (g *GLBackend) Origin() (int, int) { return g.x, g.y }
func (g *GLBackend) Size() (int, int)   { return g.w, g.h }

func (g *GLBackend) Clear() {
	call(pglClearColor, f32(0), f32(0), f32(0), f32(0))
	call(pglClear, GL_COLOR_BUFFER_BIT)
}

func (g *GLBackend) Upload(c *Canvas) Texture {
	var id uint32
	call(pglGenTextures, 1, uintptr(unsafe.Pointer(&id)))
	call(pglBindTexture, GL_TEXTURE_2D, uintptr(id))
	call(pglTexParameteri, GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_LINEAR)
	call(pglTexParameteri, GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_LINEAR)
	call(pglTexParameteri, GL_TEXTURE_2D, GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE)
	call(pglTexParameteri, GL_TEXTURE_2D, GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE)
	call(pglTexImage2D, GL_TEXTURE_2D, 0, GL_RGBA, uintptr(c.W), uintptr(c.H), 0, GL_BGRA, GL_UNSIGNED_BYTE,
		uintptr(unsafe.Pointer(&c.Pix[0])))
	runtime.KeepAlive(c)
	return &glTex{id: id, w: c.W, h: c.H}
}

func (g *GLBackend) Release(t Texture) {
	if gt, ok := t.(*glTex); ok && gt.id != 0 {
		call(pglDeleteTextures, 1, uintptr(unsafe.Pointer(&gt.id)))
		gt.id = 0
	}
}

func (g *GLBackend) CopyScreen() Texture {
	if g.screen == nil {
		var id uint32
		call(pglGenTextures, 1, uintptr(unsafe.Pointer(&id)))
		call(pglBindTexture, GL_TEXTURE_2D, uintptr(id))
		call(pglTexParameteri, GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_LINEAR)
		call(pglTexParameteri, GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_LINEAR)
		call(pglTexParameteri, GL_TEXTURE_2D, GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE)
		call(pglTexParameteri, GL_TEXTURE_2D, GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE)
		call(pglTexImage2D, GL_TEXTURE_2D, 0, GL_RGBA, uintptr(g.w), uintptr(g.h), 0, GL_BGRA, GL_UNSIGNED_BYTE, 0)
		g.screen = &glTex{id: id, w: g.w, h: g.h, flip: true}
	}
	call(pglBindTexture, GL_TEXTURE_2D, uintptr(g.screen.id))
	call(pglCopyTexSubImage2D, GL_TEXTURE_2D, 0, 0, 0, 0, 0, uintptr(g.w), uintptr(g.h))
	return g.screen
}

func (g *GLBackend) Draw(t Texture, vs []Vertex) {
	if len(vs) == 0 {
		return
	}
	gt, _ := t.(*glTex)
	if gt == nil || gt.id == 0 {
		gt = g.white
	}
	if gt.flip {
		g.scratch = append(g.scratch[:0], vs...)
		for i := range g.scratch {
			g.scratch[i].V = 1 - g.scratch[i].V
		}
		vs = g.scratch
	}
	call(pglBindTexture, GL_TEXTURE_2D, uintptr(gt.id))
	call(pglVertexPointer, 2, GL_FLOAT, 32, uintptr(unsafe.Pointer(&vs[0].X)))
	call(pglTexCoordPointer, 2, GL_FLOAT, 32, uintptr(unsafe.Pointer(&vs[0].U)))
	call(pglColorPointer, 4, GL_FLOAT, 32, uintptr(unsafe.Pointer(&vs[0].R)))
	call(pglDrawArrays, GL_TRIANGLES, 0, uintptr(len(vs)))
	runtime.KeepAlive(vs)
}

func (g *GLBackend) Present() {
	call(pSwapBuffers, g.dc)
}

func (g *GLBackend) Show() {
	if !g.visible {
		call(pSetWindowPos, g.hwnd, HWND_TOPMOST, uintptr(g.x), uintptr(g.y), uintptr(g.w), uintptr(g.h), SWP_SHOWWINDOW)
		call(pSetForegroundWindow, g.hwnd)
		g.visible = true
	}
}

func (g *GLBackend) Hide() {
	if g.visible {
		// leave a transparent frame so the next show doesn't flash old content
		g.Clear()
		g.Present()
		call(pShowWindow, g.hwnd, SW_HIDE)
		g.visible = false
	}
	if g.screen != nil {
		g.Release(g.screen)
		g.screen = nil
	}
}

func (g *GLBackend) Throttle() bool { return g.swapInterval == 0 }
