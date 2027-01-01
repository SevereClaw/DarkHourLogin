package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// IdleScene is the animated lock screen: a living night sky that loops until
// a key, click or mouse move ends it (then Windows asks for the password).
type IdleScene struct {
	*stage
	clock  func() time.Time
	gen    int // palette the stage was built with
	power  power
	seen   time.Time // last battery check
	flying bool      // the butterfly is on screen: needs the full frame rate
}

func NewIdleScene(r Renderer, tr TextRenderer, info Info, clock func() time.Time) *IdleScene {
	s := &IdleScene{stage: newStage(r, tr, info), clock: clock}
	s.noClock, s.gen = true, palGen
	return s
}

func (s *IdleScene) Release() { s.as.Release() }

const idleFly = 19.0 // a butterfly crosses the sky every idleFly seconds

func (s *IdleScene) Render(t float64) bool {
	now := s.clock()
	s.info.Now = now
	if refreshPalette(now); s.gen != palGen { // the theme follows the clock
		s.as.Release()
		s.stage = newStage(s.r, s.as.tr, s.info)
		s.noClock, s.gen = true, palGen
	}
	s.r.Clear()
	s.backdrop()
	s.moonPulse(0.35 + 0.2*math.Sin(t*0.7))
	s.water(t)
	s.motes(t)
	s.drift(t)
	s.flying = false
	if cfg.Butterfly {
		s.butterfly(math.Mod(t+idleFly-5, idleFly))
	}
	s.date(t)
	s.facts(t, now)
	if cfg.IdleClock {
		s.bigClock(t, now)
	}
	if cfg.IdleHint {
		s.hint(t)
	}
	if f := clamp01(1 - t/0.5); f > 0 && cfg.Flashes { // intro flash
		s.p.Image(nil, 0, 0, s.W, s.H, light(colPale, 0.35*f))
	}
	s.p.Flush()
	return false
}

// drift: the faint "MEMENTO MORI" ghost text slides across forever.
func (s *IdleScene) drift(t float64) {
	g := s.as.text(cfg.ghost(), int(26*s.u))
	span := s.L.W + float64(g.M.TW)
	x := s.L.X + s.L.W - math.Mod(t*3*s.u, span)
	s.text(g, x, s.L.Y+30*s.u, solid(colCyan, 0.05))
}

// bigClock draws HH:MM from single-character glyphs (bounded cache).
func (s *IdleScene) bigClock(t float64, now time.Time) {
	u := s.u
	a := easeOut(t / 0.6)
	px := int(20 * u)
	str := cfg.clock(now)
	x := s.L.X + 7*u - (1-a)*20*u
	y := s.L.Y + s.L.H - 36*u
	colon := 0.35 + 0.65*(0.5+0.5*math.Cos(t*math.Pi)) // 1 s blink
	for _, ch := range str {
		g := s.as.text(string(ch), px)
		ca := a
		if ch == ':' {
			ca *= colon
		}
		s.text(g, x+u, y+u, solid(colDeep, 0.85*ca))
		s.text(g, x, y, solid(colWhite, ca))
		x += float64(g.M.TW)
	}
	// cyan underline with a light sweeping along it
	x0, x1 := s.L.X+5*u, x+3*u
	by := y + 25*u
	w := (x1 - x0) * a
	s.p.Poly([]Vec{{x0 + u, by}, {x0 + w + u, by}, {x0 + w, by + 1.1*u}, {x0, by + 1.1*u}}, solid(colCyan, 0.95))
	sx := x0 + math.Mod(t*0.25, 1)*(x1-x0)
	s.p.Sprite(s.as.glow, sx, by+0.5*u, 14*u, 5*u, 0, light(colWhite, 0.35*a))
	if s.info.User != "" {
		g := s.as.text(strings.ToUpper(s.info.User), int(4.4*u))
		s.text(g, x0+2*u, by+2.4*u, solid(colWhite, 0.9*a))
	}
}

func (s *IdleScene) hint(t float64) {
	u := s.u
	g := s.as.text("PRESS ANY KEY", int(2.6*u))
	a := clamp01((t-1.5)/1) * (0.35 + 0.3*math.Sin(t*2))
	s.text(g, s.L.X+s.L.W-float64(g.M.TW)-5*u, s.L.Y+s.L.H-7*u, solid(colPale, a))
}

// butterfly: a glowing butterfly drifts across the sky along a wavy path.
func (s *IdleScene) butterfly(t float64) {
	const dur = 9.0
	if t < 0 || t > dur {
		return
	}
	s.flying = true
	u, L := s.u, s.L
	pos := func(t float64) Vec {
		k := t / dur
		return Vec{
			L.X - 10*u + (L.W+20*u)*k,
			L.Y + L.H*(0.5-0.25*k) + math.Sin(k*math.Pi*3)*L.H*0.06,
		}
	}
	// sparkle trail: spark n is born at n*dt and keeps its own offset, so the
	// trail stays in place behind the butterfly
	const dt, life = 0.06, 1.44
	for fk := math.Floor(t / dt); fk >= 0 && t-fk*dt < life; fk-- {
		age := t - fk*dt
		p := pos(fk * dt)
		p.X += (hash(fk) - 0.5) * 2 * u
		p.Y += (hash(fk+1)-0.5)*2*u + age*age*5*u
		s.p.Sprite(s.as.glow, p.X, p.Y, 2.5*u, 2.5*u, 0, light(colPale, 0.6*(1-age/life)))
	}
	p, q := pos(t), pos(t+0.05)
	ang := math.Atan2(q.Y-p.Y, q.X-p.X)
	flap := wingWidth(t * 2 * math.Pi * 1.8)
	sz := 7 * u
	s.p.Sprite(s.as.glow, p.X, p.Y, sz*3, sz*3, 0, light(colCyan, 0.55))
	s.p.Sprite(s.as.fly, p.X, p.Y, sz*flap, sz, (ang+math.Pi/2)*0.35, Col{1, 1, 1, 1})
}

type power struct {
	percent  int
	charging bool
	ok       bool // false: no battery
}

func (p power) String() string {
	if p.charging {
		return fmt.Sprintf("CHARGING   %d%%", p.percent)
	}
	return fmt.Sprintf("BATTERY   %d%%", p.percent)
}

// facts: weather and battery under the date box.
func (s *IdleScene) facts(t float64, now time.Time) {
	var lines []string
	if cfg.City != "" {
		if r, _ := weather.get(cfg.City, now); r != nil {
			lines = append(lines, r.String())
		}
	}
	if cfg.Battery {
		if s.seen.IsZero() || now.Sub(s.seen) > 20*time.Second {
			s.power, s.seen = batteryState(), now
		}
		if s.power.ok {
			lines = append(lines, s.power.String())
		}
	}
	u, L := s.u, s.L
	y := L.Y + 23.5*u
	if !cfg.Calendar {
		y = L.Y + 5*u
	}
	a := easeOut((t - 0.3) / 0.6)
	for _, line := range lines {
		g := s.as.text(line, int(3.3*u))
		s.text(g, L.X+L.W-5*u-float64(g.M.TW)+0.35*u, y+0.35*u, solid(colDeep, 0.8*a))
		s.text(g, L.X+L.W-5*u-float64(g.M.TW), y, solid(colWhite, 0.9*a))
		y += 5 * u
	}
}
