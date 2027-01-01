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
s, px, face = sys.argv[1], int(sys.argv[2]), sys.argv[3]
f = ImageFont.truetype(face, px)
l, t, r, b = f.getbbox(s)
pad = 2
w, h = r + pad*2 + px//2, int(px*1.25) + pad*2
im = Image.new("L", (w, h), 0)
ImageDraw.Draw(im).text((pad, pad), s, font=f, fill=255)
sys.stdout.write("%d %d %d %d\n" % (w, h, int(f.getlength(s)), pad)); sys.stdout.flush()
sys.stdout.buffer.write(im.tobytes())
`

func (p *pilText) Mask(s string, px int, italic bool) *Mask {
	if px < 4 {
		px = 4
	}
	face := "/usr/share/fonts/truetype/liberation/LiberationSans-Bold.ttf"
	if italic {
		face = "/usr/share/fonts/truetype/freefont/FreeSansBoldOblique.ttf"
	}
	key := s + "|" + strconv.Itoa(px) + "|" + strconv.FormatBool(italic)
	if m, ok := p.cache[key]; ok {
		return m
	}
	out, err := exec.Command("python3", "-c", pilScript, s, strconv.Itoa(px), face).Output()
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
	if len(os.Args) > 3 && os.Args[3] == "launcher" {
		launcherPreview(tr, dir)
		return
	}
	if len(os.Args) > 3 && os.Args[3] == "menu" {
		m := NewTrayMenu(&demoHost{autostart: true, saver: true, update: true}, tr)
		for i, hot := range []int{2, 5} {
			const k = 1.5
			c := NewCanvas(menuW*k, int(m.h*k))
			m.hot = hot
			m.Draw(c, k)
			save(c, fakeDesktop(c.W, c.H), filepath.Join(dir, fmt.Sprintf("menu%d.png", i)))
		}
		return
	}
	if len(os.Args) > 3 && os.Args[3] == "reveal" {
		revealPreview(r, tr, info, out, desk, dir)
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
	lt, gt := lockTrack(1), loginTrack(1, animShatter)
	mix := newTrack(float64(n)/fps + 1)
	mix.add(0, lt, 1)
	mix.add(float64(lockFrames)/fps, gt, 1)
	os.WriteFile(filepath.Join(dir, "audio.wav"), wav(mix, 0.85), 0o644)
	os.WriteFile(filepath.Join(dir, "lock.wav"), wav(lt, 0.85), 0o644)
	os.WriteFile(filepath.Join(dir, "login.wav"), wav(gt, 0.85), 0o644)
}

// demoHost stands in for Windows when the launcher is drawn on Linux.
type demoHost struct {
	autostart, saver, muted, update, cpu bool
	minutes                              int
}

func (h *demoHost) Save()                                    {}
func (h *demoHost) Autostart() bool                          { return h.autostart }
func (h *demoHost) SetAutostart(on bool)                     { h.autostart = on }
func (h *demoHost) Saver() bool                              { return h.saver }
func (h *demoHost) SetSaver(on bool)                         { h.saver = on }
func (h *demoHost) SaverMinutes() int                        { return h.minutes }
func (h *demoHost) SetSaverMinutes(m int)                    { h.minutes = m }
func (h *demoHost) Muted() bool                              { return h.muted }
func (h *demoHost) SetMuted(on bool)                         { h.muted = on }
func (h *demoHost) AutoUpdate() bool                         { return h.update }
func (h *demoHost) SetAutoUpdate(on bool)                    { h.update = on }
func (h *demoHost) ForceCPU() bool                           { return h.cpu }
func (h *demoHost) SetForceCPU(on bool)                      { h.cpu = on }
func (h *demoHost) PlayLogin()                               {}
func (h *demoHost) PlayLock()                                {}
func (h *demoHost) PlaySaver()                               {}
func (h *demoHost) SaveWallpaper()                           {}
func (h *demoHost) CheckUpdate()                             {}
func (h *demoHost) UserName() string                         { return "Makoto" }
func (h *demoHost) CaptureHotkey(bool)                       {}
func (h *demoHost) HotkeyOK() bool                           { return true }
func (h *demoHost) EditText(Rect, int, string, func(string)) {}
func (h *demoHost) PickFile(_, _, _ string) string           { return "" }
func (h *demoHost) Copy(string) bool                         { return true }
func (h *demoHost) Paste() string                            { return "" }
func (h *demoHost) Profiles() string                         { return "" }
func (h *demoHost) SaveProfiles(string)                      {}
func (h *demoHost) EndEdit()                                 {}

func batteryState() power { return power{percent: 80, ok: true} }

// launcherPreview saves a picture of every launcher page.
func launcherPreview(tr TextRenderer, dir string) {
	c := NewCanvas(launcherW, launcherH)
	desk := make([]uint32, len(c.Pix))
	l := NewLauncher(&demoHost{autostart: true, saver: true, update: true, minutes: 10}, tr)
	l.Resize(c, 1)
	for i := range pageNames {
		l.setPage(i)
		l.pv.since = time.Now().Add(-1200 * time.Millisecond)
		l.Frame()
		save(c, desk, filepath.Join(dir, fmt.Sprintf("launcher%d.png", i)))
	}
}

// revealPreview saves key frames of every way to open the desktop.
func revealPreview(r Renderer, tr TextRenderer, info Info, out *Canvas, desk []uint32, dir string) {
	for anim := animShatter; anim < animRandom; anim++ {
		c := defaultSettings()
		c.LoginAnim = anim
		applySettings(c)
		sc := NewLoginScene(r, tr, info)
		for i, t := range []float64{1.45, 1.7, 1.95, 2.2, 2.5, 2.8} {
			sc.Render(t)
			save(out, desk, filepath.Join(dir, fmt.Sprintf("reveal%d_%d.png", anim, i)))
		}
		t, worst := loginShatter, time.Duration(0)
		for done := false; !done; t += 1.0 / 60 {
			st := time.Now()
			done = sc.Render(t)
			worst = max(worst, time.Since(st))
		}
		fmt.Printf("anim %d ends at %.2f s, slowest frame %v\n", anim, t, worst)
		sc.Release()
	}
}
