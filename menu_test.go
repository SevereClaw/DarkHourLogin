package main

import "testing"

type menuHost struct{ stubHost }

func (menuHost) HotkeyOK() bool   { return true }
func (menuHost) Saver() bool      { return true }
func (menuHost) Muted() bool      { return false }
func (menuHost) Autostart() bool  { return true }
func (menuHost) AutoUpdate() bool { return true }
func (menuHost) ForceCPU() bool   { return false }

func TestTrayMenu(t *testing.T) {
	m := NewTrayMenu(menuHost{}, nil)
	m.ui.k = 1.5
	seen := map[int]bool{}
	for i, it := range m.items {
		got := m.hit(100, (it.y+it.h/2)*1.5)
		if it.w == nil {
			if got != -1 {
				t.Errorf("separator %d is clickable", i)
			}
			continue
		}
		if got != i {
			t.Errorf("hit %d, want %d", got, i)
		}
		seen[it.cmd] = true
	}
	for cmd := cmdDemoLogin; cmd <= cmdSettings; cmd++ {
		if !seen[cmd] {
			t.Errorf("command %d is missing", cmd)
		}
	}
	// the arrows visit every command and wrap around
	visited := map[int]bool{}
	for range seen {
		m.move(1)
		visited[m.items[m.hot].cmd] = true
	}
	if len(visited) != len(seen) {
		t.Errorf("down arrow visits %d of %d", len(visited), len(seen))
	}
	if m.move(1); m.items[m.hot].cmd != cmdSettings {
		t.Error("down from the last item must wrap to the first")
	}
	if m.move(-1); m.items[m.hot].cmd != cmdExit {
		t.Error("up from the first item must wrap to the last")
	}
	m.hot = -1
	if m.move(-1); m.items[m.hot].cmd != cmdExit {
		t.Error("up with nothing selected must pick the last item")
	}
}
