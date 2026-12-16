// Package termpanel runs a shell in a pseudo-terminal and keeps an emulated
// screen (vt10x) that the UI draws into the terminal panel.
package termpanel

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"unicode/utf8"

	"github.com/hinshun/vt10x"
)

// Glyph attribute bits (mirroring vt10x's unexported constants).
const (
	AttrReverse = 1 << iota
	AttrUnderline
	AttrBold
	AttrGfx
	AttrItalic
	AttrBlink
)

// Cell is one character of the emulated screen.
type Cell struct {
	Ch     rune
	FG, BG uint32 // vt10x colors: 0-255 palette, or DefaultFG/DefaultBG
	Attr   int16
}

// Default color markers.
const (
	DefaultFG = uint32(vt10x.DefaultFG)
	DefaultBG = uint32(vt10x.DefaultBG)
)

// ErrUnsupported is returned on platforms without PTY support.
var ErrUnsupported = errors.New("integrated terminal is not supported on this platform")

// Terminal is a running shell.
type Terminal struct {
	mu       sync.Mutex
	vt       vt10x.Terminal
	pty      *os.File
	cmd      *exec.Cmd
	cols     int
	rows     int
	exited   bool
	failure  string // why the emulator stopped, when it panicked
	filter   csiFilter
	onUpdate func()
	onExit   func()
	done     chan struct{}
	shell    string
}

// Shell returns the program that was started, e.g. "/bin/zsh".
func (t *Terminal) Shell() string { return t.shell }

// Title returns the window title the shell set (OSC 0/2), without control
// characters; it is empty until the shell sets one.
func (t *Terminal) Title() string {
	t.vt.Lock()
	defer t.vt.Unlock()
	title := t.vt.Title()
	clean := make([]rune, 0, len(title))
	for _, r := range title {
		if r >= ' ' && r != 0x7f {
			clean = append(clean, r)
		}
	}
	return string(clean)
}

// Snapshot copies the visible screen. ok is false after the shell exited.
func (t *Terminal) Snapshot() (cells [][]Cell, cx, cy int, cursorVisible bool) {
	t.vt.Lock()
	defer t.vt.Unlock()
	cols, rows := t.vt.Size()
	cells = make([][]Cell, rows)
	for y := 0; y < rows; y++ {
		row := make([]Cell, cols)
		for x := 0; x < cols; x++ {
			g := t.vt.Cell(x, y)
			row[x] = Cell{Ch: g.Char, FG: uint32(g.FG), BG: uint32(g.BG), Attr: g.Mode}
		}
		cells[y] = row
	}
	c := t.vt.Cursor()
	return cells, c.X, c.Y, t.vt.CursorVisible()
}

// Exited reports whether the shell has exited.
func (t *Terminal) Exited() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.exited
}

// Write sends input to the shell.
func (t *Terminal) Write(b []byte) {
	if t.Exited() {
		return
	}
	_, _ = t.pty.Write(b)
}

// AppCursor reports whether the application requested cursor-key mode.
func (t *Terminal) AppCursor() bool {
	t.vt.Lock()
	defer t.vt.Unlock()
	return t.vt.Mode()&vt10x.ModeAppCursor != 0
}

// Failure returns why the emulator stopped reading the shell's output, or
// "" when it did not fail.
func (t *Terminal) Failure() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.failure
}

// readLoop copies PTY output into the emulator. A panic in the emulator
// (output it cannot handle) ends this terminal, not the editor: this runs on
// its own goroutine, where an unrecovered panic would kill the process before
// the editor could restore the user's terminal.
func (t *Terminal) readLoop() {
	defer close(t.done)
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		t.mu.Lock()
		t.exited = true
		t.failure = fmt.Sprint(r)
		t.mu.Unlock()
		t.kill()
		if t.onExit != nil {
			t.onExit()
		}
	}()
	buf := make([]byte, 32*1024)
	var pending, out []byte
	for {
		n, err := t.pty.Read(buf)
		if n > 0 {
			data := append(pending, buf[:n]...)
			// Keep an incomplete trailing UTF-8 sequence for the next read.
			cut := len(data)
			for i := len(data) - 1; i >= 0 && i >= len(data)-utf8.UTFMax; i-- {
				if utf8.RuneStart(data[i]) {
					if !utf8.FullRune(data[i:]) {
						cut = i
					}
					break
				}
			}
			out = t.filter.filter(out[:0], data[:cut])
			_, _ = t.vt.Write(out)
			pending = append([]byte(nil), data[cut:]...)
			if t.onUpdate != nil {
				t.onUpdate()
			}
		}
		if err != nil {
			t.mu.Lock()
			t.exited = true
			t.mu.Unlock()
			if t.onExit != nil {
				t.onExit()
			}
			return
		}
	}
}
