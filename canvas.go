package main

import (
	"math"
	"runtime"
	"sync"
)

// Canvas is a premultiplied BGRA buffer (0xAARRGGBB per uint32), top-down.
type Canvas struct {
	W, H int
	Pix  []uint32
	cov  []float32
}

// Raster draws into a horizontal band [Y0,Y1) of a canvas; one per worker.
type Raster struct {
	c      *Canvas
	Y0, Y1 int
	cov    []float32
}

// Bands splits the canvas into n rasters for parallel drawing.
func (c *Canvas) Bands(n int) []*Raster {
	rs := make([]*Raster, n)
	for i := range rs {
		rs[i] = &Raster{c: c, Y0: c.H * i / n, Y1: c.H * (i + 1) / n}
	}
	return rs
}

func NewCanvas(w, h int) *Canvas { return &Canvas{W: w, H: h, Pix: make([]uint32, w*h)} }

type Vec struct{ X, Y float64 }
type Rect struct{ X, Y, W, H float64 }
type RGB struct{ R, G, B float64 }

func clamp01(x float64) float64 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}

func easeOut(t float64) float64 { t = clamp01(t); u := 1 - t; return 1 - u*u*u }
func easeIn(t float64) float64  { t = clamp01(t); return t * t * t }

func lerp(a, b, t float64) float64 { return a + (b-a)*t }
func lerpRGB(a, b RGB, t float64) RGB {
	return RGB{lerp(a.R, b.R, t), lerp(a.G, b.G, t), lerp(a.B, b.B, t)}
}

// pm packs a straight color with alpha into premultiplied ARGB.
func pm(c RGB, a float64) uint32 {
	if a <= 0 {
		return 0
	}
	if a > 1 {
		a = 1
	}
	A := uint32(a*255 + 0.5)
	ch := func(v float64) uint32 {
		x := uint32(clamp01(v/255)*a*255 + 0.5)
		if x > A {
			x = A
		}
		return x
	}
	return A<<24 | ch(c.R)<<16 | ch(c.G)<<8 | ch(c.B)
}

// over composites premultiplied s over d.
func over(d, s uint32) uint32 {
	sa := s >> 24
	if sa == 255 {
		return s
	}
	if sa == 0 {
		return d
	}
	inv := 255 - sa
	rb := (d & 0x00FF00FF) * inv
	ag := ((d >> 8) & 0x00FF00FF) * inv
	rb = ((rb + 0x00800080 + ((rb >> 8) & 0x00FF00FF)) >> 8) & 0x00FF00FF
	ag = (ag + 0x00800080 + ((ag >> 8) & 0x00FF00FF)) & 0xFF00FF00
	return s + rb + ag
}

// mulA scales a premultiplied pixel by k in [0,1].
func mulA(p uint32, k float64) uint32 {
	if k >= 1 {
		return p
	}
	if k <= 0 {
		return 0
	}
	f := uint32(k * 256)
	rb := ((p & 0x00FF00FF) * f >> 8) & 0x00FF00FF
	ag := (((p >> 8) & 0x00FF00FF) * f) & 0xFF00FF00
	return rb | ag
}

const sinN = 4096

var sinTab [sinN]float32

func init() {
	for i := range sinTab {
		sinTab[i] = float32(math.Sin(float64(i) * 2 * math.Pi / sinN))
	}
}

func fsin(x float64) float64 {
	return float64(sinTab[int(x*(sinN/(2*math.Pi)))&(sinN-1)])
}

// FillPoly rasterizes a polygon with 4x vertical supersampling and exact
// horizontal coverage; shade is called per covered pixel with coverage a.
func (c *Canvas) FillPoly(pts []Vec, shade func(idx, x, y int, a float64)) {
	r := Raster{c: c, Y0: 0, Y1: c.H, cov: c.cov}
	r.FillPoly(pts, shade)
	c.cov = r.cov
}

func (r *Raster) FillPoly(pts []Vec, shade func(idx, x, y int, a float64)) {
	c := r.c
	if len(pts) < 3 {
		return
	}
	minX, maxX, minY, maxY := pts[0].X, pts[0].X, pts[0].Y, pts[0].Y
	for _, p := range pts[1:] {
		minX = math.Min(minX, p.X)
		maxX = math.Max(maxX, p.X)
		minY = math.Min(minY, p.Y)
		maxY = math.Max(maxY, p.Y)
	}
	y0 := max(r.Y0, int(math.Floor(minY)))
	y1 := min(r.Y1-1, int(math.Ceil(maxY)))
	x0 := max(0, int(math.Floor(minX)))
	x1 := min(c.W-1, int(math.Ceil(maxX)))
	if y0 > y1 || x0 > x1 {
		return
	}
	n := x1 - x0 + 2
	if cap(r.cov) < n {
		r.cov = make([]float32, n)
	}
	cov := r.cov[:n]
	var xs [32]float64
	fx0 := float64(x0)
	lim := float64(n - 1)
	for y := y0; y <= y1; y++ {
		lo, hi := n, -1
		for s := 0; s < 4; s++ {
			sy := float64(y) + (float64(s)+0.5)/4
			k := 0
			for i := range pts {
				a := pts[i]
				b := pts[(i+1)%len(pts)]
				if (a.Y <= sy) != (b.Y <= sy) && k < len(xs) {
					xs[k] = a.X + (sy-a.Y)*(b.X-a.X)/(b.Y-a.Y)
					k++
				}
			}
			for i := 1; i < k; i++ {
				for j := i; j > 0 && xs[j] < xs[j-1]; j-- {
					xs[j], xs[j-1] = xs[j-1], xs[j]
				}
			}
			for j := 0; j+1 < k; j += 2 {
				xa := math.Max(0, math.Min(lim, xs[j]-fx0))
				xb := math.Max(0, math.Min(lim, xs[j+1]-fx0))
				if xb <= xa {
					continue
				}
				ia, ib := int(xa), int(xb)
				if ia < lo {
					lo = ia
				}
				if ib > hi {
					hi = ib
				}
				if ia == ib {
					cov[ia] += float32((xb - xa) / 4)
				} else {
					cov[ia] += float32((float64(ia+1) - xa) / 4)
					for i := ia + 1; i < ib; i++ {
						cov[i] += 0.25
					}
					cov[ib] += float32((xb - float64(ib)) / 4)
				}
			}
		}
		row := y * c.W
		for i := lo; i <= hi; i++ {
			a := cov[i]
			cov[i] = 0
			x := x0 + i
			if a <= 0.002 || x >= c.W {
				continue
			}
			if a > 1 {
				a = 1
			}
			shade(row+x, x, y, float64(a))
		}
	}
}

// FillSolid fills a polygon with a solid straight color at alpha.
func (c *Canvas) FillSolid(pts []Vec, col RGB, alpha float64) {
	r := Raster{c: c, Y0: 0, Y1: c.H, cov: c.cov}
	r.FillSolid(pts, col, alpha)
	c.cov = r.cov
}

func (r *Raster) FillSolid(pts []Vec, col RGB, alpha float64) {
	if alpha <= 0 {
		return
	}
	c := r.c
	full := pm(col, alpha)
	r.FillPoly(pts, func(idx, x, y int, a float64) {
		c.Pix[idx] = over(c.Pix[idx], mulA(full, a))
	})
}

// Line draws a thick line as a quad.
func (c *Canvas) Line(a, b Vec, w float64, col RGB, alpha float64) {
	r := Raster{c: c, Y0: 0, Y1: c.H, cov: c.cov}
	r.Line(a, b, w, col, alpha)
	c.cov = r.cov
}

func (r *Raster) Line(a, b Vec, w float64, col RGB, alpha float64) {
	dx, dy := b.X-a.X, b.Y-a.Y
	l := math.Hypot(dx, dy)
	if l < 0.01 {
		return
	}
	nx, ny := -dy/l*w/2, dx/l*w/2
	r.FillSolid([]Vec{{a.X + nx, a.Y + ny}, {b.X + nx, b.Y + ny}, {b.X - nx, b.Y - ny}, {a.X - nx, a.Y - ny}}, col, alpha)
}

// Text draws a coverage mask with its top-left at (x,y).
func (c *Canvas) Text(m *Mask, x, y float64, col RGB, alpha float64) {
	if m == nil || alpha <= 0 {
		return
	}
	ox, oy := int(math.Round(x)), int(math.Round(y))
	full := pm(col, alpha)
	for my := 0; my < m.H; my++ {
		py := oy + my
		if py < 0 || py >= c.H {
			continue
		}
		mrow := my * m.W
		crow := py * c.W
		for mx := 0; mx < m.W; mx++ {
			v := m.A[mrow+mx]
			if v == 0 {
				continue
			}
			px := ox + mx
			if px < 0 || px >= c.W {
				continue
			}
			c.Pix[crow+px] = over(c.Pix[crow+px], mulA(full, float64(v)/255))
		}
	}
}

// Mask is an 8-bit text coverage bitmap. TW is the advance width, Pad the
// left/top inset of the glyph origin inside the bitmap.
type Mask struct {
	W, H, TW, Pad int
	A             []uint8
}

type TextRenderer interface {
	Mask(s string, px int, italic bool) *Mask
}

// Parallel runs fn over n bands concurrently.
func Parallel(rs []*Raster, fn func(r *Raster)) {
	var wg sync.WaitGroup
	for _, r := range rs {
		wg.Add(1)
		go func(r *Raster) { defer wg.Done(); fn(r) }(r)
	}
	wg.Wait()
}

func numWorkers() int { return max(1, min(16, runtime.NumCPU())) }
