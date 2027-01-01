package main

import (
	"fmt"
	"math"
	"math/rand"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- assets ----------

type Glyph struct {
	T Texture
	M *Mask
}

type Assets struct {
	r     Renderer
	tr    TextRenderer
	bg    Texture
	glow  Texture
	fly   Texture
	moon  Texture
	glyph map[string]*Glyph
	owned []Texture
}

type bgKey struct {
	w, h int
	l    Rect
}

type bgEntry struct {
	at time.Time
	c  *Canvas
}

// one entry for the screen and one for the launcher preview
var bgCache struct {
	sync.Mutex
	m map[bgKey]bgEntry
}

func resetBackdropCache() {
	bgCache.Lock()
	bgCache.m = map[bgKey]bgEntry{}
	bgCache.Unlock()
}

// backdropCanvas renders (or reuses) the static sky at a capped resolution.
func backdropCanvas(W, H int, L Rect, now time.Time) *Canvas {
	s := math.Min(1, 1080/float64(H))
	w, h := max(1, int(float64(W)*s)), max(1, int(float64(H)*s))
	bgCache.Lock()
	defer bgCache.Unlock()
	key := bgKey{W, H, L}
	if e, ok := bgCache.m[key]; ok && now.Sub(e.at) < 30*time.Minute && now.Sub(e.at) >= 0 {
		return e.c
	}
	if len(bgCache.m) >= 4 { // screen resolutions change rarely
		clear(bgCache.m)
	}
	sl := Rect{L.X * s, L.Y * s, L.W * s, L.H * s}
	c := NewBackdrop(w, h, sl, now).bg
	bgCache.m[key] = bgEntry{now, c}
	return c
}

func glowCanvas(n int) *Canvas {
	c := NewCanvas(n, n)
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			dx := (float64(x) + 0.5 - float64(n)/2) / (float64(n) / 2)
			dy := (float64(y) + 0.5 - float64(n)/2) / (float64(n) / 2)
			d := math.Sqrt(dx*dx + dy*dy)
			g := clamp01(1 - d)
			a := g * g * (0.4 + 0.6*g)
			v := uint32(a*255 + 0.5)
			c.Pix[y*n+x] = v<<24 | v<<16 | v<<8 | v
		}
	}
	return c
}

// butterflyCanvas draws an original stylized glowing butterfly.
func butterflyCanvas(n int) *Canvas {
	c := NewCanvas(n, n)
	s := float64(n) / 128
	ell := func(cx, cy, rx, ry, rot float64) []Vec {
		pts := make([]Vec, 40)
		cs, sn := math.Cos(rot), math.Sin(rot)
		for i := range pts {
			a := float64(i) / 40 * 2 * math.Pi
			x, y := math.Cos(a)*rx, math.Sin(a)*ry
			pts[i] = Vec{(cx + x*cs - y*sn) * s, (cy + x*sn + y*cs) * s}
		}
		return pts
	}
	wing := func(pts []Vec, inner, outer RGB) {
		c.FillPoly(pts, func(idx, x, y int, a float64) {
			d := math.Abs(float64(x)/s-64) / 60
			col := lerpRGB(inner, outer, clamp01(d*1.3))
			c.Pix[idx] = over(c.Pix[idx], pm(col, a*0.95))
		})
	}
	for _, side := range []float64{1, -1} {
		up := ell(64+side*27, 46, 30, 19, side*-0.55)
		lo := ell(64+side*19, 80, 18, 14, side*0.6)
		wing(up, tint(RGB{235, 250, 255}), tint(RGB{40, 150, 255}))
		wing(lo, tint(RGB{220, 245, 255}), tint(RGB{30, 120, 235}))
		for i := range up {
			a, b := up[i], up[(i+1)%len(up)]
			c.Line(a, b, 1.3*s, colWhite, 0.9)
		}
		// wing spots
		c.FillSolid(ell(64+side*40, 40, 5, 4, 0), tint(RGB{10, 40, 120}), 0.55)
	}
	c.FillSolid(ell(64, 62, 3.2, 20, 0), colWhite, 1)
	c.Line(Vec{63 * s, 43 * s}, Vec{54 * s, 26 * s}, 1.2*s, colWhite, 0.9)
	c.Line(Vec{65 * s, 43 * s}, Vec{74 * s, 26 * s}, 1.2*s, colWhite, 0.9)
	return c
}

func newAssets(r Renderer, tr TextRenderer, info Info) *Assets {
	W, H := r.Size()
	a := &Assets{r: r, tr: tr, glyph: map[string]*Glyph{}}
	a.bg = a.own(backdropCanvas(W, H, info.Layout, info.Now))
	a.glow = a.own(glowCanvas(64))
	a.fly = a.own(butterflyCanvas(128))
	mc := NewCanvas(96, 96)
	drawMoon(mc, 48, 48, 44, cfg.phase(info.Now), 1, false)
	a.moon = a.own(mc)
	return a
}

func (a *Assets) own(c *Canvas) Texture {
	t := a.r.Upload(c)
	a.owned = append(a.owned, t)
	return t
}

func (a *Assets) text(s string, px int) *Glyph {
	key := s + "|" + strconv.Itoa(px)
	if g, ok := a.glyph[key]; ok {
		return g
	}
	m := a.tr.Mask(s, px, true)
	c := NewCanvas(m.W, m.H)
	for i, v := range m.A {
		u := uint32(v)
		c.Pix[i] = u<<24 | u<<16 | u<<8 | u
	}
	g := &Glyph{T: a.own(c), M: m}
	a.glyph[key] = g
	return g
}

func (a *Assets) Release() {
	for _, t := range a.owned {
		a.r.Release(t)
	}
	a.owned = nil
}

// ---------- stage: shared drawing for both scenes ----------

func hash(i float64) float64 {
	v := math.Sin(i*12.9898+78.233) * 43758.5453
	return v - math.Floor(v)
}

type stage struct {
	info Info
	as   *Assets
	p    *Painter
	r    Renderer
	L    Rect
	u    float64
	W, H float64
	bd   *Backdrop
	// noClock leaves HH:MM out of the date box (the idle screen draws its
	// own big clock; this also keeps the glyph cache from growing)
	noClock bool
	photo   bool // own picture: no moon and sea on top of it
}

func newStage(r Renderer, tr TextRenderer, info Info) *stage {
	refreshPalette(info.Now)
	W, H := r.Size()
	st := &stage{info: info, r: r, photo: userPhoto() != nil, L: info.Layout, u: info.Layout.H / 100, W: float64(W), H: float64(H)}
	st.as = newAssets(r, tr, info)
	st.p = &Painter{r: r}
	st.bd = backdropGeom(info.Layout, info.Now)
	return st
}

func (s *stage) backdrop() {
	s.p.Image(s.as.bg, 0, 0, s.W, s.H, Col{1, 1, 1, 1})
}

func (s *stage) water(t float64) {
	if s.photo {
		return
	}
	bottom := math.Max(s.H, s.L.Y+s.L.H)
	hz := s.bd.horizon
	u := s.u
	for k := 0; k < 44; k++ {
		f := (float64(k) + 0.5) / 44
		y := hz + 2 + (bottom-hz)*math.Pow(f, 1.6)
		persp := 0.15 + f
		th := math.Max(1, 0.22*u*persp)
		for j := 0; j < 9; j++ {
			seed := float64(k*31 + j*7)
			speed := (0.004 + 0.012*hash(seed+1)) * (0.4 + f)
			x := math.Mod(hash(seed)+t*speed*(1-2*float64(j%2)), 1)
			if x < 0 {
				x++
			}
			x = x*(s.W+20*u) - 10*u
			ln := (2 + 7*hash(seed+2)) * u * persp
			tw := 0.5 + 0.5*math.Sin(t*(1.5+3*hash(seed+3))+hash(seed+4)*6.28)
			s.p.Poly([]Vec{{x, y}, {x + ln, y}, {x + ln, y + th}, {x, y + th}}, light(colPale, tw*(0.05+0.22*f)))
		}
	}
	// moon reflection
	if s.bd.illum > 0.03 {
		shine := tint(RGB{225, 238, 255})
		for k := 0; k < 30; k++ {
			f := (float64(k) + 0.5) / 30
			y := hz + 2 + (bottom-hz)*math.Pow(f, 1.5)
			hw := s.bd.mr * (0.25 + 1.1*f) * (0.6 + 0.4*math.Sin(t*2.6+float64(k)*1.7))
			cx := s.bd.mx + math.Sin(t*1.7+float64(k)*0.9)*s.bd.mr*0.15
			in := 0.45 * (1 - 0.5*f) * s.bd.illum * (0.5 + 0.5*math.Sin(t*3.5+float64(k)*1.3))
			th := math.Max(1, 0.35*u*(0.4+f))
			s.p.Poly([]Vec{{cx - hw, y}, {cx + hw, y}, {cx + hw*0.9, y + th}, {cx - hw*0.9, y + th}}, light(shine, in))
		}
	}
}

func (s *stage) motes(t float64) {
	if !cfg.Motes {
		return
	}
	u := s.u
	for i := 0; i < 40; i++ {
		fi := float64(i)
		x := hash(fi)*s.W + math.Sin(t*0.6+fi)*2*u
		y := s.H - math.Mod(hash(fi+9)+t*0.025*(0.4+hash(fi+3)), 1)*s.H*1.1
		sz := (0.6 + 1.2*hash(fi+5)) * u
		tw := 0.5 + 0.5*math.Sin(t*(1+2*hash(fi+7))+fi)
		s.p.Sprite(s.as.glow, x, y, sz*3, sz*3, 0, light(colPale, 0.18+0.3*tw))
	}
}

func (s *stage) moonPulse(k float64) {
	if k <= 0 || s.photo {
		return
	}
	r := s.bd.mr * (3 + 1.5*k)
	s.p.Sprite(s.as.glow, s.bd.mx, s.bd.my, r*2, r*2, 0, light(tint(RGB{120, 190, 255}), 0.5*k*(0.3+0.7*s.bd.illum)))
}

// text draws a string with origin (x,y) at its top-left.
func (s *stage) text(g *Glyph, x, y float64, col Col) {
	s.p.Image(g.T, x-float64(g.M.Pad), y-float64(g.M.Pad), float64(g.M.W), float64(g.M.H), col)
}

// textScaled draws scaled around the glyph block center.
func (s *stage) textScaled(g *Glyph, x, y, scale float64, col Col) {
	m := g.M
	cx, cy := x+float64(m.TW)/2, y+float64(m.H-2*m.Pad)/2
	w, h := float64(m.W)*scale, float64(m.H)*scale
	ox := (x - float64(m.Pad) - cx) * scale
	oy := (y - float64(m.Pad) - cy) * scale
	s.p.Image(g.T, cx+ox, cy+oy, w, h, col)
}

func (s *stage) ghost(t float64) {
	g := s.as.text(cfg.ghost(), int(26*s.u))
	x := s.L.X + s.L.W*0.95 - float64(g.M.TW) - t*6*s.u
	s.text(g, x, s.L.Y+30*s.u, solid(colCyan, 0.05*easeOut(t/0.8)))
}

// headline: letters slam in one by one, then underline and subline.
func (s *stage) headline(t float64, title, sub string) {
	if t <= 0 {
		return
	}
	u := s.u
	px := int(12 * u)
	baseX, baseY := s.L.X+7*u, s.L.Y+47*u
	full := 0.0
	for _, ch := range title {
		full += float64(s.as.text(string(ch), px).M.TW)
	}
	if room := s.L.W - 18*u; full > room { // long custom titles
		small := int(float64(px) * room / full)
		baseY += float64(px-small) * 0.9
		px = small
	}
	x := baseX
	for i, ch := range []rune(title) {
		g := s.as.text(string(ch), px)
		adv := float64(g.M.TW)
		if ch == ' ' {
			x += adv
			continue
		}
		p := clamp01((t - 0.035*float64(i)) / 0.3)
		if p > 0 {
			e := easeOut(p)
			sc := 1 + 0.9*(1-e)
			a := clamp01(p * 3)
			dy := -(1 - e) * 4 * u
			s.textScaled(g, x+0.8*u, baseY+0.8*u+dy, sc, solid(colDeep, 0.85*a))
			s.textScaled(g, x, baseY+dy, sc, solid(colWhite, a))
			if e < 1 {
				s.textScaled(g, x, baseY+dy, sc*1.04, light(colWhite, (1-e)*0.9))
			}
		}
		x += adv
	}
	textW := x - baseX
	b := easeOut((t - 0.3) / 0.45)
	barY := baseY + 14.5*u
	bw := (textW + 8*u) * b
	if bw > 0 {
		x0 := baseX - 2*u
		s.p.Poly([]Vec{{x0 + u, barY}, {x0 + bw + u, barY}, {x0 + bw, barY + 1.1*u}, {x0, barY + 1.1*u}}, solid(colCyan, 0.95))
		s.p.Sprite(s.as.glow, x0+bw, barY+0.5*u, 10*u, 6*u, 0, light(colCyan, 0.9*(1-b)+0.25))
	}
	if sub != "" {
		g := s.as.text(sub, int(4.8*u))
		ca := easeOut((t - 0.4) / 0.45)
		s.text(g, baseX+1.5*u-(1-ca)*25*u, barY+2.2*u, solid(colWhite, 0.92*ca))
	}
}

// date: P3-style calendar box, top-right.
func (s *stage) date(t float64) {
	if t <= 0 || !cfg.Calendar {
		return
	}
	a := easeOut(t / 0.55)
	u := s.u
	L := s.L
	now := s.info.Now
	gDate := s.as.text(fmt.Sprintf("%d/%d", int(now.Month()), now.Day()), int(10*u))
	gDay := s.as.text(strings.ToUpper(now.Weekday().String()[:3]), int(4.6*u))
	tod := timeOfDay(now) + "   " + cfg.clock(now)
	if s.noClock {
		tod = timeOfDay(now)
	}
	gTod := s.as.text(tod, int(3.3*u))
	right := L.X + L.W - 5*u + (1-a)*35*u
	dateX := right - float64(gDay.M.TW) - 1.4*u - float64(gDate.M.TW)
	left := dateX - 10*u
	top, bot := L.Y+4*u, L.Y+21*u
	s.p.Poly([]Vec{{left + 3*u, top}, {right + 4*u, top}, {right + u, bot}, {left, bot}}, solid(colDeep, 0.62*a))
	s.p.Poly([]Vec{{left + 0.25*u, bot - 0.8*u}, {right + 1.25*u, bot - 0.8*u}, {right + u, bot}, {left, bot}}, solid(colCyan, 0.95*a))
	s.p.Sprite(s.as.moon, left+5.6*u, top+7*u, 6.5*u, 6.5*u, 0, Col{1, 1, 1, 1}.mul(a))
	s.text(gDate, dateX, top+0.2*u, solid(colWhite, a))
	s.text(gDay, dateX+float64(gDate.M.TW)+1.4*u, top+1.6*u, solid(colCyan, a))
	s.text(gTod, right-float64(gTod.M.TW), top+12.4*u, solid(colWhite, 0.9*a))
}

// ---------- login scene ----------

const (
	loginImpact  = 1.35
	loginShatter = 1.50
)

type shard struct {
	v               [3]Vec
	c               Vec
	vel             Vec
	w, tiltAx, tilt float64
	delay           float64
}

type dust struct {
	dir         Vec
	speed, size float64
	life, delay float64
	cyan        bool
}

type LoginScene struct {
	*stage
	shards []shard
	dust   []dust
	screen Texture
	impact Vec
	start  Vec // butterfly start
	anim   int
}

func NewLoginScene(r Renderer, tr TextRenderer, info Info) *LoginScene {
	s := &LoginScene{stage: newStage(r, tr, info)}
	L := info.Layout
	s.impact = Vec{L.X + L.W*0.5, L.Y + L.H*0.46}
	s.start = Vec{L.X - L.W*0.05, L.Y + L.H*0.95}
	if s.anim = cfg.LoginAnim; s.anim >= animRandom {
		s.anim = rand.Intn(animRandom)
	}
	if s.anim == animShatter {
		s.makeShards()
	}
	return s
}

func (s *LoginScene) Release() { s.as.Release() }

func (s *LoginScene) makeShards() {
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	grids := [3][2]int{{7, 4}, {11, 7}, {16, 10}}
	cols, rows := grids[cfg.Shards][0], grids[cfg.Shards][1]
	cw, ch := s.W/float64(cols), s.H/float64(rows)
	grid := make([]Vec, (cols+1)*(rows+1))
	for j := 0; j <= rows; j++ {
		for i := 0; i <= cols; i++ {
			p := Vec{float64(i) * cw, float64(j) * ch}
			if i > 0 && i < cols {
				p.X += (rng.Float64() - 0.5) * cw * 0.75
			}
			if j > 0 && j < rows {
				p.Y += (rng.Float64() - 0.5) * ch * 0.75
			}
			grid[j*(cols+1)+i] = p
		}
	}
	// pull vertices near the impact point toward it so cracks radiate
	for i := range grid {
		d := math.Hypot(grid[i].X-s.impact.X, grid[i].Y-s.impact.Y)
		k := 0.35 * math.Exp(-d/(s.L.H*0.35))
		grid[i].X += (s.impact.X - grid[i].X) * k
		grid[i].Y += (s.impact.Y - grid[i].Y) * k
	}
	maxD := s.maxD()
	H := s.L.H
	add := func(a, b, c Vec) {
		sh := shard{v: [3]Vec{a, b, c}}
		sh.c = Vec{(a.X + b.X + c.X) / 3, (a.Y + b.Y + c.Y) / 3}
		dx, dy := sh.c.X-s.impact.X, sh.c.Y-s.impact.Y
		d := math.Hypot(dx, dy)
		if d < 1 {
			dx, dy, d = 0, -1, 1
		}
		speed := (0.25 + rng.Float64()*0.6) * H * (1.3 - 0.6*math.Min(1, d/maxD))
		sh.vel = Vec{dx/d*speed + (rng.Float64()-0.5)*0.15*H, dy/d*speed - rng.Float64()*0.35*H}
		sh.w = (rng.Float64() - 0.5) * 6
		sh.tiltAx = rng.Float64() * math.Pi
		sh.tilt = (2 + rng.Float64()*6) * (1 - 2*float64(rng.Intn(2)))
		sh.delay = math.Min(1, d/maxD) * 0.28
		s.shards = append(s.shards, sh)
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
	for i := 0; i < 280; i++ {
		a := rng.Float64() * 2 * math.Pi
		s.dust = append(s.dust, dust{
			dir: Vec{math.Cos(a), math.Sin(a)}, speed: (0.2 + rng.Float64()*1.1) * H,
			size: (0.25 + rng.Float64()*0.8) * s.u, life: 0.5 + rng.Float64()*0.8,
			delay: rng.Float64() * 0.12, cyan: rng.Intn(3) == 0,
		})
	}
}

func (s *LoginScene) title() (string, string) {
	sub := ""
	if u := strings.ToUpper(s.info.User); u != "" {
		sub = "// " + u
	}
	return cfg.title(cfg.LoginTitle, defLoginTitle, s.info.Now), sub
}

func (s *LoginScene) composeSource(t float64) {
	title, sub := s.title()
	s.backdrop()
	s.moonPulse(0.3 + 0.2*math.Sin(t*2))
	s.water(t)
	s.motes(t)
	s.ghost(t)
	s.headline(t-0.15, title, sub)
	s.date(t - 0.1)
}

func bez(p0, p1, p2, p3 Vec, t float64) Vec {
	u := 1 - t
	a, b, c, d := u*u*u, 3*u*u*t, 3*u*t*t, t*t*t
	return Vec{a*p0.X + b*p1.X + c*p2.X + d*p3.X, a*p0.Y + b*p1.Y + c*p2.Y + d*p3.Y}
}

func (s *LoginScene) flyPos(t float64) Vec {
	L := s.L
	k := clamp01(t / loginImpact)
	k = k * k * (3 - 2*k)
	return bez(s.start, Vec{L.X + L.W*0.25, L.Y + L.H*0.35}, Vec{L.X + L.W*0.72, L.Y + L.H*0.85}, s.impact, k)
}

// wingWidth is how wide the wings look at this phase of the beat. A plain
// cosine: |cos| would bounce off the closed position with a jerk.
func wingWidth(phase float64) float64 { return 0.65 + 0.35*math.Cos(phase) }

func (s *LoginScene) butterfly(t float64) {
	if !cfg.Butterfly {
		return
	}
	u := s.u
	// sparkle trail: particle k born at k*dt along the path
	const dt = 0.012
	for k := 0; float64(k)*dt < math.Min(t, loginImpact); k++ {
		born := float64(k) * dt
		age := t - born
		if age > 0.8 || age < 0 {
			continue
		}
		p := s.flyPos(born)
		fk := float64(k)
		p.X += (hash(fk) - 0.5) * 3 * u * (1 + age*3)
		p.Y += (hash(fk+1)-0.5)*3*u + age*age*6*u
		a := (1 - age/0.8)
		sz := (0.5 + hash(fk+2)) * u * (1.5 - age)
		s.p.Sprite(s.as.glow, p.X, p.Y, sz*3, sz*3, 0, light(colPale, 0.7*a))
	}
	if t > loginImpact+0.15 {
		return
	}
	p := s.flyPos(t)
	// the path ends at the impact: keep the last direction there
	td := math.Min(t, loginImpact-0.04)
	from, to := s.flyPos(td), s.flyPos(td+0.02)
	ang := math.Atan2(to.Y-from.Y, to.X-from.X)
	flap := wingWidth(t * 2 * math.Pi * 4)
	sz := 13 * u
	fade := 1.0
	if t > loginImpact {
		e := (t - loginImpact) / 0.15
		sz *= 1 + e*1.5
		fade = 1 - e
	}
	glowK := 0.6 + 0.4*clamp01((t-1.0)/0.35)
	s.p.Sprite(s.as.glow, p.X, p.Y, sz*3, sz*3, 0, light(colCyan, 0.8*glowK*fade))
	s.p.Sprite(s.as.glow, p.X, p.Y, sz*1.2, sz*1.2, 0, light(colWhite, 0.5*glowK*fade))
	rot := (ang + math.Pi/2) * 0.35
	s.p.Sprite(s.as.fly, p.X, p.Y, sz*flap, sz, rot, Col{1, 1, 1, 1}.mul(fade))
}

func (s *LoginScene) Render(t float64) bool {
	r := s.r
	if t < loginShatter {
		s.p.Off = Vec{}
		if t >= loginImpact && cfg.Flashes {
			e := 1 - (t-loginImpact)/0.35
			amp := 0.9 * s.u * e
			s.p.Off = Vec{(hash(t*977) - 0.5) * 2 * amp, (hash(t*631) - 0.5) * 2 * amp}
		}
		r.Clear()
		s.composeSource(t)
		s.butterfly(t)
		if t >= loginImpact {
			if s.anim == animShatter {
				s.cracks(t - loginImpact)
			}
			s.impactGlow(t - loginImpact)
		}
		s.p.Flush()
		return false
	}
	ts := t - loginShatter
	if s.screen == nil {
		s.p.Off = Vec{}
		r.Clear()
		s.composeSource(loginShatter)
		s.p.Flush()
		s.screen = r.CopyScreen()
	}
	r.Clear()
	done := false
	switch s.anim {
	case animButterflies:
		done = s.swarm(ts)
	case animWave:
		done = s.wave(ts)
	case animBlades:
		done = s.blades(ts)
	default:
		done = s.shatter(ts)
	}
	s.p.Flush()
	return done
}

func (s *LoginScene) cracks(tc float64) {
	maxD := s.maxD()
	R := maxD * easeOut(tc/0.15) * 1.1
	lw := math.Max(1.2, 0.25*s.u)
	for i := range s.shards {
		sh := &s.shards[i]
		for j := 0; j < 3; j++ {
			a, b := sh.v[j], sh.v[(j+1)%3]
			m := Vec{(a.X + b.X) / 2, (a.Y + b.Y) / 2}
			d := math.Hypot(m.X-s.impact.X, m.Y-s.impact.Y)
			if d > R {
				continue
			}
			k := 1 - d/(maxD*1.2)
			s.p.Line(a, b, lw*3, light(colCyan, 0.35*k))
			s.p.Line(a, b, lw, solid(colWhite, 0.9))
		}
	}
}

func (s *LoginScene) impactGlow(tc float64) {
	if !cfg.Flashes {
		return
	}
	g := clamp01(1 - tc/0.3)
	s.p.Sprite(s.as.glow, s.impact.X, s.impact.Y, 40*s.u, 40*s.u, 0, light(colWhite, 0.9*g))
}

func (s *LoginScene) shatter(ts float64) bool {
	u := s.u
	H := s.L.H
	g := 2.4 * H
	alive := false
	lw := math.Max(1.2, 0.22*u)
	for i := range s.shards {
		sh := &s.shards[i]
		tau := math.Max(0, ts-sh.delay)
		alpha := 1 - clamp01((tau-0.1)/0.6)
		if alpha <= 0 {
			continue
		}
		alive = true
		px := sh.vel.X * tau
		py := sh.vel.Y*tau + 0.5*g*tau*tau
		th := sh.w * tau
		k := 1 + 0.35*tau
		tl := math.Cos(sh.tilt * tau)
		sq := math.Max(0.12, math.Abs(tl))
		ca, sa := math.Cos(sh.tiltAx), math.Sin(sh.tiltAx)
		cs, sn := math.Cos(th), math.Sin(th)
		var vs, uv [3]Vec
		for j, v := range sh.v {
			dx, dy := v.X-sh.c.X, v.Y-sh.c.Y
			// squash along tilt axis (fake 3D flip)
			a := dx*ca + dy*sa
			b := -dx*sa + dy*ca
			a *= sq
			dx, dy = a*ca-b*sa, a*sa+b*ca
			vs[j] = Vec{sh.c.X + px + k*(cs*dx-sn*dy), sh.c.Y + py + k*(sn*dx+cs*dy)}
			uv[j] = Vec{v.X / s.W, v.Y / s.H}
		}
		s.p.Tri(s.screen, vs[0], vs[1], vs[2], uv[0], uv[1], uv[2], Col{1, 1, 1, 1}.mul(alpha))
		spec := (1 - sq) * 0.8
		if tau > 0 {
			s.p.Tri(nil, vs[0], vs[1], vs[2], Vec{}, Vec{}, Vec{}, light(colPale, (0.12+spec)*alpha))
		}
		el := alpha * math.Max(0.35, 1-ts/0.4)
		for j := 0; j < 3; j++ {
			s.p.Line(vs[j], vs[(j+1)%3], lw, light(colWhite, 0.8*el))
		}
	}
	// flash, rays, shockwave
	if ts < 0.6 && cfg.Flashes {
		e := ts / 0.6
		fl := clamp01(1 - ts/0.25)
		s.p.Sprite(s.as.glow, s.impact.X, s.impact.Y, (30+150*e)*u, (30+150*e)*u, 0, light(colWhite, 1.1*fl))
		for i := 0; i < 14; i++ {
			fi := float64(i)
			ang := fi/14*2*math.Pi + hash(fi)*0.4 + ts*0.4
			ln := (60 + 90*hash(fi+3)) * u * (0.4 + e)
			wd := (1.2 + 2*hash(fi+5)) * u
			dx, dy := math.Cos(ang), math.Sin(ang)
			a := s.impact
			b := Vec{a.X + dx*ln, a.Y + dy*ln}
			n := Vec{-dy * wd, dx * wd}
			s.p.Poly([]Vec{{a.X + n.X*0.2, a.Y + n.Y*0.2}, {b.X + n.X, b.Y + n.Y}, {b.X - n.X, b.Y - n.Y}, {a.X - n.X*0.2, a.Y - n.Y*0.2}}, light(colPale, 0.4*(1-e)))
		}
		// ring
		R := (8 + 160*easeOut(e)) * u
		w := (2.5 - 2*e) * u
		const seg = 64
		for i := 0; i < seg; i++ {
			a0 := float64(i) / seg * 2 * math.Pi
			a1 := float64(i+1) / seg * 2 * math.Pi
			p := func(a, r float64) Vec { return Vec{s.impact.X + math.Cos(a)*r, s.impact.Y + math.Sin(a)*r} }
			s.p.Poly([]Vec{p(a0, R-w), p(a1, R-w), p(a1, R+w), p(a0, R+w)}, light(colCyan, 0.55*(1-e)))
		}
	}
	// glass dust
	for i := range s.dust {
		d := &s.dust[i]
		tau := ts - d.delay
		if tau < 0 || tau > d.life {
			continue
		}
		alive = true
		x := s.impact.X + d.dir.X*d.speed*tau
		y := s.impact.Y + d.dir.Y*d.speed*tau + 0.5*g*0.6*tau*tau
		a := 1 - tau/d.life
		c := colWhite
		if d.cyan {
			c = colCyan
		}
		tw := 0.6 + 0.4*math.Sin(tau*40+float64(i))
		s.p.Sprite(s.as.glow, x, y, d.size*4, d.size*4, 0, light(c, 0.9*a*tw))
	}
	return !alive && ts > 0.6
}

// ---------- lock scene ----------

const lockDuration = 1.8

type LockScene struct{ *stage }

func NewLockScene(r Renderer, tr TextRenderer, info Info) *LockScene {
	return &LockScene{newStage(r, tr, info)}
}

func (s *LockScene) Release() { s.as.Release() }

func (s *LockScene) Render(t float64) bool {
	s.r.Clear()
	W, H := s.W, s.H
	u := s.u
	const settle = 0.78
	if t < settle {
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
			quad := func(o float64) ([4]Vec, [4]Vec) {
				q := [4]Vec{{a + o, 0}, {b + o, 0}, {b + o - slant, H}, {a + o - slant, H}}
				var uv [4]Vec
				for j := range q {
					uv[j] = Vec{q[j].X / W, q[j].Y / H}
				}
				return q, uv
			}
			// afterimages
			for k, o := range []float64{0.35, 0.18} {
				q, _ := quad(dx * o)
				s.p.Poly(q[:], light(colCyan, (1-p)*0.10*float64(k+1)))
			}
			q, uv := quad(0)
			s.p.Quad(s.as.bg, q, uv, Col{1, 1, 1, 1})
			ew := u * 0.8
			ea := 1.2 * (1 - p)
			s.p.Poly([]Vec{{a, 0}, {a + ew, 0}, {a + ew - slant, H}, {a - slant, H}}, light(colCyan, ea))
			s.p.Poly([]Vec{{a - 3*ew, 0}, {a + 4*ew, 0}, {a + 4*ew - slant, H}, {a - 3*ew - slant, H}}, light(colCyan, ea*0.25))
		}
		s.p.Flush()
		return false
	}
	title := cfg.title(cfg.LockTitle, defLockTitle, s.info.Now)
	dots := strings.Repeat(".", int(t*6)%4)
	s.backdrop()
	s.moonPulse(clamp01((t - 1.1) / 0.4))
	s.water(t)
	s.motes(t)
	s.ghost(t - 0.6)
	if f := clamp01(1 - (t-settle)/0.2); f > 0 && cfg.Flashes {
		s.p.Image(nil, 0, 0, W, H, light(colPale, 0.35*f))
	}
	s.headline(t-0.82, title, "// LOCKING"+dots)
	s.date(t - 0.75)
	s.p.Flush()
	return t >= lockDuration
}

// holdFrame draws the static cover shown while Windows is locked.
func holdFrame(r Renderer, tr TextRenderer, info Info) {
	st := newStage(r, tr, info)
	r.Clear()
	st.backdrop()
	st.water(0)
	st.p.Flush()
	st.as.Release()
}
