package app

import (
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
)

// frameScreen is the screen the UI draws on. The frame being drawn goes into
// a buffer of its own; Show hands tcell only the cells that differ from the
// last frame, each once.
//
// draw starts every frame by filling the screen with spaces and then draws
// over them. tcell (v2.13) forgets what the terminal shows in a cell as soon
// as its content changes, even when the frame ends with that same content
// again, so it sent every visible character again on every frame: about
// 15 KB a frame for a full editor, on every keystroke, scroll step and
// background update, for CodeVim to write and the terminal to parse.
//
// Only the methods the UI uses are buffered (SetContent, GetContent, Fill,
// Clear); the rest go to tcell as they are.
type frameScreen struct {
	tcell.Screen
	w, h  int
	cur   []frameCell // the frame being drawn
	shown []frameCell // what tcell was last given
}

type frameCell struct {
	str   string
	style tcell.Style
}

// unknown marks cells tcell must be given whatever they hold.
var unknown = frameCell{str: "\x00"}

func newFrameScreen(s tcell.Screen) *frameScreen {
	f := &frameScreen{Screen: s}
	f.fit()
	return f
}

// fit follows the terminal's size; after a change every cell is sent.
func (f *frameScreen) fit() {
	w, h := f.Screen.Size()
	if w == f.w && h == f.h && len(f.cur) == w*h {
		return
	}
	f.w, f.h = w, h
	f.cur = make([]frameCell, w*h)
	f.shown = make([]frameCell, w*h)
	for i := range f.cur {
		f.cur[i] = frameCell{str: " "}
		f.shown[i] = unknown
	}
}

func (f *frameScreen) at(x, y int) *frameCell {
	if x < 0 || y < 0 || x >= f.w || y >= f.h {
		return nil
	}
	return &f.cur[y*f.w+x]
}

// set stores a cell. Like tcell, a colour of ColorNone keeps the cell's own.
func (c *frameCell) set(str string, style tcell.Style) {
	fg, bg, _ := style.Decompose()
	if fg == tcell.ColorNone || bg == tcell.ColorNone {
		ofg, obg, _ := c.style.Decompose()
		if fg == tcell.ColorNone {
			style = style.Foreground(ofg)
		}
		if bg == tcell.ColorNone {
			style = style.Background(obg)
		}
	}
	c.str, c.style = str, style
}

func (f *frameScreen) SetContent(x, y int, mainc rune, combc []rune, style tcell.Style) {
	c := f.at(x, y)
	if c == nil {
		return
	}
	str := string(mainc)
	if len(combc) > 0 {
		str = string(append([]rune{mainc}, combc...))
	}
	c.set(str, style)
}

func (f *frameScreen) GetContent(x, y int) (rune, []rune, tcell.Style, int) {
	c := f.at(x, y)
	if c == nil {
		return ' ', nil, tcell.StyleDefault, 1
	}
	rs := []rune(c.str)
	if len(rs) == 0 {
		return ' ', nil, c.style, 1
	}
	return rs[0], rs[1:], c.style, max(uniseg.StringWidth(c.str), 1)
}

func (f *frameScreen) Fill(r rune, style tcell.Style) {
	f.fit()
	s := string(r)
	for i := range f.cur {
		f.cur[i].set(s, style)
	}
}

func (f *frameScreen) Clear() { f.Fill(' ', tcell.StyleDefault) }

// flush gives tcell the cells that changed since the last frame. A wide
// character covers the next cell, which tcell then never draws, so the
// cell's own content does not matter.
func (f *frameScreen) flush() {
	if w, h := f.Screen.Size(); w != f.w || h != f.h {
		// The terminal changed size since the frame was drawn: the
		// resize event that follows draws it again at the new size.
		f.fit()
		return
	}
	for i := range f.cur {
		if f.cur[i] != f.shown[i] {
			f.Screen.Put(i%f.w, i/f.w, f.cur[i].str, f.cur[i].style)
			f.shown[i] = f.cur[i]
		}
	}
}

func (f *frameScreen) Show() {
	f.flush()
	f.Screen.Show()
}

// Sync redraws the whole terminal, as after a resize: tcell resends every
// cell itself, so only the changes need to reach it first.
func (f *frameScreen) Sync() {
	f.flush()
	f.Screen.Sync()
}
