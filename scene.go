package main

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"time"
)

var (
	colWhite = RGB{240, 248, 255}
	colCyan  = RGB{70, 200, 255}
	colDeep  = RGB{4, 16, 58}
	colPale  = RGB{150, 210, 255}
)

type Info struct {
	Now    time.Time
	User   string
	Layout Rect // primary monitor inside the canvas
}

type Scene interface {
	Render(out *Canvas, t float64) (done bool)
}

// ---------- calendar helpers (P3-style date box) ----------

func moonPhase(t time.Time) float64 {
	ref := time.Date(2000, 1, 6, 18, 14, 0, 0, time.UTC)
	days := t.UTC().Sub(ref).Hours() / 24
	p := math.Mod(days/29.530588853, 1)
	if p < 0 {
		p++
	}
	return p
}

func timeOfDay(t time.Time) string {
	h := t.Hour()
	switch {
	case h == 0:
		return "DARK HOUR"
	case h < 5:
		return "LATE NIGHT"
	case h < 8:
		return "EARLY MORNING"
	case h < 11:
		return "MORNING"
	case h < 13:
		return "LUNCHTIME"
	case h < 15:
		return "AFTERNOON"
	case h < 18:
		return "AFTER SCHOOL"
	default:
		return "EVENING"
	}
}

// drawMoon draws a moon disc with the given phase (0=new, .5=full).
func drawMoon(c *Canvas, cx, cy, r, phase, alpha float64, glow bool) {
	illum := (1 - math.Cos(2*math.Pi*phase)) / 2
	gr := r
	if glow {
		gr = r * 3.4
	}
	x0, x1 := max(0, int(cx-gr-1)), min(c.W-1, int(cx+gr+1))
	y0, y1 := max(0, int(cy-gr-1)), min(c.H-1, int(cy+gr+1))
	cosP := math.Cos(2 * math.Pi * phase)
	litC := RGB{235, 243, 255}
	darkC := RGB{16, 34, 82}
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Sqrt(dx*dx + dy*dy)
			idx := y*c.W + x
			if glow && d < gr {
				g := 1 - d/gr
				a := 0.38 * g * g * (0.25 + 0.75*illum) * alpha
				c.Pix[idx] = over(c.Pix[idx], pm(RGB{110, 180, 255}, a))
			}
			if d > r+1 {
				continue
			}
			cov := clamp01(r + 0.5 - d)
			c.Pix[idx] = over(c.Pix[idx], pm(darkC, cov*0.92*alpha))
			nx, ny := dx/r, dy/r
			s := math.Sqrt(math.Max(0, 1-ny*ny))
			var lit float64
			if phase < 0.5 {
				lit = clamp01((nx-s*cosP)*r + 0.5)
			} else {
				lit = clamp01((-s*cosP-nx)*r + 0.5)
			}
			if lit > 0 {
				rr := math.Min(1, d/r)
				shade := 1 - 0.22*(1-math.Sqrt(1-rr*rr))
				col := RGB{litC.R * shade, litC.G * shade, litC.B * shade}
				c.Pix[idx] = over(c.Pix[idx], pm(col, cov*lit*alpha))
			}
		}
	}
}

// ---------- backdrop: night sky, moon, sea ----------

type Backdrop struct {
	bg                *Canvas
	L                 Rect
	horizon           float64
	mx, my, mr, phase float64
	illum             float64
}

func NewBackdrop(w, h int, L Rect, now time.Time) *Backdrop {
	b := &Backdrop{bg: NewCanvas(w, h), L: L}
	c := b.bg
	b.horizon = L.Y + L.H*0.70
	b.phase = moonPhase(now)
	b.illum = (1 - math.Cos(2*math.Pi*b.phase)) / 2
	for y := 0; y < h; y++ {
		fy := float64(y)
		var col RGB
		if fy < b.horizon {
			f := clamp01((fy - L.Y) / (b.horizon - L.Y))
			col = lerpRGB(RGB{2, 6, 24}, RGB{16, 52, 135}, f*f)
		} else {
			f := clamp01((fy - b.horizon) / (L.Y + L.H - b.horizon))
			col = lerpRGB(RGB{10, 44, 112}, RGB{2, 9, 34}, math.Sqrt(f))
		}
		p := pm(col, 1)
		row := c.Pix[y*w : (y+1)*w]
		for i := range row {
			row[i] = p
		}
	}
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < int(float64(w*h)/9000); i++ {
		x := rng.Intn(w)
		y := int(rng.Float64() * b.horizon * 0.9)
		a := 0.25 + rng.Float64()*0.6
		c.Pix[y*w+x] = over(c.Pix[y*w+x], pm(colWhite, a))
		if rng.Float64() < 0.15 && x+1 < w && y+1 < h {
			for _, o := range []int{1, w, w + 1} {
				c.Pix[y*w+x+o] = over(c.Pix[y*w+x+o], pm(colPale, a*0.6))
			}
		}
	}
	u := L.H / 100
	// faint diagonal light shafts (P3 menu vibe)
	for i, off := range []float64{0.12, 0.38, 0.55} {
		x := L.X + L.W*off
		wd := u * (6 + float64(i)*5)
		c.FillSolid([]Vec{{x, 0}, {x + wd, 0}, {x + wd - L.H*0.5, b.horizon}, {x - L.H*0.5, b.horizon}}, colCyan, 0.035)
	}
	b.mx, b.my, b.mr = L.X+L.W*0.70, L.Y+L.H*0.37, L.H*0.12
	drawMoon(c, b.mx, b.my, b.mr, b.phase, 1, true)
	c.Line(Vec{0, b.horizon}, Vec{float64(w), b.horizon}, math.Max(1, u*0.15), colPale, 0.55)
	return b
}

// Draw copies the static backdrop and adds animated water.
func (b *Backdrop) Draw(c *Canvas, t float64) {
	copy(c.Pix, b.bg.Pix)
	L := b.L
	bottom := L.Y + L.H
	y0 := int(b.horizon) + 2
	for y := y0; y < c.H; y++ {
		f := clamp01((float64(y) - b.horizon) / (bottom - b.horizon))
		persp := 0.12 + f
		gate := fsin(float64(y)*0.9/persp + t*2.2)
		if gate < 0.15 {
			continue
		}
		kx := 0.011 / persp
		ph := fsin(float64(y)*0.07+t*1.3)*2.2 + t*0.7*(1+f) + float64(y)*0.21
		amp := (0.10 + 0.30*f) * (gate - 0.15) / 0.85
		row := y * c.W
		for x := 0; x < c.W; x++ {
			v := fsin(float64(x)*kx + ph)
			if v > 0.82 {
				a := (v - 0.82) / 0.18 * amp
				c.Pix[row+x] = over(c.Pix[row+x], pm(colPale, a))
			}
		}
	}
	// moon reflection: broken horizontal dashes under the moon
	if b.illum > 0.03 {
		for y := y0; y < c.H; y += 2 {
			f := clamp01((float64(y) - b.horizon) / (bottom - b.horizon))
			br := 0.5 + 0.5*fsin(float64(y)*0.5/(0.25+f)-t*3.1)
			if br < 0.45 {
				continue
			}
			hw := b.mr * (0.35 + 1.3*f) * br
			cx := b.mx + fsin(float64(y)*0.11+t*1.9)*b.mr*0.18
			a := 0.55 * (1 - 0.6*f) * b.illum * (br - 0.45) / 0.55
			x0, x1 := max(0, int(cx-hw)), min(c.W-1, int(cx+hw))
			for yy := y; yy < min(c.H, y+2); yy++ {
				row := yy * c.W
				for x := x0; x <= x1; x++ {
					e := 1 - math.Abs(float64(x)-cx)/hw
					c.Pix[row+x] = over(c.Pix[row+x], pm(RGB{220, 236, 255}, a*e))
				}
			}
		}
	}
}

// ---------- overlays ----------

type hud struct {
	info Info
	tr   TextRenderer
}

func (h hud) u() float64 { return h.info.Layout.H / 100 }

// drawDate draws the P3-style calendar box in the top-right corner.
func (h hud) drawDate(c *Canvas, t float64) {
	if t <= 0 {
		return
	}
	a := easeOut(t / 0.55)
	u := h.u()
	L := h.info.Layout
	now := h.info.Now
	mDate := h.tr.Mask(fmt.Sprintf("%d/%d", int(now.Month()), now.Day()), int(10*u), true)
	mDay := h.tr.Mask(strings.ToUpper(now.Weekday().String()[:3]), int(4.6*u), true)
	mTod := h.tr.Mask(timeOfDay(now)+"   "+now.Format("15:04"), int(3.3*u), true)
	right := L.X + L.W - 5*u + (1-a)*35*u
	dateX := right - float64(mDay.TW) - 1.4*u - float64(mDate.TW)
	left := dateX - 10*u
	top, bot := L.Y+4*u, L.Y+21*u
	c.FillSolid([]Vec{{left + 3*u, top}, {right + 4*u, top}, {right + 1*u, bot}, {left, bot}}, colDeep, 0.62*a)
	c.FillSolid([]Vec{{left + 0.25*u, bot - 0.8*u}, {right + 1.25*u, bot - 0.8*u}, {right + 1*u, bot}, {left, bot}}, colCyan, 0.95*a)
	drawMoon(c, left+5.6*u, top+7*u, 3*u, moonPhase(now), a, false)
	c.Text(mDate, dateX-float64(mDate.Pad), top+0.2*u-float64(mDate.Pad), colWhite, a)
	c.Text(mDay, dateX+float64(mDate.TW)+1.4*u-float64(mDay.Pad), top+1.6*u-float64(mDay.Pad), colCyan, a)
	c.Text(mTod, right-float64(mTod.TW)-float64(mTod.Pad), top+12.4*u-float64(mTod.Pad), colWhite, 0.9*a)
}

// drawHeadline draws a big slanted headline with underline + subline.
func (h hud) drawHeadline(c *Canvas, t float64, title, sub string) {
	if t <= 0 {
		return
	}
	u := h.u()
	L := h.info.Layout
	// giant ghost text drifting behind
	ghost := h.tr.Mask("MEMENTO MORI", int(26*u), true)
	gx := L.X + L.W*0.95 - float64(ghost.TW) - t*6*u
	c.Text(ghost, gx, L.Y+30*u, colCyan, 0.05*easeOut(t/0.8))

	baseX, baseY := L.X+7*u, L.Y+47*u
	m := h.tr.Mask(title, int(12*u), true)
	a := easeOut((t - 0.05) / 0.5)
	x := baseX - (1-a)*45*u - float64(m.Pad)
	c.Text(m, x+0.8*u, baseY+0.8*u-float64(m.Pad), colDeep, 0.85*a)
	c.Text(m, x, baseY-float64(m.Pad), colWhite, a)

	b := easeOut((t - 0.3) / 0.5)
	barY := baseY + 14.5*u
	bw := (float64(m.TW) + 8*u) * b
	if bw > 0 {
		c.FillSolid([]Vec{{baseX - 2*u + 1*u, barY}, {baseX - 2*u + bw + 1*u, barY}, {baseX - 2*u + bw, barY + 1.1*u}, {baseX - 2*u, barY + 1.1*u}}, colCyan, 0.95)
	}
	if sub != "" {
		s := h.tr.Mask(sub, int(4.8*u), true)
		ca := easeOut((t - 0.35) / 0.5)
		c.Text(s, baseX+1.5*u-(1-ca)*25*u-float64(s.Pad), barY+2.2*u-float64(s.Pad), colWhite, 0.92*ca)
	}
}

// ---------- login scene: sky → mirror shatter reveal ----------

const (
	loginShatterAt = 1.35
	crackTime      = 0.14
)

type shard struct {
	v     [3]Vec
	c     Vec
	vel   Vec
	w     float64
	delay float64
}

type LoginScene struct {
	info   Info
	hud    hud
	bd     *Backdrop
	src    *Canvas
	shards []shard
	poses  []shardPose
	bands  []*Raster
	frozen bool
}

func NewLoginScene(w, h int, info Info, tr TextRenderer) *LoginScene {
	return &LoginScene{info: info, hud: hud{info, tr}, bd: NewBackdrop(w, h, info.Layout, info.Now)}
}

func (s *LoginScene) composeSource(c *Canvas, t float64) {
	s.bd.Draw(c, t)
	user := strings.ToUpper(s.info.User)
	sub := ""
	if user != "" {
		sub = "// " + user
	}
	title := "WELCOME BACK"
	if s.info.Now.Hour() == 0 {
		title = "THE DARK HOUR"
	}
	s.hud.drawHeadline(c, t, title, sub)
	s.hud.drawDate(c, t-0.1)
}

func (s *LoginScene) Render(out *Canvas, t float64) bool {
	if t < loginShatterAt {
		s.composeSource(out, t)
		return false
	}
	if !s.frozen {
		s.src = NewCanvas(out.W, out.H)
		s.composeSource(s.src, loginShatterAt)
		s.shards = makeShards(out.W, out.H, s.info.Layout)
		s.frozen = true
	}
	return s.renderShatter(out, t-loginShatterAt)
}

func makeShards(w, h int, L Rect) []shard {
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	cols, rows := 10, 6
	cw, ch := float64(w)/float64(cols), float64(h)/float64(rows)
	grid := make([]Vec, (cols+1)*(rows+1))
	for j := 0; j <= rows; j++ {
		for i := 0; i <= cols; i++ {
			p := Vec{float64(i) * cw, float64(j) * ch}
			if i > 0 && i < cols {
				p.X += (rng.Float64() - 0.5) * cw * 0.7
			}
			if j > 0 && j < rows {
				p.Y += (rng.Float64() - 0.5) * ch * 0.7
			}
			grid[j*(cols+1)+i] = p
		}
	}
	impact := Vec{L.X + L.W*0.5, L.Y + L.H*0.5}
	maxD := math.Hypot(float64(w), float64(h)) / 2
	var out []shard
	add := func(a, b, c Vec) {
		sh := shard{v: [3]Vec{a, b, c}}
		sh.c = Vec{(a.X + b.X + c.X) / 3, (a.Y + b.Y + c.Y) / 3}
		dx, dy := sh.c.X-impact.X, sh.c.Y-impact.Y
		d := math.Hypot(dx, dy)
		if d < 1 {
			dx, dy, d = 0, -1, 1
		}
		speed := (0.25 + rng.Float64()*0.55) * L.H
		sh.vel = Vec{dx/d*speed + (rng.Float64()-0.5)*0.15*L.H, dy/d*speed - rng.Float64()*0.35*L.H}
		sh.w = (rng.Float64() - 0.5) * 5
		sh.delay = math.Min(1, d/maxD) * 0.3
		out = append(out, sh)
	}
	for j := 0; j < rows; j++ {
		for i := 0; i < cols; i++ {
			p00 := grid[j*(cols+1)+i]
			p10 := grid[j*(cols+1)+i+1]
			p01 := grid[(j+1)*(cols+1)+i]
			p11 := grid[(j+1)*(cols+1)+i+1]
			if rng.Intn(2) == 0 {
				add(p00, p10, p11)
				add(p00, p11, p01)
			} else {
				add(p00, p10, p01)
				add(p10, p11, p01)
			}
		}
	}
	return out
}

type shardPose struct {
	vs             [3]Vec
	cx, cy, cs, sn float64
	ik, alpha, la  float64
	sh             *shard
}

func (s *LoginScene) renderShatter(out *Canvas, ts float64) bool {
	L := s.info.Layout
	g := 2.4 * L.H
	src := s.src
	W, H := src.W, src.H
	lineW := math.Max(1.2, L.H/100*0.28)
	crackA := 1 - clamp01(ts/0.5)
	poses := s.poses[:0]
	for i := range s.shards {
		sh := &s.shards[i]
		tau := math.Max(0, ts-crackTime-sh.delay)
		alpha := 1 - clamp01((tau-0.12)/0.55)
		if alpha <= 0 {
			continue
		}
		px := sh.vel.X * tau
		py := sh.vel.Y*tau + 0.5*g*tau*tau
		th := sh.w * tau
		k := 1 + 0.3*tau
		cs, sn := math.Cos(th), math.Sin(th)
		p := shardPose{cx: sh.c.X + px, cy: sh.c.Y + py, cs: cs, sn: sn, ik: 1 / k, alpha: alpha, sh: sh}
		for j, v := range sh.v {
			dx, dy := v.X-sh.c.X, v.Y-sh.c.Y
			p.vs[j] = Vec{p.cx + k*(cs*dx-sn*dy), p.cy + k*(sn*dx+cs*dy)}
		}
		p.la = math.Max(crackA, 0.5*clamp01(tau*4)) * alpha
		poses = append(poses, p)
	}
	s.poses = poses
	var flash uint32
	if ts < 0.2 {
		flash = pm(colWhite, 0.32*(1-ts/0.2))
	}
	if s.bands == nil {
		s.bands = out.Bands(numWorkers())
	}
	Parallel(s.bands, func(r *Raster) {
		clear(out.Pix[r.Y0*W : r.Y1*W])
		for i := range poses {
			p := &poses[i]
			sh := p.sh
			r.FillPoly(p.vs[:], func(idx, x, y int, a float64) {
				dx := (float64(x) + 0.5 - p.cx) * p.ik
				dy := (float64(y) + 0.5 - p.cy) * p.ik
				sx := int(sh.c.X + p.cs*dx + p.sn*dy)
				sy := int(sh.c.Y - p.sn*dx + p.cs*dy)
				if sx < 0 || sy < 0 || sx >= W || sy >= H {
					return
				}
				out.Pix[idx] = over(out.Pix[idx], mulA(src.Pix[sy*W+sx], a*p.alpha))
			})
			if p.la > 0.01 {
				for j := 0; j < 3; j++ {
					r.Line(p.vs[j], p.vs[(j+1)%3], lineW, colWhite, p.la)
				}
			}
		}
		if flash != 0 {
			px := out.Pix[r.Y0*W : r.Y1*W]
			for i := range px {
				px[i] = over(px[i], flash)
			}
		}
	})
	return len(poses) == 0 && ts > 0.3
}

// ---------- lock scene: blue blades sweep in, then lock ----------

const lockDuration = 1.65

type LockScene struct {
	info Info
	hud  hud
	bd   *Backdrop
	src  *Canvas
}

func NewLockScene(w, h int, info Info, tr TextRenderer) *LockScene {
	return &LockScene{info: info, hud: hud{info, tr}, bd: NewBackdrop(w, h, info.Layout, info.Now), src: NewCanvas(w, h)}
}

func (s *LockScene) Render(out *Canvas, t float64) bool {
	title := "SEE YOU LATER"
	if s.info.Now.Hour() == 0 {
		title = "THE DARK HOUR"
	}
	s.bd.Draw(s.src, t)
	s.hud.drawHeadline(s.src, t-0.55, title, "// LOCKING")
	s.hud.drawDate(s.src, t-0.45)
	const settle = 0.95
	if t >= settle {
		copy(out.Pix, s.src.Pix)
		return t >= lockDuration
	}
	clear(out.Pix)
	W, H := float64(out.W), float64(out.H)
	u := s.info.Layout.H / 100
	slant := H * 0.45
	span := W + slant
	const K = 9
	bw := span / K
	for i := 0; i < K; i++ {
		p := easeOut((t - float64(i)*0.05) / 0.5)
		if p <= 0 {
			continue
		}
		dx := (1 - p) * span * 0.9
		a := float64(i)*bw + dx
		b := a + bw + 1.5
		poly := []Vec{{a, 0}, {b, 0}, {b - slant, H}, {a - slant, H}}
		out.FillPoly(poly, func(idx, x, y int, cov float64) {
			out.Pix[idx] = over(out.Pix[idx], mulA(s.src.Pix[idx], cov))
		})
		ew := u * 0.7
		ea := 0.9 * (1 - p)
		out.FillSolid([]Vec{{a, 0}, {a + ew, 0}, {a + ew - slant, H}, {a - slant, H}}, colCyan, ea)
	}
	return false
}
