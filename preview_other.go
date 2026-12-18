//go:build !windows

// Preview renderer for development on non-Windows machines: writes PNG
// frames of both scenes composited over a fake desktop.
package main

import (
	"bufio"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

type pilText struct{ cache map[string]*Mask }

const pilScript = `
import sys
from PIL import Image, ImageDraw, ImageFont
s, px = sys.argv[1], int(sys.argv[2])
f = ImageFont.truetype("/usr/share/fonts/truetype/freefont/FreeSansBoldOblique.ttf", px)
l, t, r, b = f.getbbox(s)
pad = 2
w, h = r + pad*2 + px//2, int(px*1.25) + pad*2
im = Image.new("L", (w, h), 0)
ImageDraw.Draw(im).text((pad, pad), s, font=f, fill=255)
sys.stdout.write("%d %d %d %d\n" % (w, h, int(f.getlength(s)), pad)); sys.stdout.flush()
sys.stdout.buffer.write(im.tobytes())
`

func (p *pilText) Mask(s string, px int, italic bool) *Mask {
	key := s + "|" + strconv.Itoa(px)
	if m, ok := p.cache[key]; ok {
		return m
	}
	out, err := exec.Command("python3", "-c", pilScript, s, strconv.Itoa(px)).Output()
	if err != nil {
		panic(err)
	}
	r := bufio.NewReader(bytesReader(out))
	var m Mask
	line, _ := r.ReadString('\n')
	fmt.Sscanf(line, "%d %d %d %d", &m.W, &m.H, &m.TW, &m.Pad)
	m.A = make([]uint8, m.W*m.H)
	io.ReadFull(r, m.A)
	p.cache[key] = &m
	return &m
}

type byteR struct {
	b []byte
	i int
}

func (b *byteR) Read(p []byte) (int, error) {
	if b.i >= len(b.b) {
		return 0, fmt.Errorf("eof")
	}
	n := copy(p, b.b[b.i:])
	b.i += n
	return n, nil
}
func bytesReader(b []byte) *byteR { return &byteR{b: b} }

func fakeDesktop(w, h int) []uint32 {
	d := make([]uint32, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := uint32(60 + 80*x/w)
			g := uint32(110 + 60*y/h)
			b := uint32(90)
			if y > h-40 {
				r, g, b = 30, 30, 34
			}
			if (x/90)%3 == 0 && (y/90)%4 == 0 && x%90 < 60 && y%90 < 60 && x < 200 {
				r, g, b = 230, 200, 80
			}
			d[y*w+x] = 0xFF000000 | r<<16 | g<<8 | b
		}
	}
	return d
}

func save(c *Canvas, desk []uint32, path string) {
	img := image.NewRGBA(image.Rect(0, 0, c.W, c.H))
	for i, p := range c.Pix {
		d := desk[i]
		k := 255 - p>>24
		ch := func(sh uint) uint8 {
			v := p>>sh&255 + (d>>sh&255)*k/255
			return uint8(min(v, 255))
		}
		img.Pix[i*4] = ch(16)
		img.Pix[i*4+1] = ch(8)
		img.Pix[i*4+2] = ch(0)
		img.Pix[i*4+3] = 255
	}
	f, _ := os.Create(path)
	png.Encode(f, img)
	f.Close()
}

func main() {
	w, h := 1280, 720
	if len(os.Args) > 2 {
		w, _ = strconv.Atoi(os.Args[1])
		h, _ = strconv.Atoi(os.Args[2])
	}
	dir := "preview"
	os.MkdirAll(dir, 0o755)
	tr := &pilText{cache: map[string]*Mask{}}
	now := time.Now()
	info := Info{Now: now, User: "Makoto", Layout: Rect{0, 0, float64(w), float64(h)}}
	desk := fakeDesktop(w, h)
	out := NewCanvas(w, h)
	r := NewSoftRenderer(out)
	n := 0
	fps := 30.0
	if len(os.Args) > 3 && os.Args[3] == "idle" {
		idle := NewIdleScene(r, tr, info, func() time.Time { return now })
		for i, t := range []float64{0.2, 3, 7.5, 9, 30} {
			idle.Render(t)
			save(out, desk, filepath.Join(dir, fmt.Sprintf("idle%d.png", i)))
		}
		return
	}
	var total time.Duration
	lock := NewLockScene(r, tr, info)
	for t := 0.0; ; t += 1 / fps {
		st := time.Now()
		done := lock.Render(t)
		total += time.Since(st)
		save(out, desk, filepath.Join(dir, fmt.Sprintf("f%04d.png", n)))
		n++
		if done {
			break
		}
	}
	lockFrames := n
	lock.Release()
	login := NewLoginScene(r, tr, info)
	for t := 0.0; ; t += 1 / fps {
		st := time.Now()
		done := login.Render(t)
		total += time.Since(st)
		save(out, desk, filepath.Join(dir, fmt.Sprintf("f%04d.png", n)))
		n++
		if done || t > 6 {
			break
		}
	}
	for i := 0; i < 15; i++ { // a bit of desktop at the end
		r.Clear()
		save(out, desk, filepath.Join(dir, fmt.Sprintf("f%04d.png", n)))
		n++
	}
	fmt.Println("frames", n, "avg soft ms", total.Milliseconds()/int64(n))
	// soundtrack aligned with frames
	lt, gt := lockTrack(), loginTrack()
	mix := newTrack(float64(n)/fps + 1)
	mix.add(0, lt, 1)
	mix.add(float64(lockFrames)/fps, gt, 1)
	os.WriteFile(filepath.Join(dir, "audio.wav"), wav(mix, 0.85), 0o644)
	os.WriteFile(filepath.Join(dir, "lock.wav"), wav(lt, 0.85), 0o644)
	os.WriteFile(filepath.Join(dir, "login.wav"), wav(gt, 0.85), 0o644)
}
