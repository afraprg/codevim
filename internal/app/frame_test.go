package app

import (
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

// countScreen records the cells a frameScreen gives tcell.
type countScreen struct {
	tcell.Screen // nil: only the methods below are called
	w, h         int
	puts         map[[2]int]string
}

func (s *countScreen) Size() (int, int) { return s.w, s.h }
func (s *countScreen) Show()            {}
func (s *countScreen) Sync()            {}
func (s *countScreen) Put(x, y int, str string, style tcell.Style) (string, int) {
	s.puts[[2]int{x, y}] = str
	return "", 1
}

func TestFrameScreenSendsOnlyChangedCells(t *testing.T) {
	cs := &countScreen{w: 10, h: 3, puts: map[[2]int]string{}}
	f := newFrameScreen(cs)
	frame := func(text string) map[[2]int]string {
		cs.puts = map[[2]int]string{}
		f.Fill(' ', tcell.StyleDefault)
		for i, r := range text {
			f.SetContent(i, 1, r, nil, tcell.StyleDefault)
		}
		f.Show()
		return cs.puts
	}
	if got := frame("hello"); len(got) != 30 {
		t.Fatalf("first frame sent %d cells, want all 30", len(got))
	}
	if got := frame("hello"); len(got) != 0 {
		t.Fatalf("the same frame again sent %v", got)
	}
	if got := frame("help"); len(got) != 2 || got[[2]int{3, 1}] != "p" || got[[2]int{4, 1}] != " " {
		t.Fatalf("changing two cells sent %v", got)
	}

	// A colour of ColorNone keeps the cell's own, as in tcell.
	red := tcell.StyleDefault.Background(tcell.ColorRed)
	f.SetContent(0, 0, 'x', nil, red)
	f.SetContent(0, 0, 'y', nil, tcell.StyleDefault.Foreground(tcell.ColorBlue).Background(tcell.ColorNone))
	if _, _, st, _ := f.GetContent(0, 0); st != red.Foreground(tcell.ColorBlue) {
		t.Fatalf("style = %v, want the background kept", st)
	}

	// After a resize every cell is sent again.
	cs.w, cs.h = 12, 3
	if got := frame("help"); len(got) != 36 {
		t.Fatalf("frame after a resize sent %d cells, want all 36", len(got))
	}
}

// modeScreen counts the terminal modes CodeVim asks for. It is only used
// from the event loop.
type modeScreen struct {
	tcell.Screen
	mouse, noMouse, paste, focus, syncs int
	flags                               tcell.MouseFlags
}

func (m *modeScreen) EnableMouse(f ...tcell.MouseFlags) {
	m.mouse++
	m.flags = 0
	for _, x := range f {
		m.flags |= x
	}
	m.Screen.EnableMouse(f...)
}

func (m *modeScreen) DisableMouse() { m.noMouse++; m.Screen.DisableMouse() }
func (m *modeScreen) EnablePaste()  { m.paste++; m.Screen.EnablePaste() }
func (m *modeScreen) EnableFocus()  { m.focus++; m.Screen.EnableFocus() }
func (m *modeScreen) Sync()         { m.syncs++; m.Screen.Sync() }

// A terminal may drop the mouse and other modes when it resizes or
// re-attaches a pane (Termvim did): they are asked for again once a resize
// settles, with a full redraw, and on focus-in.
func TestTerminalModesAgainAfterResizeAndFocus(t *testing.T) {
	var m *modeScreen
	h := newHarnessOn(t, "", func(s tcell.SimulationScreen) tcell.Screen {
		m = &modeScreen{Screen: s}
		return m
	})
	h.do(func(*App) { m.mouse, m.paste, m.focus, m.syncs = 0, 0, 0, 0 }) // forget start-up
	for i := range 5 {
		h.resize(100+i, 30+i)
	}
	h.do(func(a *App) {
		if m.mouse != 0 || m.syncs != 5 {
			t.Errorf("while resizing: %d mouse requests, %d syncs; want 0 and 5", m.mouse, m.syncs)
		}
	})
	h.waitFor("the resize to settle", func(*App) bool { return m.mouse > 0 })
	time.Sleep(2 * resizeSettle)
	h.do(func(a *App) {
		if m.mouse != 1 || m.paste != 1 || m.focus != 1 || m.syncs != 6 {
			t.Errorf("after the burst: mouse %d, paste %d, focus %d, syncs %d; want 1, 1, 1, 6",
				m.mouse, m.paste, m.focus, m.syncs)
		}
		if want := tcell.MouseButtonEvents | tcell.MouseDragEvents; m.flags != want {
			t.Errorf("mouse flags %v, want %v (no motion events)", m.flags, want)
		}
		a.handleEvent(tcell.NewEventFocus(true))
		if m.mouse != 2 || m.paste != 2 || m.focus != 2 {
			t.Errorf("after focus-in: mouse %d, paste %d, focus %d; want 2 each", m.mouse, m.paste, m.focus)
		}
		a.cfg.Editor.MouseEnabled = false
		a.handleEvent(tcell.NewEventFocus(true))
		if m.mouse != 2 || m.noMouse != 1 {
			t.Errorf("mouse switched off: %d enables, %d disables; want 2 and 1", m.mouse, m.noMouse)
		}
	})
}
