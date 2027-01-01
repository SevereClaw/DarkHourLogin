package main

// The launcher window: pages of settings with a live preview of the scenes.
// Everything is drawn into a Canvas; the platform part only feeds input and
// shows the pixels.

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Host is what the launcher needs from the platform.
type Host interface {
	Save()
	Autostart() bool
	SetAutostart(on bool)
	Saver() bool
	SetSaver(on bool)
	SaverMinutes() int // saverNever = doesn't start by itself
	SetSaverMinutes(m int)
	Muted() bool
	SetMuted(on bool)
	AutoUpdate() bool
	SetAutoUpdate(on bool)
	ForceCPU() bool
	SetForceCPU(on bool)
	PlayLogin()
	PlayLock()
	PlaySaver()
	SaveWallpaper()
	CheckUpdate()
	UserName() string
	// CaptureHotkey pauses the global hotkey while a new one is being pressed.
	CaptureHotkey(on bool)
	HotkeyOK() bool
	EditText(r Rect, px int, text string, changed func(string))
	EndEdit()
	// PickFile shows an open dialog; empty means cancelled.
	PickFile(title, filter, pattern string) string
	Copy(text string) bool
	Paste() string
	Profiles() string
	SaveProfiles(s string)
}

const (
	launcherW = 980
	launcherH = 620
)

// saverNever is the slider position past 60 minutes: no start after idle.
const saverNever = 61

type widgetKind int

const (
	wNav widgetKind = iota
	wToggle
	wSlider
	wSeg
	wText
	wButton
	wPrimary
	wSwatch
	wHotkey
	wFile
	wProfile
)

type widget struct {
	kind        widgetKind
	r           Rect // logical units
	label, hint string
	enabled     func() bool // nil = always

	on  func() bool // toggle, nav, swatch
	act func()      // nav, button, swatch, toggle

	val      func() int // slider, seg
	set      func(int)
	min, max int
	step     int
	unit     string
	last     string // shown instead of the number at max
	opts     []string

	text        func() string
	setText     func(string)
	placeholder string

	swatch RGB
	clear  func() // the cross at the right end
}

func (w *widget) active() bool { return w.enabled == nil || w.enabled() }

type uiKey int

const (
	keyTab uiKey = iota
	keyBackTab
	keyLeft
	keyRight
	keyEnter
	keyDelete
)

const (
	pgHome = iota
	pgProfiles
	pgLook
	pgText
	pgAnim
	pgLock
	pgSystem
)

var pageNames = []string{"Главная", "Профили", "Оформление", "Тексты", "Анимация", "Блокировка", "Звук и система"}

var themes = []struct {
	name     string
	hue, sat int
}{
	{"Тёмный час", baseHue, 100},
	{"Изумруд", 155, 90},
	{"Фиалка", 268, 90},
	{"Роза", 328, 95},
	{"Алый", 356, 95},
	{"Золото", 42, 95},
	{"Серебро", baseHue, 10},
}

type Launcher struct {
	host Host
	tr   TextRenderer
	c    *Canvas
	bg   *Canvas
	k    float64 // pixels per logical unit

	page       int
	ws         []*widget
	hot        int
	focus      int
	drag       int
	keyboard   bool // show the focus frame
	dirty      bool
	capturing  bool
	editing    *widget
	resetArmed bool
	delArmed   string // profile waiting for a second click on its cross
	newName    string // name typed for the next profile
	note       string // result of the last action
	noteBad    bool
	profiles   []Profile
	gen        int // palette of the drawn window
	capCenter  map[string]float64

	pv preview
}

func NewLauncher(h Host, tr TextRenderer) *Launcher {
	l := &Launcher{host: h, tr: tr, hot: -1, drag: -1, capCenter: map[string]float64{}}
	l.profiles = parseProfiles(h.Profiles())
	l.setPage(pgHome)
	return l
}

// Resize attaches the pixel buffer; k is the DPI scale.
func (l *Launcher) Resize(c *Canvas, k float64) {
	l.c, l.k, l.bg = c, k, nil
	l.pv.free()
	l.dirty = true
}

func (l *Launcher) Refresh() { l.dirty = true }

func (l *Launcher) change(f func(c *Settings)) {
	c := cfg
	f(&c)
	c.normalize()
	applySettings(c)
	l.bg = nil
	l.pv.stale = true
	l.dirty = true
	if l.drag < 0 {
		l.host.Save()
	}
}

// ---------- pages ----------

const (
	colX   = 240.0 // controls column
	colW   = 330.0
	pvX    = 598.0 // preview column
	pvW    = 354.0
	topY   = 96.0
	rightX = pvX + pvW
)

func (l *Launcher) setPage(p int) {
	l.stopCapture()
	l.host.EndEdit()
	l.page, l.hot, l.focus, l.drag, l.resetArmed = p, -1, p, -1, false
	l.delArmed, l.note = "", ""
	l.ws = nil
	l.dirty = true
	for i, name := range pageNames {
		l.ws = append(l.ws, &widget{kind: wNav, r: Rect{0, 128 + float64(i)*50, 204, 42}, label: name,
			on: func() bool { return l.page == i }, act: func() { l.setPage(i) }})
	}
	y := topY
	add := func(h float64, w *widget) *widget {
		w.r = Rect{colX, y, colW, h}
		y += h + 6
		l.ws = append(l.ws, w)
		return w
	}
	flag := func(label, hint string, f func(c *Settings) *bool) *widget {
		return add(42, &widget{kind: wToggle, label: label, hint: hint,
			on:  func() bool { return *f(&cfg) },
			act: func() { l.change(func(c *Settings) { p := f(c); *p = !*p }) }})
	}
	number := func(kind widgetKind, h float64, label string, f func(c *Settings) *int) *widget {
		return add(h, &widget{kind: kind, label: label,
			val: func() int { return *f(&cfg) },
			set: func(v int) { l.change(func(c *Settings) { *f(c) = v }) }})
	}
	text := func(label, placeholder string, f func(c *Settings) *string) {
		add(60, &widget{kind: wText, label: label, placeholder: placeholder,
			text:    func() string { return *f(&cfg) },
			setText: func(s string) { l.change(func(c *Settings) { *f(c) = s }) }})
	}
	system := func(label, hint string, get func() bool, set func(bool)) *widget {
		return add(42, &widget{kind: wToggle, label: label, hint: hint, on: get,
			act: func() { set(!get()); l.dirty = true }})
	}
	h := l.host

	switch p {
	case pgHome:
		l.pv.place(Rect{colX, topY, rightX - colX, (rightX - colX) * 9 / 16}, pvLogin)
		by := topY + l.pv.r.H + 16
		l.ws = append(l.ws,
			&widget{kind: wPrimary, r: Rect{colX, by, 230, 44}, label: "Показать вход", act: h.PlayLogin},
			&widget{kind: wButton, r: Rect{colX + 246, by, 230, 44}, label: "Заблокировать", act: h.PlayLock})
		l.previewTabs(Rect{rightX - 264, 44, 264, 30})

	case pgProfiles:
		kind := pvLogin
		if keep := l.pv.kind; keep != pvNone {
			kind = keep
		}
		l.pv.place(Rect{pvX, topY, pvW, pvW * 9 / 16}, kind)
		for _, pr := range l.profiles {
			w := add(42, &widget{kind: wProfile, label: pr.Name, swatch: tintTo(RGB{70, 200, 255}, pr.Look.Hue, pr.Look.Sat),
				on:    func() bool { return cfg.look() == pr.Look },
				act:   func() { l.delArmed = ""; l.change(func(c *Settings) { *c = c.withLook(pr.Look) }) },
				clear: func() { l.deleteProfile(pr.Name) }})
			w.r.X -= 4
		}
		l.previewTabs(Rect{pvX, topY + pvW*9/16 + 14, pvW, 32})
		ry := topY + pvW*9/16 + 62
		half := (pvW - 10) / 2
		l.ws = append(l.ws,
			&widget{kind: wText, r: Rect{pvX, ry, pvW, 60}, label: "Название нового профиля", placeholder: l.freeName(),
				text: func() string { return l.newName }, setText: func(s string) { l.newName, l.dirty = s, true }},
			&widget{kind: wPrimary, r: Rect{pvX, ry + 72, pvW, 40}, label: "Сохранить как профиль", act: l.saveProfile},
			&widget{kind: wButton, r: Rect{pvX, ry + 122, half, 40}, label: "Скопировать код", act: l.copyCode},
			&widget{kind: wButton, r: Rect{pvX + half + 10, ry + 122, half, 40}, label: "Вставить код", act: l.pasteCode})

	case pgLook:
		l.pv.place(Rect{pvX, topY, pvW, pvW * 9 / 16}, pvIdle)
		flag("Цвета по времени суток", "Рассвет, день, закат, вечер, полночь", func(c *Settings) *bool { return &c.AutoTheme })
		manual := func() bool { return !cfg.AutoTheme }
		y += 28 // caption
		sw := colW / float64(len(themes))
		for i, t := range themes {
			l.ws = append(l.ws, &widget{kind: wSwatch, enabled: manual, r: Rect{colX + float64(i)*sw, y, sw - 6, 38}, label: t.name,
				swatch: tintTo(RGB{70, 200, 255}, t.hue, t.sat),
				on:     func() bool { return cfg.Hue == t.hue && cfg.Sat == t.sat },
				act:    func() { l.change(func(c *Settings) { c.Hue, c.Sat = t.hue, t.sat }) }})
		}
		y += 38 + 32
		w := number(wSlider, 50, "Оттенок", func(c *Settings) *int { return &c.Hue })
		w.max, w.step, w.unit, w.enabled = 359, 3, "°", manual
		w = number(wSlider, 50, "Насыщенность", func(c *Settings) *int { return &c.Sat })
		w.max, w.step, w.unit, w.enabled = 130, 5, "%", manual
		add(60, &widget{kind: wSeg, label: "Луна", opts: []string{"Реальная фаза", "Полнолуние"},
			val: func() int {
				if cfg.FullMoon {
					return 1
				}
				return 0
			},
			set: func(v int) { l.change(func(c *Settings) { c.FullMoon = v == 1 }) }})
		flag("Календарь", "Дата, день недели и время суток", func(c *Settings) *bool { return &c.Calendar })
		l.sidePreview()
		y = topY + pvW*9/16 + 120
		w = l.fileField(add, "Свой фон", "ночное небо — нажми, чтобы сменить", "Картинки", "*.jpg;*.jpeg;*.png;*.gif", importPhoto,
			func(c *Settings) *string { return &c.Image })
		w.r.X, w.r.W = pvX, pvW
		w = number(wSlider, 50, "Затемнение фона", func(c *Settings) *int { return &c.Dim })
		w.max, w.step, w.unit = 80, 5, "%"
		w.r.X, w.r.W = pvX, pvW
		w.enabled = func() bool { return cfg.Image != "" }

	case pgText:
		l.pv.place(Rect{pvX, topY, pvW, pvW * 9 / 16}, pvLogin)
		text("Твоё имя", h.UserName(), func(c *Settings) *string { return &c.Name })
		text("Заголовок при входе", defLoginTitle, func(c *Settings) *string { return &c.LoginTitle })
		text("Заголовок при блокировке", defLockTitle, func(c *Settings) *string { return &c.LockTitle })
		text("Надпись на фоне", defGhost, func(c *Settings) *string { return &c.Ghost })
		flag("Тёмный час в полночь", "С 00:00 до 01:00 заголовок THE DARK HOUR", func(c *Settings) *bool { return &c.Midnight })
		l.sidePreview()

	case pgAnim:
		l.pv.place(Rect{pvX, topY, pvW, pvW * 9 / 16}, pvLogin)
		w := number(wSeg, 60, "Как открывается рабочий стол", func(c *Settings) *int { return &c.LoginAnim })
		w.opts = []string{"Зеркало", "Бабочки", "Волна", "Клинки", "Любая"}
		w = number(wSlider, 50, "Скорость анимации", func(c *Settings) *int { return &c.Speed })
		w.min, w.max, w.step, w.unit = 50, 200, 5, "%"
		w = number(wSeg, 60, "Осколки", func(c *Settings) *int { return &c.Shards })
		w.opts = []string{"Крупные", "Обычные", "Мелкие"}
		w.enabled = func() bool { return cfg.LoginAnim == animShatter || cfg.LoginAnim == animRandom }
		flag("Бабочка", "", func(c *Settings) *bool { return &c.Butterfly })
		flag("Светлячки", "", func(c *Settings) *bool { return &c.Motes })
		flag("Вспышки и тряска", "Выключи, если глазам неприятно", func(c *Settings) *bool { return &c.Flashes })
		flag("При запуске Windows", "Анимация сразу после входа в систему", func(c *Settings) *bool { return &c.OnBoot })
		flag("После разблокировки", "В том числе после Win+L", func(c *Settings) *bool { return &c.OnUnlock })
		l.sidePreview()

	case pgLock:
		l.pv.place(Rect{pvX, topY, pvW, pvW * 9 / 16}, pvIdle)
		system("Анимированный экран блокировки", "Живое небо вместо обычной заставки", h.Saver, h.SetSaver)
		add(50, &widget{kind: wSlider, label: "Включать после простоя", min: 1, max: saverNever, step: 1, unit: " мин", last: "никогда",
			enabled: h.Saver, val: h.SaverMinutes, set: func(v int) { h.SetSaverMinutes(v); l.dirty = true }})
		flag("Большие часы", "", func(c *Settings) *bool { return &c.IdleClock })
		add(60, &widget{kind: wSeg, label: "Формат времени", opts: []string{"24 часа", "12 часов"},
			val: func() int {
				if cfg.Clock12 {
					return 1
				}
				return 0
			},
			set: func(v int) { l.change(func(c *Settings) { c.Clock12 = v == 1 }) }})
		flag("Подсказка PRESS ANY KEY", "", func(c *Settings) *bool { return &c.IdleHint })
		add(60, &widget{kind: wHotkey, label: "Клавиши блокировки"})
		flag("Заряд батареи", "Для ноутбуков", func(c *Settings) *bool { return &c.Battery })
		text("Погода: твой город", "не задан — погода выключена", func(c *Settings) *string { return &c.City })
		l.sidePreview()

	case pgSystem:
		l.pv.place(Rect{}, pvNone)
		system("Звук", "", func() bool { return !h.Muted() }, func(on bool) { h.SetMuted(!on) })
		w := number(wSlider, 50, "Громкость", func(c *Settings) *int { return &c.Volume })
		w.max, w.step, w.unit = 100, 5, "%"
		w.enabled = func() bool { return !h.Muted() }
		wavs := func(label string, f func(c *Settings) *string) {
			l.fileField(add, label, "стандартный — нажми, чтобы сменить", "Звук WAV", "*.wav", importSound, f)
		}
		wavs("Звук входа", func(c *Settings) *string { return &c.LoginSound })
		wavs("Звук блокировки", func(c *Settings) *string { return &c.LockSound })
		system("Запускать вместе с Windows", "", h.Autostart, h.SetAutostart)
		system("Автообновление", "Новые версии ставятся сами", h.AutoUpdate, h.SetAutoUpdate)
		system("Режим совместимости", "Без видеокарты: если фон чёрный", h.ForceCPU, h.SetForceCPU)
		for i, b := range []struct {
			label string
			act   func()
		}{
			{"Проверить обновления", h.CheckUpdate},
			{"Сделать обои в этом стиле", h.SaveWallpaper},
			{"Сбросить настройки", l.reset},
		} {
			l.ws = append(l.ws, &widget{kind: wButton, r: Rect{pvX, topY + float64(i)*56, pvW, 44}, label: b.label, act: b.act})
		}
	}
}

type addFunc = func(h float64, w *widget) *widget

// fileField lets the user pick a file, which is copied into our folder.
func (l *Launcher) fileField(add addFunc, label, empty, filter, pattern string, load func(path string) (string, error), f func(c *Settings) *string) *widget {
	w := &widget{kind: wFile, label: label, placeholder: empty,
		text: func() string {
			if *f(&cfg) == "" {
				return ""
			}
			return "выбран свой файл"
		},
		act: func() {
			path := l.host.PickFile(label, filter, pattern)
			if path == "" {
				return
			}
			name, err := load(path)
			if err != nil {
				l.say("Не получилось: "+err.Error(), true)
				return
			}
			l.change(func(c *Settings) { *f(c) = name })
			l.say(label+": готово", false)
		}}
	w.clear = func() { l.change(func(c *Settings) { *f(c) = "" }) }
	return add(60, w)
}

func (l *Launcher) say(s string, bad bool) { l.note, l.noteBad, l.dirty = s, bad, true }

// ---------- profiles ----------

func (l *Launcher) freeName() string {
	for i := 1; ; i++ {
		name := "Профиль " + strconv.Itoa(i)
		if !slices.ContainsFunc(l.profiles, func(p Profile) bool { return strings.EqualFold(p.Name, name) }) {
			return name
		}
	}
}

func (l *Launcher) storeProfiles(ps []Profile) {
	l.profiles = ps
	l.host.SaveProfiles(encodeProfiles(ps))
	focus := l.focus
	l.setPage(pgProfiles)
	l.focus = min(focus, len(l.ws)-1)
}

func (l *Launcher) addProfile(p Profile, done string) bool {
	ps, ok := putProfile(slices.Clone(l.profiles), p)
	if !ok {
		l.say(fmt.Sprintf("Уже %d профилей: удали лишний крестиком", maxProfiles), true)
		return false
	}
	l.storeProfiles(ps)
	l.say(done, false)
	return true
}

func (l *Launcher) saveProfile() {
	name := strings.TrimSpace(l.newName)
	if name == "" {
		name = l.freeName()
	}
	if l.addProfile(Profile{name, cfg.look()}, "Сохранено: "+name) {
		l.newName = ""
	}
}

func (l *Launcher) deleteProfile(name string) {
	if l.delArmed != name {
		l.delArmed, l.dirty = name, true
		return
	}
	l.storeProfiles(slices.DeleteFunc(slices.Clone(l.profiles), func(p Profile) bool { return p.Name == name }))
}

func (l *Launcher) copyCode() {
	p := Profile{"Профиль", cfg.look()}
	for _, q := range l.profiles {
		if q.Look == p.Look {
			p.Name = q.Name
		}
	}
	if n := strings.TrimSpace(l.newName); n != "" {
		p.Name = n
	}
	switch {
	case !l.host.Copy(shareCode(p)):
		l.say("Буфер обмена занят, попробуй ещё раз", true)
	case cfg.Image != "" || cfg.LoginSound != "" || cfg.LockSound != "":
		l.say("Код скопирован (без своей картинки и звуков)", false)
	default:
		l.say("Код скопирован, отправь его другу", false)
	}
}

func (l *Launcher) pasteCode() {
	p, err := parseCode(l.host.Paste())
	if err != nil {
		l.say(err.Error(), true)
		return
	}
	if old := slices.IndexFunc(l.profiles, func(q Profile) bool { return strings.EqualFold(q.Name, p.Name) }); old >= 0 && l.profiles[old].Look != p.Look {
		p.Name = l.freeName() // never overwrite the user's own profile
	}
	if l.addProfile(p, "Добавлен: "+p.Name) {
		l.change(func(c *Settings) { *c = c.withLook(p.Look) })
	}
}

func (l *Launcher) sidePreview() {
	y := l.pv.r.Y + l.pv.r.H + 14
	l.previewTabs(Rect{pvX, y, pvW, 32})
	l.ws = append(l.ws, &widget{kind: wButton, r: Rect{pvX, y + 46, pvW, 44}, label: "Показать на весь экран", act: func() {
		switch l.pv.kind {
		case pvLock:
			l.host.PlayLock()
		case pvIdle:
			l.host.PlaySaver()
		default:
			l.host.PlayLogin()
		}
	}, enabled: func() bool { return l.pv.kind != pvIdle || l.host.Saver() }})
}

func (l *Launcher) previewTabs(r Rect) {
	l.ws = append(l.ws, &widget{kind: wSeg, r: r, opts: []string{"Вход", "Уход", "Заставка"},
		val: func() int { return int(l.pv.kind) - 1 },
		set: func(v int) { l.pv.start(previewKind(v + 1)); l.dirty = true }})
}

func (l *Launcher) reset() {
	l.dirty = true
	if !l.resetArmed {
		l.resetArmed = true
		return
	}
	l.resetArmed = false
	l.host.CaptureHotkey(true)
	l.change(func(c *Settings) { *c = defaultSettings() })
	l.host.CaptureHotkey(false)
}

// ---------- input ----------

func (l *Launcher) hit(x, y float64) int {
	x, y = x/l.k, y/l.k
	for i, w := range l.ws {
		if w.active() && x >= w.r.X && x < w.r.X+w.r.W && y >= w.r.Y && y < w.r.Y+w.r.H {
			return i
		}
	}
	return -1
}

func (l *Launcher) MouseMove(x, y float64) {
	if l.drag >= 0 {
		l.dragTo(x)
		return
	}
	if h := l.hit(x, y); h != l.hot {
		l.hot, l.dirty = h, true
	}
}

func (l *Launcher) MouseLeave() {
	if l.hot >= 0 && l.drag < 0 {
		l.hot, l.dirty = -1, true
	}
}

func (l *Launcher) MouseDown(x, y float64) {
	l.stopCapture()
	l.host.EndEdit()
	l.keyboard, l.dirty = false, true
	i := l.hit(x, y)
	if i < 0 {
		return
	}
	w := l.ws[i]
	l.focus = i
	if w.kind != wProfile {
		l.delArmed = ""
	}
	switch w.kind {
	case wFile, wProfile:
		if w.clear != nil && x/l.k > w.r.X+w.r.W-36 && (w.kind == wProfile || w.text() != "") {
			w.clear()
		} else {
			w.act()
		}
	case wSlider:
		l.drag = i
		l.dragTo(x)
	case wSeg:
		b := segBox(w)
		n := len(w.opts)
		if o := int((x/l.k - b.X) / b.W * float64(n)); y/l.k >= b.Y {
			w.set(min(max(o, 0), n-1))
		}
	default:
		l.activate(w)
	}
}

func (l *Launcher) MouseUp() {
	if l.drag >= 0 {
		l.drag = -1
		l.host.Save()
	}
}

func (l *Launcher) dragTo(x float64) {
	w := l.ws[l.drag]
	b := sliderBox(w)
	f := clamp01((x/l.k - b.X) / b.W)
	if v := w.min + int(f*float64(w.max-w.min)+0.5); v != w.val() {
		w.set(v)
	}
}

func (l *Launcher) activate(w *widget) {
	if w != l.ws[l.focus] || l.page != pgSystem || w.label != "Сбросить настройки" {
		l.resetArmed = false
	}
	switch w.kind {
	case wHotkey:
		l.capturing, l.dirty = true, true
		l.host.CaptureHotkey(true)
	case wText:
		l.editing, l.dirty = w, true
		b := fieldBox(w)
		l.host.EditText(Rect{(b.X + 12) * l.k, (b.Y + 6) * l.k, (b.W - 24) * l.k, (b.H - 12) * l.k},
			int(16*l.k), w.text(), w.setText)
	case wSlider, wSeg:
	default:
		w.act()
	}
}

// EditEnded is called by the host when the text field loses focus.
func (l *Launcher) EditEnded() { l.editing, l.dirty = nil, true }

func (l *Launcher) Key(k uiKey) {
	l.keyboard, l.dirty = true, true
	switch k {
	case keyTab, keyBackTab:
		d := 1
		if k == keyBackTab {
			d = len(l.ws) - 1
		}
		for range l.ws {
			l.focus = (l.focus + d) % len(l.ws)
			if l.ws[l.focus].active() {
				return
			}
		}
	case keyEnter:
		if w := l.ws[l.focus]; w.active() {
			l.activate(w)
		}
	case keyDelete:
		if w := l.ws[l.focus]; w.clear != nil {
			w.clear()
		}
	case keyLeft, keyRight:
		w := l.ws[l.focus]
		if !w.active() || w.set == nil {
			return
		}
		lo, hi, d := w.min, w.max, w.step
		if w.kind == wSeg {
			lo, hi, d = 0, len(w.opts)-1, 1
		}
		if k == keyLeft {
			d = -d
		}
		if v := min(max(w.val()+d, lo), hi); v != w.val() {
			w.set(v)
		}
	}
}

func (l *Launcher) stopCapture() {
	if l.capturing {
		l.capturing, l.dirty = false, true
		l.host.CaptureHotkey(false)
	}
}

// HotkeyPressed receives key presses while capturing. vk 0 cancels.
func (l *Launcher) HotkeyPressed(mod, vk uint32) {
	const escape, backspace, del = 0x1B, 0x08, 0x2E
	switch {
	case vk == 0 || vk == escape && mod == 0:
	case (vk == backspace || vk == del) && mod == 0:
		l.change(func(c *Settings) { c.HotMod, c.HotKey = 0, 0 })
	case keyName(vk) == "" || mod&^4 == 0 && (vk < 0x70 || vk > 0x87): // plain letters stay usable for typing
		return
	default:
		l.change(func(c *Settings) { c.HotMod, c.HotKey = mod, vk })
	}
	l.stopCapture()
}

func keyName(vk uint32) string {
	switch {
	case vk >= 'A' && vk <= 'Z' || vk >= '0' && vk <= '9':
		return string(rune(vk))
	case vk >= 0x70 && vk <= 0x87:
		return "F" + strconv.Itoa(int(vk-0x6F))
	case vk >= 0x60 && vk <= 0x69:
		return "Num " + strconv.Itoa(int(vk-0x60))
	}
	return map[uint32]string{0x20: "Space", 0x21: "PgUp", 0x22: "PgDn", 0x23: "End", 0x24: "Home",
		0x25: "Left", 0x26: "Up", 0x27: "Right", 0x28: "Down", 0x2D: "Ins", 0x2E: "Del", 0x13: "Pause"}[vk]
}

func hotkeyName(mod, vk uint32) string {
	if vk == 0 {
		return ""
	}
	s := ""
	for _, m := range []struct {
		bit  uint32
		name string
	}{{2, "Ctrl+"}, {1, "Alt+"}, {4, "Shift+"}, {8, "Win+"}} {
		if mod&m.bit != 0 {
			s += m.name
		}
	}
	return s + keyName(vk)
}

// ---------- drawing ----------

// Frame redraws what changed; false means the picture is the same.
func (l *Launcher) Frame() bool {
	if refreshPalette(time.Now()); l.gen != palGen { // the theme follows the clock
		l.gen, l.bg, l.pv.stale, l.dirty = palGen, nil, true, true
	}
	if l.page == pgLock && cfg.City == "" && l.note != "" {
		l.say("", false)
	}
	if l.page == pgLock && cfg.City != "" {
		r, bad := weather.get(cfg.City, time.Now())
		s := "Погода: загружаю…"
		if r != nil {
			s = "Погода: " + r.String()
		} else if bad != "" {
			s = bad
		}
		if s != l.note {
			l.say(s, bad != "")
		}
	}
	full := l.dirty
	if full {
		l.dirty = false
		l.draw()
	}
	return l.pv.frame(l) || full
}

func (l *Launcher) poly(col RGB, a float64, pts ...Vec) {
	for i := range pts {
		pts[i] = Vec{pts[i].X * l.k, pts[i].Y * l.k}
	}
	l.c.FillSolid(pts, col, a)
}

// slab is the slanted box all controls are made of.
func (l *Launcher) slab(r Rect, slant float64, col RGB, a float64) {
	l.poly(col, a, Vec{r.X + slant, r.Y}, Vec{r.X + r.W, r.Y}, Vec{r.X + r.W - slant, r.Y + r.H}, Vec{r.X, r.Y + r.H})
}

func (l *Launcher) frameBox(r Rect, slant float64, col RGB, a float64) {
	p := []Vec{{r.X + slant, r.Y}, {r.X + r.W, r.Y}, {r.X + r.W - slant, r.Y + r.H}, {r.X, r.Y + r.H}}
	for i := range p {
		q := p[(i+1)%4]
		l.c.Line(Vec{p[i].X * l.k, p[i].Y * l.k}, Vec{q.X * l.k, q.Y * l.k}, 1.4*l.k, col, a)
	}
}

func (l *Launcher) width(s string, px float64, bold bool) float64 {
	if s == "" {
		return 0
	}
	return float64(l.tr.Mask(s, int(px*l.k+0.5), bold).TW) / l.k
}

// center finds the middle of capital letters inside a glyph box, so text
// sits exactly in the middle of a control with any font.
func (l *Launcher) center(px int, bold bool) float64 {
	key := fmt.Sprint(px, bold)
	if v, ok := l.capCenter[key]; ok {
		return v
	}
	m := l.tr.Mask("H", px, bold)
	top, bot := -1, 0
	for y := 0; y < m.H; y++ {
		for x := 0; x < m.W; x++ {
			if m.A[y*m.W+x] > 128 {
				if top < 0 {
					top = y
				}
				bot = y + 1
				break
			}
		}
	}
	v := float64(m.H) / 2
	if top >= 0 {
		v = float64(top+bot) / 2
	}
	l.capCenter[key] = v
	return v
}

// label draws s with its capitals centred on cy, shrunk to fit maxW.
func (l *Launcher) label(s string, x, cy, px, maxW float64, bold bool, col RGB, a float64) float64 {
	if s == "" {
		return 0
	}
	w := l.width(s, px, bold)
	if maxW > 0 && w > maxW {
		px = math.Max(9, px*maxW/w)
		w = l.width(s, px, bold)
	}
	p := int(px*l.k + 0.5)
	m := l.tr.Mask(s, p, bold)
	l.c.Text(m, x*l.k-float64(m.Pad), cy*l.k-l.center(p, bold), col, a)
	return w
}

func (l *Launcher) labelMid(s string, r Rect, px float64, bold bool, col RGB, a float64) {
	w := math.Min(l.width(s, px, bold), r.W-12)
	l.label(s, r.X+(r.W-w)/2, r.Y+r.H/2, px, r.W-12, bold, col, a)
}

func (l *Launcher) background() *Canvas {
	if l.bg != nil {
		return l.bg
	}
	b := NewCanvas(l.c.W, l.c.H)
	top, bot := tint(RGB{3, 9, 32}), tint(RGB{11, 34, 92})
	for y := 0; y < b.H; y++ {
		f := float64(y) / float64(b.H)
		p := pm(lerpRGB(top, bot, f*f), 1)
		row := b.Pix[y*b.W : (y+1)*b.W]
		for i := range row {
			row[i] = p
		}
	}
	w, h := float64(b.W), float64(b.H)
	for i, x := range []float64{0.45, 0.68, 0.86} {
		d := w * (0.06 + 0.03*float64(i))
		b.FillSolid([]Vec{{w * x, 0}, {w*x + d, 0}, {w*x + d - h*0.45, h}, {w*x - h*0.45, h}}, colCyan, 0.045)
	}
	// sidebar with a slanted edge
	k := l.k
	b.FillSolid([]Vec{{0, 0}, {226 * k, 0}, {198 * k, h}, {0, h}}, colDeep, 0.9)
	b.FillSolid([]Vec{{226 * k, 0}, {229 * k, 0}, {201 * k, h}, {198 * k, h}}, colCyan, 0.9)
	drawMoon(b, 38*k, 48*k, 16*k, cfg.phase(time.Now()), 1, true)
	l.bg = b
	return b
}

var noteY = map[int]float64{pgProfiles: 540, pgLook: 588, pgLock: 420, pgSystem: 330}

var ink = RGB{2, 8, 28} // text on bright controls

func (l *Launcher) draw() {
	copy(l.c.Pix, l.background().Pix)
	l.label("DARKHOUR", 64, 41, 21, 140, true, colWhite, 1)
	l.label("LOGIN", 64, 60, 13, 140, true, colCyan, 1)
	l.label("Версия "+version, 22, 596, 12, 160, false, colPale, 0.7)

	l.label(pageNames[l.page], colX, 58, 30, 420, true, colWhite, 1)

	switch l.page {
	case pgHome:
		l.status()
	case pgLook:
		name := "свой цвет"
		for _, t := range themes {
			if cfg.Hue == t.hue && cfg.Sat == t.sat {
				name = t.name
			}
		}
		if cfg.AutoTheme {
			name = "меняется сама"
		}
		w := l.label("Тема", colX, topY+58, 15, 0, false, colWhite, 1)
		l.label(name, colX+w+10, topY+58, 15, colW-w-10, false, colCyan, 1)
	case pgSystem:
		l.label("Настройки сохраняются сразу. Закрытое окно можно", pvX, topY+186, 12.5, pvW, false, colPale, 0.8)
		l.label("открыть значком с луной возле часов.", pvX, topY+204, 12.5, pvW, false, colPale, 0.8)
	}
	if l.note != "" {
		col := colCyan
		if l.noteBad {
			col = RGB{255, 170, 120}
		}
		l.label(l.note, pvX, noteY[l.page], 13.5, pvW, false, col, 1)
	}
	for i, w := range l.ws {
		l.drawWidget(w, i == l.hot || i == l.drag, i)
	}
	if l.pv.kind != pvNone {
		r := l.pv.r
		l.frameBox(Rect{r.X - 1, r.Y - 1, r.W + 2, r.H + 2}, 0, colCyan, 0.8)
	}
}

func (l *Launcher) status() {
	hot := hotkeyName(cfg.HotMod, cfg.HotKey)
	switch {
	case hot == "":
		hot = "клавиши блокировки не заданы"
	case !l.host.HotkeyOK():
		hot += " занято другой программой"
	default:
		hot += " — блокировка"
	}
	pick := func(on bool, a, b string) string {
		if on {
			return a
		}
		return b
	}
	x := colX
	for _, s := range []string{hot,
		pick(l.host.Autostart(), "автозапуск включён", "автозапуск выключен"),
		pick(l.host.Saver(), "экран блокировки включён", "экран блокировки выключен")} {
		l.poly(colCyan, 1, Vec{x + 3, 594}, Vec{x + 9, 594}, Vec{x + 6, 602}, Vec{x, 602})
		x += 16 + l.label(s, x+16, 598, 13, 0, false, colPale, 0.95) + 22
	}
}

func segBox(w *widget) Rect {
	if w.label == "" {
		return w.r
	}
	return Rect{w.r.X, w.r.Y + 26, w.r.W, 32}
}

func fieldBox(w *widget) Rect  { return Rect{w.r.X, w.r.Y + 24, w.r.W, 34} }
func sliderBox(w *widget) Rect { return Rect{w.r.X + 8, w.r.Y + 34, w.r.W - 16, 6} }

func (l *Launcher) drawWidget(w *widget, hot bool, i int) {
	r := w.r
	al := 1.0
	if !w.active() {
		al = 0.35
	}
	ha := 0.0
	if hot {
		ha = 1
	}
	switch w.kind {
	case wNav:
		if w.on() {
			l.slab(Rect{r.X - 14, r.Y, r.W + 6, r.H}, 12, colCyan, 1)
			l.label(w.label, 26, r.Y+r.H/2, 16.5, 160, true, ink, 1)
		} else {
			l.slab(Rect{r.X - 14, r.Y, r.W + 6, r.H}, 12, colCyan, 0.16*ha)
			l.label(w.label, 26, r.Y+r.H/2, 16.5, 160, true, colWhite, 0.8+0.2*ha)
		}

	case wToggle:
		cy := r.Y + r.H/2
		if w.hint != "" {
			cy = r.Y + 12
			l.label(w.hint, r.X, r.Y+30, 12, r.W-70, false, colPale, 0.75*al)
		}
		l.label(w.label, r.X, cy, 15, r.W-66, false, colWhite, al)
		b := Rect{r.X + r.W - 50, r.Y + r.H/2 - 11, 50, 22}
		if w.on() {
			l.slab(b, 8, colCyan, (0.85+0.15*ha)*al)
			l.slab(Rect{b.X + 25, b.Y + 3, 21, 16}, 6, colWhite, al)
		} else {
			l.slab(b, 8, colDeep, 0.8*al)
			l.frameBox(b, 8, colPale, (0.45+0.4*ha)*al)
			l.slab(Rect{b.X + 4, b.Y + 3, 21, 16}, 6, colPale, 0.6*al)
		}

	case wSlider:
		l.label(w.label, r.X, r.Y+12, 15, r.W-80, false, colWhite, al)
		v := strconv.Itoa(w.val()) + w.unit
		if w.last != "" && w.val() == w.max {
			v = w.last
		}
		l.label(v, r.X+r.W-l.width(v, 15, false), r.Y+12, 15, 0, false, colCyan, al)
		b := sliderBox(w)
		f := clamp01(float64(w.val()-w.min) / float64(w.max-w.min))
		l.slab(b, 2, colDeep, 0.9*al)
		l.slab(b, 2, colPale, 0.2*al)
		if w.unit == "°" { // the hue slider shows the colours themselves
			const n = 48
			for j := 0; j < n; j++ {
				l.poly(tintTo(RGB{70, 200, 255}, j*359/(n-1), 100), al,
					Vec{b.X + b.W*float64(j)/n, b.Y}, Vec{b.X + b.W*float64(j+1)/n + 0.5, b.Y},
					Vec{b.X + b.W*float64(j+1)/n + 0.5, b.Y + b.H}, Vec{b.X + b.W*float64(j)/n, b.Y + b.H})
			}
		} else if f > 0.02 {
			l.slab(Rect{b.X, b.Y, b.W * f, b.H}, 2, colCyan, al)
		}
		kx := b.X + b.W*f
		l.slab(Rect{kx - 8, b.Y - 7, 16, 20}, 5, colWhite, al)
		if hot {
			l.frameBox(Rect{kx - 11, b.Y - 10, 22, 26}, 6, colCyan, 1)
		}

	case wSeg:
		if w.label != "" {
			l.label(w.label, r.X, r.Y+12, 15, r.W, false, colWhite, al)
		}
		b := segBox(w)
		l.slab(b, 8, colDeep, 0.8*al)
		l.frameBox(b, 8, colPale, (0.35+0.3*ha)*al)
		n := float64(len(w.opts))
		sw := (b.W - 8) / n
		px := 14.0
		for _, o := range w.opts { // one size for all options
			if tw := l.width(o, 14, false); tw > sw-10 {
				px = math.Min(px, 14*(sw-10)/tw)
			}
		}
		for j, o := range w.opts {
			s := Rect{b.X + float64(j)*sw, b.Y, sw + 8, b.H}
			if j == w.val() {
				l.slab(s, 8, colCyan, al)
				l.labelMid(o, s, px, false, ink, al)
			} else {
				l.labelMid(o, s, px, false, colWhite, 0.85*al)
			}
		}

	case wText, wHotkey, wFile:
		l.label(w.label, r.X, r.Y+10, 15, r.W, false, colWhite, 1)
		b := fieldBox(w)
		act := l.editing == w || w.kind == wHotkey && l.capturing
		l.poly(colDeep, 0.85, Vec{b.X, b.Y}, Vec{b.X + b.W, b.Y}, Vec{b.X + b.W, b.Y + b.H}, Vec{b.X, b.Y + b.H})
		if act {
			l.frameBox(b, 0, colCyan, 1)
		} else {
			l.frameBox(b, 0, colPale, 0.35+0.35*ha)
		}
		s, a, col := "", 1.0, colWhite
		if w.kind != wHotkey {
			if s = w.text(); s == "" {
				s, a, col = w.placeholder, 0.55, colPale
			}
		} else {
			s = hotkeyName(cfg.HotMod, cfg.HotKey)
			switch {
			case l.capturing:
				s, col = "Нажми сочетание, Del — без клавиш", colCyan
			case s == "":
				s, a, col = "не заданы — нажми, чтобы выбрать", 0.6, colPale
			case !l.host.HotkeyOK():
				s += " — занято другой программой"
			}
		}
		room := b.W - 24
		if w.kind == wFile && w.text() != "" {
			room -= 28
			l.cross(b.X+b.W-18, b.Y+b.H/2, colPale, 0.7+0.3*ha)
		}
		l.label(s, b.X+12, b.Y+b.H/2, 15, room, false, col, a*al)

	case wProfile:
		on := w.on()
		if on {
			l.slab(r, 12, colCyan, 0.3)
			l.frameBox(r, 12, colCyan, 1)
		} else {
			l.slab(r, 12, colDeep, 0.8)
			l.slab(r, 12, colCyan, 0.18*ha)
			l.frameBox(r, 12, colPale, 0.3+0.3*ha)
		}
		l.slab(Rect{r.X + 14, r.Y + 10, 30, r.H - 20}, 7, w.swatch, 1)
		if l.delArmed == w.label {
			l.label("Удалить? Нажми × ещё раз", r.X+58, r.Y+r.H/2, 15, r.W-100, false, RGB{255, 170, 120}, 1)
		} else {
			l.label(w.label, r.X+58, r.Y+r.H/2, 16, r.W-100, true, colWhite, 1)
		}
		l.cross(r.X+r.W-24, r.Y+r.H/2, colPale, 0.55+0.45*ha)

	case wButton, wPrimary:
		s := w.label
		if l.resetArmed && w.label == "Сбросить настройки" {
			s = "Нажми ещё раз, чтобы сбросить"
		}
		if w.kind == wPrimary {
			l.slab(r, 12, colCyan, 1)
			l.slab(r, 12, colWhite, 0.3*ha)
			l.labelMid(s, r, 17, true, ink, 1)
			break
		}
		l.slab(r, 12, colDeep, 0.8*al)
		l.slab(r, 12, colCyan, 0.25*ha*al)
		l.frameBox(r, 12, colCyan, 0.85*al)
		l.labelMid(s, r, 16, true, colWhite, al)

	case wSwatch:
		l.slab(r, 9, w.swatch, (0.8+0.2*ha)*al)
		if w.on() && w.active() {
			l.frameBox(Rect{r.X - 3, r.Y - 4, r.W + 6, r.H + 8}, 10, colWhite, 1)
		}
	}
	if l.keyboard && i == l.focus {
		l.frameBox(Rect{r.X - 5, r.Y - 3, r.W + 10, r.H + 6}, 0, colWhite, 0.9)
	}
}

func (l *Launcher) cross(x, y float64, col RGB, a float64) {
	const d = 5
	for _, s := range [2]float64{1, -1} {
		l.c.Line(Vec{(x - d) * l.k, (y - d*s) * l.k}, Vec{(x + d) * l.k, (y + d*s) * l.k}, 1.8*l.k, col, a)
	}
}

// ---------- live preview ----------

type previewKind int

const (
	pvNone previewKind = iota
	pvLogin
	pvLock
	pvIdle
)

type preview struct {
	kind   previewKind
	r      Rect
	c      *Canvas
	sr     *SoftRenderer
	sc     Scene
	desk   []uint32
	since  time.Time
	doneAt time.Time
	stale  bool // settings changed: rebuild the scene, keep its time
}

func (p *preview) free() {
	if p.sc != nil {
		p.sc.Release()
	}
	p.sc, p.c, p.sr, p.desk = nil, nil, nil, nil
}

func (p *preview) place(r Rect, kind previewKind) {
	p.free()
	p.r = r
	p.start(kind)
}

func (p *preview) start(kind previewKind) {
	p.kind, p.since, p.doneAt, p.stale = kind, time.Now(), time.Time{}, true
}

func (p *preview) frame(l *Launcher) bool {
	if p.kind == pvNone {
		return false
	}
	x0, y0 := int(p.r.X*l.k+0.5), int(p.r.Y*l.k+0.5)
	w, h := int(p.r.W*l.k), int(p.r.H*l.k)
	if p.c == nil {
		p.c = NewCanvas(w, h)
		p.sr = NewSoftRenderer(p.c)
		p.desk = previewDesktop(w, h)
		p.stale = true
	}
	now := time.Now()
	if !p.doneAt.IsZero() && now.Sub(p.doneAt) > 1200*time.Millisecond {
		p.start(p.kind)
	}
	if p.stale {
		if p.sc != nil {
			p.sc.Release()
		}
		name := cfg.Name
		if name == "" {
			name = l.host.UserName()
		}
		info := Info{Now: now, User: name, Layout: Rect{0, 0, float64(w), float64(h)}}
		switch p.kind {
		case pvLogin:
			p.sc = NewLoginScene(p.sr, l.tr, info)
		case pvLock:
			p.sc = NewLockScene(p.sr, l.tr, info)
		default:
			p.sc = NewIdleScene(p.sr, l.tr, info, time.Now)
		}
		p.stale = false
	}
	t := now.Sub(p.since).Seconds()
	if p.kind != pvIdle {
		t *= cfg.speed()
	}
	if p.sc.Render(t) && p.doneAt.IsZero() {
		p.doneAt = now
	}
	for y := 0; y < h && y0+y < l.c.H; y++ {
		src, dst := p.c.Pix[y*w:(y+1)*w], l.c.Pix[(y0+y)*l.c.W+x0:]
		desk := p.desk[y*w:]
		for x, s := range src {
			dst[x] = addOver(desk[x], s)
		}
	}
	return true
}

// addOver is over for pixels with additive light (colour above alpha), which
// must saturate instead of spilling into the next channel.
func addOver(d, s uint32) uint32 {
	k := 255 - s>>24
	ch := func(sh uint) uint32 { return min(s>>sh&255+(d>>sh&255)*k/255, 255) << sh }
	return 0xFF000000 | ch(16) | ch(8) | ch(0)
}

// previewDesktop is a plain stand-in for the desktop behind the scenes.
func previewDesktop(w, h int) []uint32 {
	c := NewCanvas(w, h)
	for y := 0; y < h; y++ {
		p := pm(lerpRGB(RGB{52, 66, 92}, RGB{104, 118, 142}, float64(y)/float64(h)), 1)
		for x := 0; x < w; x++ {
			c.Pix[y*w+x] = p
		}
	}
	box := func(x, y, bw, bh float64, col RGB) {
		c.FillSolid([]Vec{{x, y}, {x + bw, y}, {x + bw, y + bh}, {x, y + bh}}, col, 1)
	}
	u := float64(h) / 100
	for i := 0; i < 4; i++ {
		box(4*u, (5+float64(i)*14)*u, 8*u, 8*u, RGB{190, 200, 214})
	}
	box(0, 93*u, float64(w), 7*u, RGB{26, 30, 40})
	for i := 0; i < 5; i++ {
		box(float64(w)/2+(float64(i)*7-17)*u, 94.5*u, 4*u, 4*u, RGB{120, 134, 158})
	}
	return c.Pix
}
