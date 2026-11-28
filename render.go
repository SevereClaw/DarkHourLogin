package main

import "math"

// Vertex: position in window pixels, uv (top-down, 0..1), premultiplied RGBA.
// A color with A=0 and RGB>0 is additive light (premultiplied blending).
type Vertex struct{ X, Y, U, V, R, G, B, A float32 }

type Texture interface{ Size() (int, int) }

// Renderer is implemented by the OpenGL backend and by the software fallback.
type Renderer interface {
	Size() (int, int)
	Clear()
	Draw(t Texture, vs []Vertex) // triangle list; nil texture = white
	Upload(c *Canvas) Texture
	Release(t Texture)
	CopyScreen() Texture // snapshot of the frame drawn so far (screen uv)
}

type Col [4]float32

func solid(c RGB, a float64) Col {
	a = clamp01(a)
	return Col{float32(c.R / 255 * a), float32(c.G / 255 * a), float32(c.B / 255 * a), float32(a)}
}

func light(c RGB, k float64) Col {
	if k < 0 {
		k = 0
	}
	return Col{float32(c.R / 255 * k), float32(c.G / 255 * k), float32(c.B / 255 * k), 0}
}

func (c Col) mul(k float64) Col {
	f := float32(clamp01(k))
	return Col{c[0] * f, c[1] * f, c[2] * f, c[3] * f}
}

// Painter batches triangles per texture.
type Painter struct {
	r   Renderer
	tex Texture
	vs  []Vertex
	Off Vec
}

func (p *Painter) use(t Texture) {
	if t != p.tex {
		p.Flush()
		p.tex = t
	}
}

func (p *Painter) Flush() {
	if len(p.vs) > 0 {
		p.r.Draw(p.tex, p.vs)
		p.vs = p.vs[:0]
	}
}

func (p *Painter) vert(a, uv Vec, c Col) Vertex {
	return Vertex{float32(a.X + p.Off.X), float32(a.Y + p.Off.Y), float32(uv.X), float32(uv.Y), c[0], c[1], c[2], c[3]}
}

func (p *Painter) Tri(t Texture, a, b, c, ua, ub, uc Vec, col Col) {
	p.use(t)
	p.vs = append(p.vs, p.vert(a, ua, col), p.vert(b, ub, col), p.vert(c, uc, col))
}

func (p *Painter) Quad(t Texture, q [4]Vec, uv [4]Vec, col Col) {
	p.Tri(t, q[0], q[1], q[2], uv[0], uv[1], uv[2], col)
	p.Tri(t, q[0], q[2], q[3], uv[0], uv[2], uv[3], col)
}

var fullUV = [4]Vec{{0, 0}, {1, 0}, {1, 1}, {0, 1}}

// Poly fills a convex polygon with a solid color.
func (p *Painter) Poly(pts []Vec, col Col) {
	for i := 1; i+1 < len(pts); i++ {
		p.Tri(nil, pts[0], pts[i], pts[i+1], Vec{}, Vec{}, Vec{}, col)
	}
}

func (p *Painter) Line(a, b Vec, w float64, col Col) {
	dx, dy := b.X-a.X, b.Y-a.Y
	l := math.Hypot(dx, dy)
	if l < 0.01 {
		return
	}
	nx, ny := -dy/l*w/2, dx/l*w/2
	p.Poly([]Vec{{a.X + nx, a.Y + ny}, {b.X + nx, b.Y + ny}, {b.X - nx, b.Y - ny}, {a.X - nx, a.Y - ny}}, col)
}

// Sprite draws a texture centered at (cx,cy) with size w×h rotated by rot.
func (p *Painter) Sprite(t Texture, cx, cy, w, h, rot float64, col Col) {
	cs, sn := math.Cos(rot), math.Sin(rot)
	hw, hh := w/2, h/2
	pt := func(x, y float64) Vec { return Vec{cx + x*cs - y*sn, cy + x*sn + y*cs} }
	p.Quad(t, [4]Vec{pt(-hw, -hh), pt(hw, -hh), pt(hw, hh), pt(-hw, hh)}, fullUV, col)
}

func (p *Painter) Image(t Texture, x, y, w, h float64, col Col) {
	p.Quad(t, [4]Vec{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}, fullUV, col)
}

// ---------- software backend ----------

type softTex struct{ c *Canvas }

func (s *softTex) Size() (int, int) { return s.c.W, s.c.H }

type SoftRenderer struct {
	C      *Canvas
	bands  []*Raster
	screen *softTex
}

func NewSoftRenderer(c *Canvas) *SoftRenderer {
	return &SoftRenderer{C: c, bands: c.Bands(numWorkers())}
}

func (r *SoftRenderer) Size() (int, int)         { return r.C.W, r.C.H }
func (r *SoftRenderer) Clear()                   { clear(r.C.Pix) }
func (r *SoftRenderer) Upload(c *Canvas) Texture { return &softTex{c} }
func (r *SoftRenderer) Release(t Texture)        {}

func (r *SoftRenderer) CopyScreen() Texture {
	if r.screen == nil || r.screen.c.W != r.C.W || r.screen.c.H != r.C.H {
		r.screen = &softTex{NewCanvas(r.C.W, r.C.H)}
	}
	copy(r.screen.c.Pix, r.C.Pix)
	return r.screen
}

func (r *SoftRenderer) Draw(t Texture, vs []Vertex) {
	var tc *Canvas
	if st, ok := t.(*softTex); ok {
		tc = st.c
	}
	Parallel(r.bands, func(b *Raster) {
		for i := 0; i+2 < len(vs); i += 3 {
			softTri(b, tc, &vs[i], &vs[i+1], &vs[i+2])
		}
	})
}

func softTri(r *Raster, tc *Canvas, a, b, c *Vertex) {
	minY := math.Min(float64(a.Y), math.Min(float64(b.Y), float64(c.Y)))
	maxY := math.Max(float64(a.Y), math.Max(float64(b.Y), float64(c.Y)))
	if maxY < float64(r.Y0) || minY > float64(r.Y1) {
		return
	}
	ax, ay := float64(a.X), float64(a.Y)
	bx, by := float64(b.X), float64(b.Y)
	cx, cy := float64(c.X), float64(c.Y)
	area := (bx-ax)*(cy-ay) - (by-ay)*(cx-ax)
	if math.Abs(area) < 1e-6 {
		return
	}
	inv := 1 / area
	dst := r.c.Pix
	var tw, th int
	if tc != nil {
		tw, th = tc.W, tc.H
	}
	r.FillPoly([]Vec{{ax, ay}, {bx, by}, {cx, cy}}, func(idx, x, y int, cov float64) {
		px, py := float64(x)+0.5, float64(y)+0.5
		l0 := ((bx-px)*(cy-py) - (by-py)*(cx-px)) * inv
		l1 := ((cx-px)*(ay-py) - (cy-py)*(ax-px)) * inv
		l2 := 1 - l0 - l1
		f := func(p, q, s float32) float64 { return l0*float64(p) + l1*float64(q) + l2*float64(s) }
		sr, sg, sb, sa := f(a.R, b.R, c.R), f(a.G, b.G, c.G), f(a.B, b.B, c.B), f(a.A, b.A, c.A)
		if tc != nil {
			tx := int(f(a.U, b.U, c.U) * float64(tw))
			ty := int(f(a.V, b.V, c.V) * float64(th))
			tx = max(0, min(tw-1, tx))
			ty = max(0, min(th-1, ty))
			tp := tc.Pix[ty*tw+tx]
			sr *= float64(tp>>16&255) / 255
			sg *= float64(tp>>8&255) / 255
			sb *= float64(tp&255) / 255
			sa *= float64(tp>>24) / 255
		}
		sr, sg, sb, sa = sr*cov, sg*cov, sb*cov, sa*cov
		d := dst[idx]
		k := 1 - sa
		ch := func(s float64, sh uint) uint32 {
			v := s*255 + float64(d>>sh&255)*k
			if v > 255 {
				v = 255
			}
			if v < 0 {
				v = 0
			}
			return uint32(v+0.5) << sh
		}
		dst[idx] = ch(sa, 24) | ch(sr, 16) | ch(sg, 8) | ch(sb, 0)
	})
}
