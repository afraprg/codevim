//go:build !windows

package termpanel

import (
	"os"
	"os/exec"
	"time"

	"github.com/creack/pty"
	"github.com/hinshun/vt10x"
)

// Start launches shell in dir with the given size. onUpdate is called from a
// background goroutine whenever the screen changes; onExit when the shell exits.
func Start(shell, dir string, cols, rows int, onUpdate, onExit func()) (*Terminal, error) {
	if shell == "" {
		shell = os.Getenv("SHELL")
	}
	if shell == "" {
		shell = "/bin/sh"
	}
	if cols < 2 {
		cols = 2
	}
	if rows < 1 {
		rows = 1
	}
	cmd := exec.Command(shell)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor", "CODEVIM=1")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	t := &Terminal{pty: f, cmd: cmd, cols: cols, rows: rows, onUpdate: onUpdate, onExit: onExit, done: make(chan struct{}), shell: shell}
	// Replies to terminal queries (cursor position, device attributes) go
	// back to the shell through the PTY.
	t.vt = vt10x.New(vt10x.WithWriter(f), vt10x.WithSize(cols, rows))
	go t.readLoop()
	go func() { _ = cmd.Wait() }()
	return t, nil
}

// Resize changes the emulator and PTY size.
func (t *Terminal) Resize(cols, rows int) {
	if cols < 2 || rows < 1 || (cols == t.cols && rows == t.rows) {
		return
	}
	t.cols, t.rows = cols, rows
	t.vt.Resize(cols, rows)
	_ = pty.Setsize(t.pty, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

// Close terminates the shell and waits briefly for the reader to finish. It
// never waits long: the editor closes the panel on its way out, and a reader
// stuck in a read must not keep it from restoring the user's terminal.
func (t *Terminal) Close() {
	t.kill()
	_ = t.pty.Close()
	select {
	case <-t.done:
	case <-time.After(time.Second):
	}
}

// kill stops the shell.
func (t *Terminal) kill() {
	if t.cmd.Process != nil {
		_ = t.cmd.Process.Kill()
	}
}
