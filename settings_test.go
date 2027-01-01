package main

import (
	"strings"
	"testing"
	"time"
)

func TestSettingsRoundTrip(t *testing.T) {
	c := defaultSettings()
	c.Hue, c.LoginTitle, c.OnBoot, c.HotKey = 300, `С "возвращением"`, false, 0
	if got := parseSettings(c.encode()); got != c {
		t.Fatalf("got %+v, want %+v", got, c)
	}
}

func TestParseSettingsFallsBack(t *testing.T) {
	for _, s := range []string{"", "{broken", `{"Hue":"red"}`} {
		if got := parseSettings(s); got != defaultSettings() {
			t.Errorf("%q: got %+v", s, got)
		}
	}
	// settings saved by an older version keep defaults for new fields
	if got := parseSettings(`{"Hue":42}`); got.Hue != 42 || !got.OnUnlock || got.Speed != 100 {
		t.Errorf("partial: got %+v", got)
	}
}

func TestParseSettingsClamps(t *testing.T) {
	got := parseSettings(`{"Hue":9999,"Speed":0,"Shards":7,"Volume":-5,"Name":"a\u0000b` + strings.Repeat("я", 100) + `"}`)
	if got.Hue != 359 || got.Speed != 50 || got.Shards != 2 || got.Volume != 0 {
		t.Errorf("got %+v", got)
	}
	if r := []rune(got.Name); len(r) != maxText || r[1] != 'b' {
		t.Errorf("name %q", got.Name)
	}
}

func TestTintKeepsOriginalPalette(t *testing.T) {
	c := RGB{16, 52, 135}
	if got := tintTo(c, baseHue, 100); got != c {
		t.Errorf("default theme changed %v to %v", c, got)
	}
	for hue := 0; hue < 360; hue++ {
		for _, sat := range []int{0, 100, 130} {
			g := tintTo(c, hue, sat)
			for _, v := range []float64{g.R, g.G, g.B} {
				if v < -0.001 || v > 255.001 {
					t.Fatalf("hue %d sat %d: %v", hue, sat, g)
				}
			}
		}
	}
}

func TestTitleAtMidnight(t *testing.T) {
	c := defaultSettings()
	c.LoginTitle = "привет"
	midnight, noon := time.Date(2026, 1, 1, 0, 30, 0, 0, time.UTC), time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	if got := c.title(c.LoginTitle, defLoginTitle, midnight); got != "THE DARK HOUR" {
		t.Error(got)
	}
	if got := c.title(c.LoginTitle, defLoginTitle, noon); got != "ПРИВЕТ" {
		t.Error(got)
	}
	c.Midnight = false
	if got := c.title("  ", defLoginTitle, midnight); got != defLoginTitle {
		t.Error(got)
	}
}

type stubHost struct{ Host }

func (stubHost) Save()              {}
func (stubHost) EndEdit()           {}
func (stubHost) Profiles() string   { return "" }
func (stubHost) CaptureHotkey(bool) {}

func TestHotkeyCapture(t *testing.T) {
	defer applySettings(defaultSettings())
	l := NewLauncher(stubHost{}, nil)
	press := func(mod, vk uint32) string {
		l.capturing = true
		l.HotkeyPressed(mod, vk)
		return hotkeyName(cfg.HotMod, cfg.HotKey)
	}
	for _, c := range []struct {
		mod, vk uint32
		want    string
	}{
		{0, 'A', "Ctrl+Alt+L"},  // a bare letter must not become global
		{4, 'A', "Ctrl+Alt+L"},  // neither must Shift+letter
		{2, 0x11, "Ctrl+Alt+L"}, // only Ctrl so far
		{6, 0x78, "Ctrl+Shift+F9"},
		{0, 0x1B, "Ctrl+Shift+F9"}, // Esc cancels
		{0, 0x2E, ""},              // Del clears
		{0, 0x77, "F8"},
	} {
		if got := press(c.mod, c.vk); got != c.want {
			t.Errorf("mod %d vk %#x: %q, want %q", c.mod, c.vk, got, c.want)
		}
	}
}

type saverHost struct {
	stubHost
	minutes int
}

func (h *saverHost) Saver() bool           { return true }
func (h *saverHost) SaverMinutes() int     { return h.minutes }
func (h *saverHost) SetSaverMinutes(m int) { h.minutes = m }

func TestSaverSliderReachesNever(t *testing.T) {
	h := &saverHost{minutes: 10}
	l := NewLauncher(h, nil)
	l.k = 1
	l.setPage(pgLock)
	for i, w := range l.ws {
		if w.kind != wSlider {
			continue
		}
		l.drag = i
		b := sliderBox(w)
		l.dragTo(b.X + b.W)
		if h.minutes != saverNever {
			t.Errorf("right end: %d", h.minutes)
		}
		l.focus = i
		l.Key(keyLeft)
		if h.minutes != 60 {
			t.Errorf("one step back: %d", h.minutes)
		}
		return
	}
	t.Fatal("no slider")
}
