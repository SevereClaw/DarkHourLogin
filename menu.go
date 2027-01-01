package main

// The tray menu, drawn in the style of the launcher. Platform independent:
// menu_windows.go owns the window.

import "time"

const (
	cmdDemoLogin = iota + 1
	cmdDemoLock
	cmdWallpaper
	cmdAutostart
	cmdExit
	cmdSound
	cmdCPU
	cmdCheckUpd
	cmdAutoUpd
	cmdSaver
	cmdSettings
)

const (
	menuW    = 372
	menuHead = 58 // the moon and the program name
	menuPadX = 20
)

type menuItem struct {
	w   *widget // nil = separator
	key string  // shortcut shown on the right
	y   float64
	h   float64
	cmd int
	// keep: a switch, the menu stays open after a click
	keep bool
}

// TrayMenu reuses the drawing helpers of the launcher.
type TrayMenu struct {
	ui    *Launcher
	items []menuItem
	hot   int
	h     float64
}

func NewTrayMenu(h Host, tr TextRenderer) *TrayMenu {
	m := &TrayMenu{ui: &Launcher{host: h, tr: tr, capCenter: map[string]float64{}}, hot: -1, h: menuHead + 8}
	add := func(it menuItem) {
		it.y = m.h
		if it.w != nil {
			it.w.r = Rect{menuPadX, it.y, menuW - 2*menuPadX, it.h}
		}
		m.h += it.h
		m.items = append(m.items, it)
	}
	action := func(cmd int, label, key string) {
		add(menuItem{w: &widget{kind: wButton, label: label}, h: 34, cmd: cmd, key: key})
	}
	toggle := func(cmd int, label, hint string, on func() bool) {
		it := menuItem{w: &widget{kind: wToggle, label: label, hint: hint, on: on}, h: 36, cmd: cmd, keep: cmd != cmdCPU}
		if hint != "" {
			it.h = 46
		}
		add(it)
	}
	line := func() { add(menuItem{h: 13}) }

	lock := ""
	if h.HotkeyOK() {
		lock = hotkeyName(cfg.HotMod, cfg.HotKey)
	}
	action(cmdSettings, "Настройки", "")
	action(cmdDemoLogin, "Показать анимацию входа", "")
	action(cmdDemoLock, "Заблокировать", lock)
	line()
	toggle(cmdSaver, "Анимированный экран блокировки", "", h.Saver)
	toggle(cmdSound, "Звук", "", func() bool { return !h.Muted() })
	toggle(cmdAutostart, "Запускать вместе с Windows", "", h.Autostart)
	toggle(cmdAutoUpd, "Автообновление", "", h.AutoUpdate)
	toggle(cmdCPU, "Режим совместимости", "Если анимация идёт на чёрном фоне", h.ForceCPU)
	line()
	action(cmdWallpaper, "Сделать обои для экрана блокировки", "")
	action(cmdCheckUpd, "Проверить обновления", "")
	action(cmdExit, "Выход", "")
	m.h += 10
	return m
}

// hit returns the item at a point in pixels, -1 = none.
func (m *TrayMenu) hit(x, y float64) int {
	x, y = x/m.ui.k, y/m.ui.k
	for i, it := range m.items {
		if it.w != nil && x >= 0 && x < menuW && y >= it.y && y < it.y+it.h {
			return i
		}
	}
	return -1
}

// move steps the selection with the arrow keys, skipping separators.
func (m *TrayMenu) move(d int) {
	n := len(m.items)
	i := m.hot
	if i < 0 && d < 0 {
		i = n
	}
	for range m.items {
		i = (i + d + n) % n
		if m.items[i].w != nil {
			break
		}
	}
	m.hot = i
}

func (m *TrayMenu) Draw(c *Canvas, k float64) {
	l := m.ui
	refreshPalette(time.Now())
	l.c, l.k = c, k
	clear(c.Pix)

	// two corners are cut, like the slanted boxes of the launcher
	const cut = 12
	shape := func() []Vec {
		return []Vec{{cut, 0.7}, {menuW - 0.7, 0.7}, {menuW - 0.7, m.h - cut}, {menuW - cut, m.h - 0.7}, {0.7, m.h - 0.7}, {0.7, cut}}
	}
	pts := shape()
	for i := range pts {
		pts[i] = Vec{pts[i].X * k, pts[i].Y * k}
	}
	top, bot := tint(RGB{3, 9, 32}), tint(RGB{11, 34, 92})
	c.FillPoly(pts, func(idx, x, y int, a float64) {
		f := float64(y) / float64(c.H)
		c.Pix[idx] = over(c.Pix[idx], pm(lerpRGB(top, bot, f*f), a))
	})
	for _, x := range []float64{165, 255} {
		l.poly(colCyan, 0.05, Vec{x + 60, 1}, Vec{x + 92, 1}, Vec{x - 58, m.h - 1}, Vec{x - 90, m.h - 1})
	}

	drawMoon(c, 34*k, 30*k, 12*k, cfg.phase(time.Now()), 1, false)
	x := 56.0
	x += l.label("DARKHOUR", x, 30, 17, 0, true, colWhite, 1) + 6
	l.label("LOGIN", x, 30, 17, 0, true, colCyan, 1)
	l.label(version, menuW-menuPadX-l.width(version, 12, false), 30, 12, 0, false, colPale, 0.7)
	l.poly(colCyan, 0.9, Vec{menuPadX + 1, menuHead - 3}, Vec{menuW - menuPadX, menuHead - 3},
		Vec{menuW - menuPadX - 1, menuHead - 1}, Vec{menuPadX, menuHead - 1})

	for i, it := range m.items {
		if it.w == nil {
			y := it.y + it.h/2
			l.poly(colPale, 0.22, Vec{menuPadX, y}, Vec{menuW - menuPadX, y}, Vec{menuW - menuPadX, y + 1}, Vec{menuPadX, y + 1})
			continue
		}
		hot := i == m.hot
		bar := Rect{8, it.y + 1, menuW - 16, it.h - 2}
		if it.w.kind == wToggle {
			if hot {
				l.slab(bar, 9, colCyan, 0.2)
			}
			l.drawWidget(it.w, hot, i)
			continue
		}
		col, dim := colWhite, colPale
		if hot {
			l.slab(bar, 9, colCyan, 1)
			col, dim = ink, ink
		}
		cy := it.y + it.h/2
		kw := 0.0
		if it.key != "" {
			kw = l.width(it.key, 13, false)
			l.label(it.key, menuW-menuPadX-kw, cy, 13, 0, false, dim, 0.85)
			kw += 12
		}
		l.label(it.w.label, menuPadX, cy, 15, menuW-2*menuPadX-kw, false, col, 1)
	}

	edge := shape()
	for i, p := range edge {
		q := edge[(i+1)%len(edge)]
		c.Line(Vec{p.X * k, p.Y * k}, Vec{q.X * k, q.Y * k}, 1.2*k, colCyan, 0.75)
	}
}
