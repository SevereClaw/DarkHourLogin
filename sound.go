package main

// Procedural sound effects (all original, synthesized at startup).

import (
	"encoding/binary"
	"math"
	"math/rand"
)

const sampleRate = 44100

type track []float64

func newTrack(sec float64) track { return make(track, int(sec*sampleRate)) }

func (t track) add(at float64, s []float64, gain float64) {
	o := int(at * sampleRate)
	for i, v := range s {
		if j := o + i; j >= 0 && j < len(t) {
			t[j] += v * gain
		}
	}
}

// score places sounds at scene times, following the animation speed.
type score struct {
	track
	speed float64
}

// newScore: sec is when the last sound starts, tail how long it rings.
func newScore(sec, tail, speed float64) score { return score{newTrack(sec/speed + tail), speed} }

func (s score) add(at float64, snd []float64, gain float64) { s.track.add(at/s.speed, snd, gain) }

func n(sec float64) int { return int(sec * sampleRate) }

// biquad band/high/low pass (RBJ)
type biquad struct{ b0, b1, b2, a1, a2, x1, x2, y1, y2 float64 }

func newBiquad(kind string, f, q float64) *biquad {
	w := 2 * math.Pi * f / sampleRate
	cs, sn := math.Cos(w), math.Sin(w)
	al := sn / (2 * q)
	var b0, b1, b2 float64
	switch kind {
	case "lp":
		b0, b1, b2 = (1-cs)/2, 1-cs, (1-cs)/2
	case "hp":
		b0, b1, b2 = (1+cs)/2, -(1 + cs), (1+cs)/2
	default: // bp
		b0, b1, b2 = al, 0, -al
	}
	a0 := 1 + al
	return &biquad{b0: b0 / a0, b1: b1 / a0, b2: b2 / a0, a1: -2 * cs / a0, a2: (1 - al) / a0}
}

func (b *biquad) set(kind string, f, q float64) {
	nb := newBiquad(kind, f, q)
	b.b0, b.b1, b.b2, b.a1, b.a2 = nb.b0, nb.b1, nb.b2, nb.a1, nb.a2
}

func (b *biquad) step(x float64) float64 {
	y := b.b0*x + b.b1*b.x1 + b.b2*b.x2 - b.a1*b.y1 - b.a2*b.y2
	b.x2, b.x1, b.y2, b.y1 = b.x1, x, b.y1, y
	return y
}

// whoosh: band-passed noise sweeping from f0 to f1 with a smooth swell.
func whoosh(rng *rand.Rand, dur, f0, f1 float64) []float64 {
	out := make([]float64, n(dur))
	bp := newBiquad("bp", f0, 1.2)
	for i := range out {
		p := float64(i) / float64(len(out))
		if i%64 == 0 {
			bp.set("bp", f0*math.Pow(f1/f0, p), 1.2)
		}
		env := math.Pow(math.Sin(math.Pi*math.Pow(p, 0.6)), 2)
		out[i] = bp.step(rng.Float64()*2-1) * env * 2.5
	}
	return out
}

// thump: sine with fast pitch drop and click.
func thump(dur, f0, f1 float64) []float64 {
	out := make([]float64, n(dur))
	ph := 0.0
	for i := range out {
		t := float64(i) / sampleRate
		f := f1 + (f0-f1)*math.Exp(-t*18)
		ph += 2 * math.Pi * f / sampleRate
		env := math.Exp(-t*7) * math.Min(1, t*400)
		out[i] = math.Sin(ph) * env
	}
	return out
}

// metallic inharmonic "shing".
func shing(dur, base float64) []float64 {
	out := make([]float64, n(dur))
	parts := []float64{1, 1.58, 2.36, 3.33, 4.1}
	for i := range out {
		t := float64(i) / sampleRate
		v := 0.0
		for k, p := range parts {
			v += math.Sin(2*math.Pi*base*p*t+float64(k)) * math.Exp(-t*(3+float64(k)*1.5)) / float64(k+1)
		}
		out[i] = v * math.Min(1, t*300) * 0.6
	}
	return out
}

// bell: soft struck bell.
func bell(dur, f float64) []float64 {
	out := make([]float64, n(dur))
	parts := [][2]float64{{1, 1}, {2.0, 0.5}, {2.76, 0.35}, {5.4, 0.15}, {8.93, 0.08}}
	for i := range out {
		t := float64(i) / sampleRate
		v := 0.0
		for k, p := range parts {
			v += math.Sin(2*math.Pi*f*p[0]*t) * p[1] * math.Exp(-t*(1.6+float64(k)*1.2))
		}
		out[i] = v * math.Min(1, t*200)
	}
	return out
}

// ping: tiny glass tinkle.
func ping(f, dur float64) []float64 {
	out := make([]float64, n(dur))
	for i := range out {
		t := float64(i) / sampleRate
		e := math.Exp(-t / dur * 5)
		out[i] = (math.Sin(2*math.Pi*f*t) + 0.4*math.Sin(2*math.Pi*f*2.71*t)) * e * math.Min(1, t*2000)
	}
	return out
}

// noiseBurst: high-passed noise with exponential decay (glass break body).
func noiseBurst(rng *rand.Rand, dur, hp, decay float64) []float64 {
	out := make([]float64, n(dur))
	h := newBiquad("hp", hp, 0.7)
	for i := range out {
		t := float64(i) / sampleRate
		out[i] = h.step(rng.Float64()*2-1) * math.Exp(-t*decay) * math.Min(1, t*3000)
	}
	return out
}

// pad: soft chord with vibrato.
func pad(dur, attack, release float64, freqs ...float64) []float64 {
	out := make([]float64, n(dur))
	for i := range out {
		t := float64(i) / sampleRate
		v := 0.0
		for k, f := range freqs {
			vib := 1 + 0.003*math.Sin(2*math.Pi*(4.5+float64(k)*0.3)*t)
			v += math.Sin(2*math.Pi*f*vib*t) + 0.3*math.Sin(2*math.Pi*f*2.003*t)
		}
		env := math.Min(1, t/attack) * math.Min(1, (dur-t)/release)
		out[i] = v / float64(len(freqs)) * env
	}
	return out
}

// reverb: small Schroeder reverb.
func reverb(x track, mix float64) track {
	combs := []int{1116, 1188, 1277, 1356}
	out := make(track, len(x))
	for _, d := range combs {
		buf := make([]float64, d)
		lp, idx := 0.0, 0
		for i, v := range x {
			y := buf[idx]
			lp = y*0.75 + lp*0.25
			buf[idx] = v + lp*0.82
			idx = (idx + 1) % d
			out[i] += y / float64(len(combs))
		}
	}
	for _, d := range []int{556, 441} {
		buf := make([]float64, d)
		idx := 0
		for i, v := range out {
			b := buf[idx]
			y := -v + b
			buf[idx] = v + b*0.5
			idx = (idx + 1) % d
			out[i] = y
		}
	}
	for i := range out {
		out[i] = x[i]*(1-mix) + out[i]*mix*2
	}
	return out
}

func lockTrack(speed float64) track {
	rng := rand.New(rand.NewSource(1))
	t := newScore(1.0, 1.8, speed)
	for i := 0; i < 9; i++ {
		t.add(float64(i)*0.05, whoosh(rng, 0.42/speed, 3500, 500), 0.32)
	}
	t.add(0.5, thump(0.5, 140, 45), 0.55)
	t.add(0.78, noiseBurst(rng, 0.25, 6000, 25), 0.15)
	for i := 0; i < 13; i++ {
		t.add(0.82+0.035*float64(i), noiseBurst(rng, 0.03, 3000, 160), 0.18)
	}
	t.add(0.82, shing(1.4, 1480), 0.3)
	t.add(0.82, thump(0.6, 110, 40), 0.6)
	t.add(1.0, pad(1.8, 0.4, 0.8, 55, 82.41, 110, 164.8), 0.35)
	return reverb(t.track, 0.28)
}

func loginTrack(speed float64, anim int) track {
	rng := rand.New(rand.NewSource(2))
	t := newScore(1.6, 2.0, speed)
	t.add(0, pad(1.5/speed, 0.5/speed, 0.25, 220, 261.63, 329.63, 493.88), 0.22)
	t.add(0, pad(1.5/speed, 0.8/speed, 0.25, 1760, 2637), 0.05)
	t.add(0.15, bell(2.2, 880), 0.22)
	for i := 0; i < 40; i++ { // butterfly sparkles
		at := 0.1 + rng.Float64()*1.2
		t.add(at, ping(3000+rng.Float64()*5000, 0.08+rng.Float64()*0.1), 0.05)
	}
	t.add(0.85, whoosh(rng, 0.55/speed, 400, 5000), 0.3) // rising tension
	switch anim {
	case animButterflies:
		swarmSound(t, rng)
	case animWave:
		waveSound(t, rng)
	case animBlades:
		bladesSound(t, rng)
	default:
		glassSound(t, rng)
	}
	t.add(1.6, pad(1.9, 0.6, 1.0, 440, 659.25, 987.77), 0.08)
	return reverb(t.track, 0.3)
}

func glassSound(t score, rng *rand.Rand) {
	t.add(1.35, noiseBurst(rng, 0.05, 2500, 120), 0.6)
	for i := 0; i < 25; i++ { // crackle
		t.add(1.35+rng.Float64()*0.15, noiseBurst(rng, 0.01, 4000, 400), 0.25)
	}
	t.add(1.5, noiseBurst(rng, 1.0, 1800, 5.5), 0.45)
	t.add(1.5, noiseBurst(rng, 0.4, 5000, 12), 0.35)
	t.add(1.5, thump(0.8, 90, 32), 0.75)
	for i := 0; i < 140; i++ { // falling glass
		at := 1.5 + math.Pow(rng.Float64(), 2)*1.4
		t.add(at, ping(2500+rng.Float64()*7000, 0.05+rng.Float64()*0.2), 0.09*(1-(at-1.5)/1.6))
	}
}

func swarmSound(t score, rng *rand.Rand) {
	t.add(1.35, bell(2, 1318.5), 0.3)
	t.add(1.45, whoosh(rng, 1.3, 900, 3800), 0.25)
	for i := 0; i < 70; i++ { // wings
		t.add(1.5+rng.Float64()*1.3, whoosh(rng, 0.05+rng.Float64()*0.06, 1800, 900), 0.12)
	}
	for i := 0; i < 90; i++ { // rising sparkles
		k := rng.Float64()
		t.add(1.45+k*1.4, ping(2200+4500*k+rng.Float64()*1200, 0.1+rng.Float64()*0.2), 0.07)
	}
}

func waveSound(t score, rng *rand.Rand) {
	t.add(1.35, thump(0.7, 80, 34), 0.45)
	t.add(1.4, whoosh(rng, 1.9, 260, 900), 0.7)
	t.add(1.55, whoosh(rng, 1.7, 900, 3200), 0.4)
	for i := 0; i < 60; i++ { // drops
		t.add(1.7+rng.Float64()*1.4, ping(700+rng.Float64()*1600, 0.05+rng.Float64()*0.07), 0.06)
	}
}

func bladesSound(t score, rng *rand.Rand) {
	t.add(1.35, shing(1.2, 1660), 0.35)
	t.add(1.5, thump(0.6, 120, 42), 0.6)
	for i := 0; i < 5; i++ {
		t.add(1.5+float64(i)*0.055, whoosh(rng, 0.55, 700, 4200), 0.4)
	}
	t.add(2.1, noiseBurst(rng, 0.3, 6000, 18), 0.15)
}

// wav encodes a mono track, normalized to peak.
func wav(x track, peak float64) []byte {
	m := 1e-9
	for _, v := range x {
		m = math.Max(m, math.Abs(v))
	}
	return encodeWAV(x, sampleRate, 1, peak/m)
}

// encodeWAV writes 16-bit samples scaled by k with a short fade at the end.
func encodeWAV(x []float64, rate, channels int, k float64) []byte {
	data := make([]byte, 44+len(x)*2)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(36+len(x)*2))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], uint16(channels))
	binary.LittleEndian.PutUint32(data[24:], uint32(rate))
	binary.LittleEndian.PutUint32(data[28:], uint32(rate*channels*2))
	binary.LittleEndian.PutUint16(data[32:], uint16(channels*2))
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], uint32(len(x)*2))
	fade := int(0.02*float64(rate)) * channels
	for i, v := range x {
		s := v * k
		if r := len(x) - i; r < fade {
			s *= float64(r) / float64(fade)
		}
		binary.LittleEndian.PutUint16(data[44+i*2:], uint16(int16(math.Max(-1, math.Min(1, s))*32767)))
	}
	return data
}
