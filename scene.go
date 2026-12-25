package main

import (
	"math"
	"math/rand"
	"time"
)

type Info struct {
	Now    time.Time
	User   string
	Layout Rect // primary monitor inside the canvas
}

type Scene interface {
	Render(t float64) (done bool)
	Release()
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
	litC := tint(RGB{235, 243, 255})
	darkC := tint(RGB{16, 34, 82})
	glowC := tint(RGB{110, 180, 255})
	for y := y0; y <= y1; y++ {
		dy := float64(y) + 0.5 - cy
		for x := x0; x <= x1; x++ {
			dx := float64(x) + 0.5 - cx
			d := math.Sqrt(dx*dx + dy*dy)
			idx := y*c.W + x
			if glow && d < gr {
				g := 1 - d/gr
				a := 0.38 * g * g * (0.25 + 0.75*illum) * alpha
				c.Pix[idx] = over(c.Pix[idx], pm(glowC, a))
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

// Backdrop is the static night sky (gradient, stars, shafts, moon, horizon).
type Backdrop struct {
	bg                *Canvas
	L                 Rect
	horizon           float64
	mx, my, mr, phase float64
	illum             float64
}

func backdropGeom(L Rect, now time.Time) *Backdrop {
	b := &Backdrop{L: L}
	b.horizon = L.Y + L.H*0.70
	b.phase = cfg.phase(now)
	b.illum = (1 - math.Cos(2*math.Pi*b.phase)) / 2
	b.mx, b.my, b.mr = L.X+L.W*0.70, L.Y+L.H*0.37, L.H*0.12
	return b
}

func NewBackdrop(w, h int, L Rect, now time.Time) *Backdrop {
	b := backdropGeom(L, now)
	b.bg = NewCanvas(w, h)
	c := b.bg
	if img := userPhoto(); img != nil {
		drawCover(c, img, L, float64(cfg.Dim)/100)
		return b
	}
	skyTop, skyLow := tint(RGB{2, 6, 24}), tint(RGB{16, 52, 135})
	seaTop, seaLow := tint(RGB{10, 44, 112}), tint(RGB{2, 9, 34})
	for y := 0; y < h; y++ {
		fy := float64(y)
		var col RGB
		if fy < b.horizon {
			f := clamp01((fy - L.Y) / (b.horizon - L.Y))
			col = lerpRGB(skyTop, skyLow, f*f)
		} else {
			f := clamp01((fy - b.horizon) / (L.Y + L.H - b.horizon))
			col = lerpRGB(seaTop, seaLow, math.Sqrt(f))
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
	drawMoon(c, b.mx, b.my, b.mr, b.phase, 1, true)
	c.Line(Vec{0, b.horizon}, Vec{float64(w), b.horizon}, math.Max(1, u*0.15), colPale, 0.55)
	return b
}
