package main

import (
	"encoding/json"
	"math"
	"strings"
	"time"
	"unicode"
)

// version is set by CI: -ldflags "-X main.version=v1.0.N"
var version = "dev"

// Settings is everything the user can customize about the scenes. It is
// stored as one JSON string, so the screen saver process reads the same data.
type Settings struct {
	Hue int // accent hue, 0..359
	Sat int // colour strength, percent

	AutoTheme bool   // colours follow the time of day instead
	Image     string // own background, a file in mediaDir
	Dim       int    // how much to darken it, percent

	FullMoon bool
	Calendar bool

	Name       string // empty = Windows user name
	LoginTitle string // empty = default
	LockTitle  string
	Ghost      string
	Midnight   bool // "THE DARK HOUR" between 00:00 and 01:00

	LoginAnim int // anim*
	Speed     int // percent
	Shards    int // 0 few, 1 normal, 2 many
	Butterfly bool
	Motes     bool
	Flashes   bool
	OnBoot    bool
	OnUnlock  bool

	Clock12   bool
	IdleClock bool
	IdleHint  bool
	Battery   bool
	City      string // weather, empty = off

	Volume     int    // percent
	LoginSound string // own sounds, files in mediaDir
	LockSound  string

	HotMod uint32 // MOD_* flags
	HotKey uint32 // virtual key, 0 = off
}

// ways the login scene opens the desktop
const (
	animShatter = iota
	animButterflies
	animWave
	animBlades
	animRandom
)

const (
	baseHue = 198 // hue of the original cyan accent
	maxText = 28
)

func defaultSettings() Settings {
	return Settings{
		Hue: baseHue, Sat: 100, Dim: 30,
		Calendar: true, Midnight: true,
		Speed: 100, Shards: 1, Butterfly: true, Motes: true, Flashes: true,
		OnBoot: true, OnUnlock: true,
		IdleClock: true, IdleHint: true,
		Volume: 80,
		HotMod: 1 | 2, HotKey: 'L', // Ctrl+Alt+L
	}
}

func parseSettings(s string) Settings {
	c := defaultSettings()
	if json.Unmarshal([]byte(s), &c) != nil {
		c = defaultSettings()
	}
	c.normalize()
	return c
}

func (c Settings) encode() string {
	b, _ := json.Marshal(c)
	return string(b)
}

func (c *Settings) normalize() {
	c.Hue = min(max(c.Hue, 0), 359)
	c.Sat = min(max(c.Sat, 0), 130)
	c.Speed = min(max(c.Speed, 50), 200)
	c.Shards = min(max(c.Shards, 0), 2)
	c.Volume = min(max(c.Volume, 0), 100)
	c.Dim = min(max(c.Dim, 0), 80)
	c.LoginAnim = min(max(c.LoginAnim, 0), animRandom)
	c.Image = cleanMedia(c.Image, "bg-")
	c.LoginSound, c.LockSound = cleanMedia(c.LoginSound, "snd-"), cleanMedia(c.LockSound, "snd-")
	for _, s := range []*string{&c.Name, &c.LoginTitle, &c.LockTitle, &c.Ghost, &c.City} {
		*s = cleanText(*s)
	}
}

func cleanText(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > maxText {
		s = string(r[:maxText])
	}
	return s
}

func orDefault(s, def string) string {
	if s = strings.TrimSpace(s); s == "" {
		return def
	}
	return strings.ToUpper(s)
}

const (
	defLoginTitle = "WELCOME BACK"
	defLockTitle  = "SEE YOU LATER"
	defGhost      = "MEMENTO MORI"
)

func (c *Settings) ghost() string { return orDefault(c.Ghost, defGhost) }

func (c *Settings) title(custom, def string, now time.Time) string {
	if c.Midnight && now.Hour() == 0 {
		return "THE DARK HOUR"
	}
	return orDefault(custom, def)
}

func (c *Settings) clock(now time.Time) string {
	if c.Clock12 {
		return now.Format("3:04")
	}
	return now.Format("15:04")
}

func (c *Settings) phase(now time.Time) float64 {
	if c.FullMoon {
		return 0.5
	}
	return moonPhase(now)
}

func (c *Settings) speed() float64 { return float64(c.Speed) / 100 }

// ---------- palette ----------

var (
	cfg = defaultSettings()

	colWhite, colCyan, colDeep, colPale RGB

	// the palette in use; palGen changes with it, so running scenes and the
	// launcher know when to rebuild
	palHue, palSat, palGen int
)

func init() { applySettings(cfg) }

// applySettings makes c current. UI thread only: scenes read cfg while drawing.
func applySettings(c Settings) {
	cfg = c
	palGen = 0
	refreshPalette(time.Now())
}

// autoTheme is the hour's palette: green Dark Hour at midnight, violet
// night, rose dawn, the original blue by day, golden sunset, indigo evening.
func autoTheme(now time.Time) (hue, sat int) {
	switch h := now.Hour(); {
	case h == 0:
		return 140, 85
	case h < 5:
		return 268, 80
	case h < 8:
		return 328, 85
	case h < 17:
		return baseHue, 100
	case h < 20:
		return 32, 95
	default:
		return 226, 95
	}
}

var palStamp int

func refreshPalette(now time.Time) {
	h, s := cfg.Hue, cfg.Sat
	if cfg.AutoTheme {
		h, s = autoTheme(now)
	}
	if palGen != 0 && h == palHue && s == palSat {
		return
	}
	palStamp++
	palHue, palSat, palGen = h, s, palStamp
	colWhite = RGB{240, 248, 255}
	colCyan = tint(RGB{70, 200, 255})
	colDeep = tint(RGB{4, 16, 58})
	colPale = tint(RGB{150, 210, 255})
	resetBackdropCache()
}

// tint moves a colour of the original blue design to the user's palette.
func tint(c RGB) RGB { return tintTo(c, palHue, palSat) }

func tintTo(c RGB, hue, sat int) RGB {
	if hue == baseHue && sat == 100 {
		return c
	}
	h, s, l := toHSL(c)
	// blues sit up to 30 degrees past the accent; away from blue such a gap
	// reads as a different colour, so pull the shades closer together
	gap := h - baseHue
	turn := math.Abs(math.Remainder(float64(hue-baseHue), 360)) / 60
	gap *= 1 - 0.7*clamp01(turn)
	return fromHSL(float64(hue)+gap, clamp01(s*float64(sat)/100), l)
}

func toHSL(c RGB) (h, s, l float64) {
	r, g, b := c.R/255, c.G/255, c.B/255
	hi, lo := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	l = (hi + lo) / 2
	d := hi - lo
	if d == 0 {
		return baseHue, 0, l
	}
	s = d / (1 - math.Abs(2*l-1))
	switch hi {
	case r:
		h = math.Mod((g-b)/d+6, 6)
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	return h * 60, s, l
}

func fromHSL(h, s, l float64) RGB {
	h = math.Mod(math.Mod(h, 360)+360, 360) / 60
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h, 2)-1))
	var r, g, b float64
	switch int(h) {
	case 0:
		r, g = c, x
	case 1:
		r, g = x, c
	case 2:
		g, b = c, x
	case 3:
		g, b = x, c
	case 4:
		r, b = x, c
	default:
		r, b = c, x
	}
	m := l - c/2
	return RGB{(r + m) * 255, (g + m) * 255, (b + m) * 255}
}
