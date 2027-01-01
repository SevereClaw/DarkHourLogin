package main

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShareCode(t *testing.T) {
	c := defaultSettings()
	c.Hue, c.LoginAnim, c.Ghost = 300, animWave, "МОРЕ"
	c.Name, c.City, c.HotKey, c.Volume, c.Image = "Секрет", "Москва", 'Q', 5, "bg-1.jpg"
	code := shareCode(Profile{"Моё", c.look()})
	t.Log(len(code), code)
	p, err := parseCode("  держи: " + code + "\nспасибо")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Моё" || p.Look.Hue != 300 || p.Look.LoginAnim != animWave || p.Look.Ghost != "МОРЕ" {
		t.Errorf("lost the look: %+v", p)
	}
	if p.Look.Name != "" || p.Look.City != "" || p.Look.HotKey != 'L' || p.Look.Volume != 80 || p.Look.Image != "" {
		t.Errorf("leaked personal settings: %+v", p.Look)
	}
	for _, bad := range []string{"", "привет", codePrefix, code[:len(code)/2], codePrefix + "!!!!"} {
		if _, err := parseCode(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestProfileKeepsPersonal(t *testing.T) {
	mine := defaultSettings()
	mine.Name, mine.HotKey, mine.Volume, mine.Flashes = "Я", 'Z', 10, false
	got := mine.withLook(defaultProfiles()[1].Look)
	if got.Name != "Я" || got.HotKey != 'Z' || got.Volume != 10 || got.Flashes || got.Hue != 140 {
		t.Errorf("%+v", got)
	}
	if got.look() != defaultProfiles()[1].Look {
		t.Error("an applied profile is not recognised as active")
	}
}

func TestProfilesStorage(t *testing.T) {
	ps := defaultProfiles()
	if got := parseProfiles(encodeProfiles(ps)); len(got) != len(ps) || got[2] != ps[2] {
		t.Errorf("%+v", got)
	}
	if got := parseProfiles("[]"); len(got) != 0 {
		t.Error("deleted built-in profiles came back")
	}
	for i := 0; len(ps) < maxProfiles; i++ {
		ps, _ = putProfile(ps, Profile{Name: strings.Repeat("x", i+1)})
	}
	if _, ok := putProfile(ps, Profile{Name: "ещё"}); ok {
		t.Error("no limit")
	}
	if got, ok := putProfile(ps, Profile{Name: "САКУРА"}); !ok || len(got) != maxProfiles {
		t.Error("same name must replace")
	}
}

func TestMediaNamesStayInside(t *testing.T) {
	for _, n := range []string{`bg-..\..\x.jpg`, "bg-/../x", "C:bg-1", "../bg-1.jpg", "other.jpg", "bg-1.jpg:s"} {
		if got := parseSettings(`{"Image":` + quote(n) + `}`).Image; got != "" {
			t.Errorf("%q -> %q", n, got)
		}
	}
	if got := parseSettings(`{"Image":"bg-1.jpg"}`).Image; got != "bg-1.jpg" {
		t.Error(got)
	}
}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"` }

func TestPhotoBackground(t *testing.T) {
	mediaDir = t.TempDir()
	defer applySettings(defaultSettings())
	img := image.NewRGBA(image.Rect(0, 0, 3000, 2000))
	for y := 0; y < 2000; y++ {
		for x := 0; x < 3000; x++ {
			img.Set(x, y, color.RGBA{uint8(x * 255 / 3000), 200, 0, 255})
		}
	}
	path := filepath.Join(t.TempDir(), "фото.png")
	f, _ := os.Create(path)
	png.Encode(f, img)
	f.Close()
	name, err := importPhoto(path)
	if err != nil {
		t.Fatal(err)
	}
	c := defaultSettings()
	c.Image, c.Dim = name, 50
	applySettings(c)
	if p := userPhoto(); p == nil || p.W < photoW || p.W > photoW+1 {
		t.Fatalf("stored size: %+v", p)
	}
	b := NewBackdrop(640, 360, Rect{0, 0, 640, 360}, time.Now()).bg
	left, right := b.Pix[180*640+5], b.Pix[180*640+634]
	if g := left >> 8 & 255; g < 95 || g > 104 { // 200 dimmed by half
		t.Errorf("green %d", g)
	}
	if l, r := left>>16&255, right>>16&255; l > 6 || r < 120 {
		t.Errorf("gradient %d..%d", l, r)
	}
	if _, err := importPhoto(os.Args[0]); err == nil {
		t.Error("imported something that is not a picture")
	}
	os.WriteFile(filepath.Join(mediaDir, "keep.txt"), nil, 0o644)
	pruneMedia(map[string]bool{})
	if left, _ := os.ReadDir(mediaDir); len(left) != 1 || left[0].Name() != "keep.txt" {
		t.Errorf("prune left %v", left)
	}
	photo.name = ""
	c.Image = "bg-gone.jpg"
	applySettings(c)
	if userPhoto() != nil {
		t.Error("missing file must fall back to the sky")
	}
}

func TestWAV(t *testing.T) {
	src := make([]float64, 2000)
	for i := range src {
		src[i] = 0.5
	}
	c, err := decodeWAV(encodeWAV(src, 22050, 2, 0.5))
	if err != nil || c.rate != 22050 || c.channels != 2 || len(c.s) != 2000 {
		t.Fatalf("%v %+v", err, c)
	}
	if c.s[10] < 0.249 || c.s[10] > 0.251 {
		t.Error(c.s[10])
	}
	good := encodeWAV(src, 22050, 2, 1)
	for n := range 60 { // cut files must not crash
		decodeWAV(good[:n])
	}
	if _, err := decodeWAV([]byte("ID3 this is an mp3 file, really")); err == nil {
		t.Error("accepted mp3")
	}
}

func TestWeather(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch {
		case r.URL.Path == "/geo" && r.FormValue("name") == "Казань":
			w.Write([]byte(`{"results":[{"name":"Kazan","latitude":55.78874,"longitude":49.12214}]}`))
		case r.URL.Path == "/geo":
			w.Write([]byte(`{"generationtime_ms":0.5}`))
		case r.FormValue("latitude") == "55.79" && r.FormValue("current") == "temperature_2m,weather_code":
			w.Write([]byte(`{"current":{"time":"2026-12-25T01:00","temperature_2m":-7.6,"weather_code":73}}`))
		default:
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	c := &weatherClient{geoURL: srv.URL + "/geo", wxURL: srv.URL + "/wx", http: srv.Client()}
	r, err := c.fetch("Казань")
	if err != nil || r.String() != "SNOW   -8°" {
		t.Fatalf("%v %v", r, err)
	}
	if _, err := c.fetch("Нетакого"); err != errNoCity {
		t.Error(err)
	}
	calls = 0
	now := time.Now()
	for _, s := range []string{"К", "Ка", "Каз"} { // typing
		c.get(s, now)
	}
	c.get("", now.Add(time.Hour))
	if c.busy || calls != 0 {
		t.Error("asked for an unfinished or empty city")
	}
}

func TestThemeFollowsClock(t *testing.T) {
	defer applySettings(defaultSettings())
	c := defaultSettings()
	c.AutoTheme = true
	applySettings(c)
	at := func(h int) (int, int) {
		refreshPalette(time.Date(2026, 5, 1, h, 0, 0, 0, time.Local))
		return palHue, palGen
	}
	noon, g1 := at(12)
	_, g2 := at(13)
	night, g3 := at(0)
	if noon != baseHue || night != 140 || g1 != g2 || g3 == g2 {
		t.Error(noon, night, g1, g2, g3)
	}
}

// recorder keeps the vertices instead of drawing them.
type recorder struct {
	*SoftRenderer
	vs []Vertex
}

func (r *recorder) Draw(_ Texture, vs []Vertex) { r.vs = append(r.vs, vs...) }

// Sparks behind the idle butterfly must not jump between frames.
func TestButterflyTrailIsSteady(t *testing.T) {
	r := &recorder{SoftRenderer: NewSoftRenderer(NewCanvas(8, 8))}
	s := &IdleScene{stage: &stage{r: r, as: &Assets{}, u: 7.2, L: Rect{0, 0, 1280, 720}}}
	s.p = &Painter{r: r}
	prev := map[int]Vec{}
	matched := 0
	for i := 0; i < 420; i++ {
		at := 1 + float64(i)/60
		r.vs = nil
		s.butterfly(at)
		s.p.Flush()
		newest, cur := int(math.Floor(at/0.06)), map[int]Vec{}
		for k := 0; k < len(r.vs)/6-2; k++ { // the last two are glow and body
			a, b := r.vs[k*6], r.vs[k*6+2]
			c := Vec{float64(a.X+b.X) / 2, float64(a.Y+b.Y) / 2}
			if p, ok := prev[newest-k]; ok {
				matched++
				if d := math.Hypot(c.X-p.X, c.Y-p.Y); d > 2.5 {
					t.Fatalf("t=%.2f: spark %d jumped %.1f px", at, newest-k, d)
				}
			}
			cur[newest-k] = c
		}
		prev = cur
	}
	if matched == 0 {
		t.Fatal("no sparks")
	}
}
