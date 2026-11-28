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
		q := over(desk[i], p)
		img.Pix[i*4] = uint8(q >> 16)
		img.Pix[i*4+1] = uint8(q >> 8)
		img.Pix[i*4+2] = uint8(q)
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
	if v := os.Getenv("PREVIEW_TIME"); v != "" {
		now, _ = time.Parse(time.RFC3339, v)
	}
	info := Info{Now: now, User: "Makoto", Layout: Rect{0, 0, float64(w), float64(h)}}
	desk := fakeDesktop(w, h)
	out := NewCanvas(w, h)
	n := 0
	fps := 30.0
	lock := NewLockScene(w, h, info, tr)
	for t := 0.0; ; t += 1 / fps {
		st := time.Now()
		done := lock.Render(out, t)
		if n == 0 {
			fmt.Println("lock frame ms", time.Since(st).Milliseconds())
		}
		save(out, desk, filepath.Join(dir, fmt.Sprintf("f%04d.png", n)))
		n++
		if done {
			break
		}
	}
	login := NewLoginScene(w, h, info, tr)
	for t := 0.0; ; t += 1 / fps {
		st := time.Now()
		done := login.Render(out, t)
		if t > loginShatterAt+0.3 && t < loginShatterAt+0.3+1/fps {
			fmt.Println("shatter frame ms", time.Since(st).Milliseconds())
		}
		save(out, desk, filepath.Join(dir, fmt.Sprintf("f%04d.png", n)))
		n++
		if done || t > 6 {
			break
		}
	}
	fmt.Println("frames", n)
}
