package main

import (
	"strconv"
	"syscall"
	"unsafe"
)

// gdiText renders anti-aliased glyph masks with GDI.
type gdiText struct{ cache map[string]*Mask }

func newGDIText() *gdiText { return &gdiText{cache: map[string]*Mask{}} }

const (
	sceneFont = "Segoe UI Black"
	uiFont    = "Segoe UI Semibold" // upright text in the launcher
)

func (g *gdiText) Mask(s string, px int, italic bool) *Mask {
	key := s + "|" + strconv.Itoa(px) + "|" + strconv.FormatBool(italic)
	if m, ok := g.cache[key]; ok {
		return m
	}
	if px < 4 {
		px = 4
	}
	it, weight, face := uintptr(0), uintptr(600), uiFont
	if italic {
		it, weight, face = 1, 900, sceneFont
	}
	dc := call(pCreateCompatibleDC, 0)
	defer call(pDeleteDC, dc)
	font := call(pCreateFontW, uintptr(-px), 0, 0, 0, weight, it, 0, 0,
		1 /*DEFAULT_CHARSET*/, 0, 0, 4 /*ANTIALIASED_QUALITY*/, 0, uintptr(unsafe.Pointer(u16(face))))
	defer call(pDeleteObject, font)
	oldFont := call(pSelectObject, dc, font)
	defer call(pSelectObject, dc, oldFont)

	str, _ := syscall.UTF16FromString(s)
	n := uintptr(len(str) - 1)
	var sz SIZE
	call(pGetTextExtentPoint32W, dc, uintptr(unsafe.Pointer(&str[0])), n, uintptr(unsafe.Pointer(&sz)))
	pad := 2
	w := int(sz.CX) + px/2 + pad*2
	h := int(sz.CY) + pad*2
	bmp, pix := newDIB(dc, w, h)
	m := &Mask{W: w, H: h, TW: int(sz.CX), Pad: pad, A: make([]uint8, w*h)}
	if bmp == 0 {
		g.cache[key] = m
		return m
	}
	defer call(pDeleteObject, bmp)
	clear(pix)
	oldBmp := call(pSelectObject, dc, bmp)
	call(pSetBkMode, dc, 1 /*TRANSPARENT*/)
	call(pSetTextColor, dc, 0x00FFFFFF)
	call(pTextOutW, dc, uintptr(pad), uintptr(pad), uintptr(unsafe.Pointer(&str[0])), n)
	call(pGdiFlush)
	for i, p := range pix {
		m.A[i] = uint8(p >> 8)
	}
	call(pSelectObject, dc, oldBmp)
	g.cache[key] = m
	return m
}
