package main

// Other ways the login scene opens the desktop. Each one gets the finished
// frame in s.screen, draws what is left of it and reports when it is gone.

import "math"

// swarm: the screen crumbles into butterflies from the impact point outwards.
func (s *LoginScene) swarm(ts float64) bool {
	const cols, rows = 48, 27
	const fade, life = 0.32, 1.15
	u, H := s.u, s.L.H
	type flier struct {
		x, y, size, flap, rot, a float64
	}
	var fly []flier
	alive := false
	part := func(x0, y0, x1, y1, a float64) {
		s.p.Quad(s.screen, [4]Vec{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}},
			[4]Vec{{x0 / s.W, y0 / s.H}, {x1 / s.W, y0 / s.H}, {x1 / s.W, y1 / s.H}, {x0 / s.W, y1 / s.H}}, Col{1, 1, 1, 1}.mul(a))
	}
	run := -1.0 // left end of a row of cells that are still whole
	for i := 0; i < cols*rows; i++ {
		x0, x1 := math.Floor(s.W*float64(i%cols)/cols), math.Floor(s.W*float64(i%cols+1)/cols)
		y0, y1 := math.Floor(s.H*float64(i/cols)/rows), math.Floor(s.H*float64(i/cols+1)/rows)
		c := Vec{(x0 + x1) / 2, (y0 + y1) / 2}
		dx, dy := c.X-s.impact.X, c.Y-s.impact.Y
		d := math.Hypot(dx, dy)
		fi := float64(i)
		tau := ts - 0.75*d/s.maxD() - 0.2*hash(fi)
		if tau < life {
			alive = true
		}
		if tau <= 0 && run < 0 {
			run = x0
		}
		if run >= 0 && (tau > 0 || i%cols == cols-1) {
			end := x0
			if tau <= 0 {
				end = x1
			}
			part(run, y0, end, y1, 1)
			run = -1
		}
		if tau > 0 && tau < fade {
			part(x0, y0, x1, y1, 1-tau/fade)
		}
		if tau <= 0 || tau >= life || hash(fi+50) > 0.15 {
			continue
		}
		k := tau / life
		side := 1 - 2*math.Floor(2*hash(fi+7))
		fly = append(fly, flier{
			x:    c.X + dx/(d+1)*0.3*H*tau + side*math.Sin(tau*5+fi)*2.5*u,
			y:    c.Y + dy/(d+1)*0.15*H*tau - (0.25+0.5*hash(fi+3))*H*tau*tau,
			size: (5 + 8*hash(fi+5)) * u * easeOut(tau/0.25),
			flap: 0.25 + 0.75*math.Abs(math.Cos(tau*(16+10*hash(fi+2))+fi)),
			rot:  side * (0.2 + 0.4*hash(fi+4)),
			a:    clamp01((1 - k) * 2.2),
		})
	}
	for _, f := range fly { // glows first: one texture per pass
		s.p.Sprite(s.as.glow, f.x, f.y, f.size*2.2, f.size*2.2, 0, light(colCyan, 0.35*f.a))
	}
	for _, f := range fly {
		s.p.Sprite(s.as.fly, f.x, f.y, f.size*f.flap, f.size, f.rot, Col{1, 1, 1, 1}.mul(f.a))
	}
	return !alive
}

// wave: water rises over the screen and takes the picture away.
func (s *LoginScene) wave(ts float64) bool {
	const dur, cols = 1.5, 48
	u := s.u
	p := clamp01(ts / dur)
	p = p * p * (3 - 2*p)
	bottom := math.Max(s.H, s.L.Y+s.L.H)
	band := 30 * u
	base := bottom + 8*u - (bottom+band+18*u)*p
	crest := func(x float64) float64 {
		k := x / s.L.H
		return base + 4.5*u*math.Sin(k*4.2+ts*4) + 1.8*u*math.Sin(k*11-ts*7)
	}
	xs, ys := make([]float64, cols+1), make([]float64, cols+1)
	whole := s.H // the part above the crest stays one piece
	for i := range xs {
		xs[i] = math.Floor(s.W * float64(i) / cols)
		ys[i] = crest(xs[i])
		whole = math.Min(whole, math.Floor(ys[i]))
	}
	if whole = math.Max(whole, 0); whole > 0 {
		s.p.Quad(s.screen, [4]Vec{{0, 0}, {s.W, 0}, {s.W, whole}, {0, whole}},
			[4]Vec{{0, 0}, {1, 0}, {1, whole / s.H}, {0, whole / s.H}}, Col{1, 1, 1, 1})
	}
	for i := 0; i < cols; i++ {
		a, b := math.Min(ys[i], s.H), math.Min(ys[i+1], s.H)
		if a <= whole && b <= whole {
			continue
		}
		a, b = math.Max(a, whole), math.Max(b, whole)
		s.p.Quad(s.screen, [4]Vec{{xs[i], whole}, {xs[i+1], whole}, {xs[i+1], b}, {xs[i], a}},
			[4]Vec{{xs[i] / s.W, whole / s.H}, {xs[i+1] / s.W, whole / s.H}, {xs[i+1] / s.W, b / s.H}, {xs[i] / s.W, a / s.H}}, Col{1, 1, 1, 1})
	}
	body := tint(RGB{20, 96, 190})
	const layers = 12
	for j := 0; j < layers; j++ { // the water thins out below the crest
		f := float64(j) / layers
		o0, o1 := band*f, band*(f+1.0/layers)
		col := solid(lerpRGB(body, colDeep, f), 0.85*math.Pow(1-f, 1.4))
		for i := 0; i < cols; i++ {
			s.p.Poly([]Vec{{xs[i], ys[i] + o0}, {xs[i+1], ys[i+1] + o0}, {xs[i+1], ys[i+1] + o1}, {xs[i], ys[i] + o1}}, col)
		}
	}
	for i := 0; i < cols; i++ {
		s.p.Line(Vec{xs[i], ys[i]}, Vec{xs[i+1], ys[i+1]}, 0.9*u, solid(colWhite, 0.9))
		s.p.Line(Vec{xs[i], ys[i] + 1.6*u}, Vec{xs[i+1], ys[i+1] + 1.6*u}, 0.5*u, light(colCyan, 0.7))
	}
	for i := 0; i < 110; i++ { // foam and spray
		fi := float64(i)
		x := hash(fi)*s.W + math.Sin(ts*2+fi)*2*u
		hop := math.Mod(hash(fi+3)+ts*(0.8+hash(fi+6)), 1)
		y := crest(x) - math.Sin(hop*math.Pi)*(2+9*hash(fi+8))*u
		sz := (1.5 + 3.5*hash(fi+5)) * u
		s.p.Sprite(s.as.glow, x, y, sz, sz, 0, light(colPale, 0.9*(1-0.6*hop)))
	}
	return ts >= dur
}

// clipX cuts a convex polygon to 0 <= x <= w.
func clipX(pts []Vec, w float64) []Vec {
	for _, side := range [2]float64{0, w} {
		in := func(p Vec) bool { return side == 0 && p.X >= 0 || side != 0 && p.X <= side }
		var out []Vec
		for i, a := range pts {
			b := pts[(i+1)%len(pts)]
			if in(a) {
				out = append(out, a)
			}
			if in(a) != in(b) {
				k := (side - a.X) / (b.X - a.X)
				out = append(out, Vec{side, a.Y + (b.Y-a.Y)*k})
			}
		}
		pts = out
	}
	return pts
}

// blades: slanted strips slide off up and down, the lock animation reversed.
func (s *LoginScene) blades(ts float64) bool {
	const n, step, dur = 9, 0.055, 0.6
	u, H := s.u, s.H
	slant := H * 0.45
	bw := (s.W + slant) / n
	alive := false
	for i := 0; i < n; i++ {
		k := clamp01((ts - step*math.Abs(float64(i)-n/2)) / dur)
		if k >= 1 {
			continue
		}
		alive = true
		m := k * k * k * 1.05
		if i%2 == 1 {
			m = -m
		}
		off := Vec{-slant * m, H * m}
		x := float64(i) * bw
		strip := clipX([]Vec{{x, 0}, {x + bw, 0}, {x + bw - slant, H}, {x - slant, H}}, s.W)
		at := func(p Vec) Vec { return Vec{p.X + off.X, p.Y + off.Y} }
		uv := func(p Vec) Vec { return Vec{p.X / s.W, p.Y / H} }
		for j := 1; j+1 < len(strip); j++ {
			a, b, c := strip[0], strip[j], strip[j+1]
			s.p.Tri(s.screen, at(a), at(b), at(c), uv(a), uv(b), uv(c), Col{1, 1, 1, 1})
		}
		g := clamp01(ts / 0.15)
		for _, e := range [2]float64{x, x + bw} {
			a, b := at(Vec{e, 0}), at(Vec{e - slant, H})
			s.p.Line(a, b, 2.4*u, light(colCyan, 0.35*g))
			s.p.Line(a, b, 0.5*u, solid(colWhite, 0.9*g))
		}
	}
	return !alive
}

func (s *LoginScene) maxD() float64 { return math.Hypot(s.W, s.H) / 2 }
