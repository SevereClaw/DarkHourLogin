package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
)

// Profile is a saved look. Personal and system settings stay out of it.
type Profile struct {
	Name string
	Look Settings
}

const (
	maxProfiles = 8
	codePrefix  = "DH1-"
)

// withLook takes the look from p and keeps everything personal from c:
// switching a profile must not change the hotkey, volume, name, city or
// turn flashes on for someone who switched them off.
func (c Settings) withLook(p Settings) Settings {
	p.Name, p.City = c.Name, c.City
	p.OnBoot, p.OnUnlock = c.OnBoot, c.OnUnlock
	p.Clock12, p.Battery = c.Clock12, c.Battery
	p.Flashes, p.Volume = c.Flashes, c.Volume
	p.HotMod, p.HotKey = c.HotMod, c.HotKey
	return p
}

func (c Settings) look() Settings { return defaultSettings().withLook(c) }

func defaultProfiles() []Profile {
	mk := func(name string, f func(c *Settings)) Profile {
		c := defaultSettings()
		f(&c)
		return Profile{name, c}
	}
	return []Profile{
		mk("Классика", func(c *Settings) {}),
		mk("Тёмный час", func(c *Settings) {
			c.Hue, c.Sat, c.FullMoon, c.LoginTitle, c.Ghost, c.LoginAnim = 140, 85, true, "THE DARK HOUR", "DARK HOUR", animBlades
		}),
		mk("Сакура", func(c *Settings) { c.Hue, c.Sat, c.LoginAnim = 328, 95, animButterflies }),
		mk("Закат у моря", func(c *Settings) { c.Hue, c.Sat, c.LoginAnim = 28, 95, animWave }),
	}
}

func parseProfiles(s string) []Profile {
	if s == "" {
		return defaultProfiles()
	}
	var raw []struct {
		Name string
		Look json.RawMessage
	}
	if json.Unmarshal([]byte(s), &raw) != nil {
		return defaultProfiles()
	}
	ps := []Profile{}
	for _, r := range raw {
		if len(ps) < maxProfiles {
			ps = append(ps, Profile{cleanText(r.Name), parseSettings(string(r.Look)).look()})
		}
	}
	return ps
}

func encodeProfiles(ps []Profile) string {
	b, _ := json.Marshal(ps)
	return string(b)
}

// putProfile adds p, replacing a profile with the same name.
func putProfile(ps []Profile, p Profile) ([]Profile, bool) {
	for i := range ps {
		if strings.EqualFold(ps[i].Name, p.Name) {
			ps[i] = p
			return ps, true
		}
	}
	if len(ps) >= maxProfiles {
		return ps, false
	}
	return append(ps, p), true
}

// shareCode packs a profile into a short text: only what differs from the
// defaults, and no files, which the other person would not have.
func shareCode(p Profile) string {
	look := p.Look.look()
	look.Image, look.LoginSound, look.LockSound, look.Dim = "", "", "", defaultSettings().Dim
	v, d := reflect.ValueOf(look), reflect.ValueOf(defaultSettings())
	diff := map[string]any{"N": p.Name}
	for i := 0; i < v.NumField(); i++ {
		if v.Field(i).Interface() != d.Field(i).Interface() {
			diff[v.Type().Field(i).Name] = v.Field(i).Interface()
		}
	}
	b, _ := json.Marshal(diff)
	return codePrefix + base64.RawURLEncoding.EncodeToString(b)
}

func parseCode(s string) (Profile, error) {
	bad := errors.New("В буфере обмена нет кода профиля")
	i := strings.Index(s, codePrefix)
	if i < 0 || len(s) > 8192 {
		return Profile{}, bad
	}
	f := strings.Fields(s[i+len(codePrefix):])
	if len(f) == 0 {
		return Profile{}, bad
	}
	b, err := base64.RawURLEncoding.DecodeString(f[0])
	if err != nil {
		return Profile{}, errors.New("Код скопирован не полностью")
	}
	var head struct{ N string }
	if json.Unmarshal(b, &head) != nil {
		return Profile{}, errors.New("Код скопирован не полностью")
	}
	p := Profile{strings.TrimSpace(cleanText(head.N)), parseSettings(string(b)).look()}
	p.Look.Image, p.Look.LoginSound, p.Look.LockSound = "", "", ""
	if p.Name == "" {
		p.Name = "Профиль"
	}
	return p, nil
}
