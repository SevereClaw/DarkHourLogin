package main

// The user's own background picture and sounds. Files are copied into the
// program's data folder, so settings survive moving or deleting the original.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
)

const (
	photoW, photoH = 2560, 1600 // stored pictures are reduced to this
	maxSoundSec    = 30
)

// mediaDir is set by the platform before settings are loaded.
var mediaDir string

// cleanMedia accepts only names that saveMedia makes: settings can come from
// outside and must not point at other files.
func cleanMedia(name, prefix string) string {
	if !strings.HasPrefix(name, prefix) || filepath.Base(name) != name || strings.ContainsAny(name, `/\:`) {
		return ""
	}
	return name
}

func saveMedia(prefix, ext string, data []byte) (string, error) {
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s%08x%s", prefix, crc32.ChecksumIEEE(data), ext)
	return name, os.WriteFile(filepath.Join(mediaDir, name), data, 0o644)
}

// pruneMedia removes our copies that no settings use any more.
func pruneMedia(used map[string]bool) {
	files, _ := os.ReadDir(mediaDir)
	for _, f := range files {
		n := f.Name()
		if (cleanMedia(n, "bg-") != "" || cleanMedia(n, "snd-") != "") && !used[n] {
			os.Remove(filepath.Join(mediaDir, n))
		}
	}
}

// ---------- picture ----------

func importPhoto(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	head, _, err := image.DecodeConfig(f)
	if err != nil {
		return "", errors.New("нужна картинка JPG, PNG или GIF")
	}
	if head.Width*head.Height > 120e6 {
		return "", errors.New("картинка слишком большая")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	src, _, err := image.Decode(f)
	if err != nil {
		return "", errors.New("картинка повреждена")
	}
	c := canvasOf(src)
	k := math.Max(photoW/float64(c.W), photoH/float64(c.H))
	if k < 1 {
		c = resample(c, max(1, int(float64(c.W)*k)), max(1, int(float64(c.H)*k)))
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, rgbaOf(c), &jpeg.Options{Quality: 92}); err != nil {
		return "", err
	}
	return saveMedia("bg-", ".jpg", b.Bytes())
}

func canvasOf(src image.Image) *Canvas {
	r := src.Bounds()
	img := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(img, img.Bounds(), image.Black, image.Point{}, draw.Src)
	draw.Draw(img, img.Bounds(), src, r.Min, draw.Over)
	c := NewCanvas(r.Dx(), r.Dy())
	for i := range c.Pix {
		p := img.Pix[i*4:]
		c.Pix[i] = 0xFF000000 | uint32(p[0])<<16 | uint32(p[1])<<8 | uint32(p[2])
	}
	return c
}

func rgbaOf(c *Canvas) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, c.W, c.H))
	for i, p := range c.Pix {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = uint8(p>>16), uint8(p>>8), uint8(p), 255
	}
	return img
}

// halve averages 2x2 blocks, so strong reductions stay smooth.
func halve(c *Canvas) *Canvas {
	o := NewCanvas(c.W/2, c.H/2)
	for y := 0; y < o.H; y++ {
		a, b := c.Pix[2*y*c.W:], c.Pix[(2*y+1)*c.W:]
		for x := 0; x < o.W; x++ {
			p := [4]uint32{a[2*x], a[2*x+1], b[2*x], b[2*x+1]}
			var rb, g uint32
			for _, v := range p {
				rb += v & 0xFF00FF
				g += v >> 8 & 0xFF
			}
			o.Pix[y*o.W+x] = 0xFF000000 | rb>>2&0xFF00FF | g>>2<<8
		}
	}
	return o
}

func shrinkFor(c *Canvas, w, h float64) *Canvas {
	for float64(c.W) >= 2*w && float64(c.H) >= 2*h && c.W > 1 && c.H > 1 {
		c = halve(c)
	}
	return c
}

func resample(c *Canvas, w, h int) *Canvas {
	c = shrinkFor(c, float64(w), float64(h))
	o := NewCanvas(w, h)
	drawCover(o, c, Rect{0, 0, float64(w), float64(h)}, 0)
	return o
}

// drawCover fills dst with src covering L; other monitors repeat the picture.
func drawCover(dst, src *Canvas, L Rect, dim float64) {
	src = shrinkFor(src, L.W, L.H)
	k := math.Max(L.W/float64(src.W), L.H/float64(src.H))
	ox, oy := (float64(src.W)-L.W/k)/2, (float64(src.H)-L.H/k)/2
	wrap := func(v, size float64) float64 { return v - math.Floor(v/size)*size }
	light := uint32((1 - dim) * 256)
	Parallel(dst.Bands(numWorkers()), func(b *Raster) {
		for y := b.Y0; y < b.Y1; y++ {
			sy := oy + wrap(float64(y)+0.5-L.Y, L.H)/k - 0.5
			y0 := min(max(int(math.Floor(sy)), 0), src.H-1)
			y1 := min(y0+1, src.H-1)
			fy := uint32(clamp01(sy-float64(y0)) * 256)
			r0, r1 := src.Pix[y0*src.W:], src.Pix[y1*src.W:]
			for x := 0; x < dst.W; x++ {
				sx := ox + wrap(float64(x)+0.5-L.X, L.W)/k - 0.5
				x0 := min(max(int(math.Floor(sx)), 0), src.W-1)
				x1 := min(x0+1, src.W-1)
				fx := uint32(clamp01(sx-float64(x0)) * 256)
				p := uint32(0xFF000000)
				for _, sh := range [3]uint{0, 8, 16} {
					top := (r0[x0]>>sh&255)*(256-fx) + (r0[x1]>>sh&255)*fx
					bot := (r1[x0]>>sh&255)*(256-fx) + (r1[x1]>>sh&255)*fx
					p |= (top>>8*(256-fy) + bot>>8*fy) >> 8 * light >> 8 << sh
				}
				dst.Pix[y*dst.W+x] = p
			}
		}
	})
}

var photo struct { // the decoded background; UI thread only
	name string
	c    *Canvas
}

// userPhoto returns the chosen background or nil when there is none.
func userPhoto() *Canvas {
	if photo.name != cfg.Image {
		photo.name, photo.c = cfg.Image, nil
		if cfg.Image != "" {
			if data, err := os.ReadFile(filepath.Join(mediaDir, cfg.Image)); err == nil {
				if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
					photo.c = canvasOf(img)
				}
			}
		}
	}
	return photo.c
}

// ---------- sound ----------

type clip struct {
	rate, channels int
	s              []float64 // interleaved
}

func importSound(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if st.Size() > 64<<20 {
		return "", errors.New("файл слишком большой")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	c, err := decodeWAV(data)
	if err != nil {
		return "", err
	}
	if len(c.s) > maxSoundSec*c.rate*c.channels {
		return "", fmt.Errorf("звук длиннее %d секунд", maxSoundSec)
	}
	return saveMedia("snd-", ".wav", data)
}

var errWAV = errors.New("нужен обычный файл WAV")

func decodeWAV(b []byte) (clip, error) {
	var c clip
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return c, errWAV
	}
	var format, bits int
	for p := 12; p+8 <= len(b); {
		id, size := string(b[p:p+4]), int(binary.LittleEndian.Uint32(b[p+4:]))
		p += 8
		body := b[p:min(len(b), p+size)]
		switch id {
		case "fmt ":
			if len(body) < 16 {
				return c, errWAV
			}
			format = int(binary.LittleEndian.Uint16(body))
			c.channels = int(binary.LittleEndian.Uint16(body[2:]))
			c.rate = int(binary.LittleEndian.Uint32(body[4:]))
			bits = int(binary.LittleEndian.Uint16(body[14:]))
			if format == 0xFFFE && len(body) >= 26 { // extensible: the real format is in the GUID
				format = int(binary.LittleEndian.Uint16(body[24:]))
			}
		case "data":
			if c.channels < 1 || c.channels > 2 || c.rate < 4000 || c.rate > 192000 {
				return c, errWAV
			}
			n := bits / 8
			var get func(v []byte) float64
			switch {
			case format == 1 && bits == 8:
				get = func(v []byte) float64 { return (float64(v[0]) - 128) / 128 }
			case format == 1 && bits == 16:
				get = func(v []byte) float64 { return float64(int16(binary.LittleEndian.Uint16(v))) / 32768 }
			case format == 1 && bits == 24:
				get = func(v []byte) float64 {
					return float64(int32(uint32(v[0])<<8|uint32(v[1])<<16|uint32(v[2])<<24)) / (1 << 31)
				}
			case format == 1 && bits == 32:
				get = func(v []byte) float64 { return float64(int32(binary.LittleEndian.Uint32(v))) / (1 << 31) }
			case format == 3 && bits == 32:
				get = func(v []byte) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(v))) }
			default:
				return c, errWAV
			}
			frames := len(body) / (n * c.channels)
			c.s = make([]float64, frames*c.channels)
			for i := range c.s {
				c.s[i] = get(body[i*n:])
			}
			if frames == 0 {
				return c, errWAV
			}
			return c, nil
		}
		p += size + size&1
	}
	return c, errWAV
}

// userSound loads a chosen sound at the given volume; nil means "use ours".
func userSound(name string, volume float64) []byte {
	if name == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(mediaDir, name))
	if err != nil {
		return nil
	}
	c, err := decodeWAV(data)
	if err != nil {
		return nil
	}
	return encodeWAV(c.s, c.rate, c.channels, volume)
}
