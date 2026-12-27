//go:build !windows

package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
)

// buildBinary compiles codevim once per test run.
var (
	buildOnce sync.Once
	binPath   string
	buildErr  error
)

func binary(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("end-to-end test skipped in -short mode")
	}
	buildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "codevim-e2e")
		if err != nil {
			buildErr = err
			return
		}
		binPath = filepath.Join(dir, "codevim")
		out, err := exec.Command("go", "build", "-o", binPath, ".").CombinedOutput()
		if err != nil {
			buildErr = err
			t.Log(string(out))
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return binPath
}

type ptyRun struct {
	cmd   *exec.Cmd
	state string // its state folder
	f     *os.File
	mu    sync.Mutex
	out   bytes.Buffer
	done  chan error
}

func startPTY(t *testing.T, dir string, args ...string) *ptyRun {
	t.Helper()
	cmd := exec.Command(binary(t), args...)
	cmd.Dir = dir
	state := t.TempDir()
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "CODEVIM_CONFIG_DIR="+t.TempDir(),
		"CODEVIM_STATE_DIR="+state, "CODEVIM_NO_SYSTEM_CLIPBOARD=1")
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 100, Rows: 30})
	if err != nil {
		t.Skipf("pty: %v", err)
	}
	r := &ptyRun{cmd: cmd, state: state, f: f, done: make(chan error, 1)}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := f.Read(buf)
			r.mu.Lock()
			r.out.Write(buf[:n])
			r.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	go func() { r.done <- cmd.Wait() }()
	t.Cleanup(func() {
		cmd.Process.Kill()
		f.Close()
	})
	return r
}

func (r *ptyRun) output() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.out.String()
}

func (r *ptyRun) waitFor(t *testing.T, s string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(r.output(), s) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %q; output tail: %q", s, tail(r.output()))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (r *ptyRun) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-r.done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatalf("process did not exit; output tail: %q", tail(r.output()))
	}
	return nil
}

func tail(s string) string {
	if len(s) > 400 {
		return s[len(s)-400:]
	}
	return s
}

const (
	altScreenOn  = "\x1b[?1049h"
	altScreenOff = "\x1b[?1049l"
)

func TestE2EEditSaveQuit(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "hello.go")
	os.WriteFile(p, []byte("package main\n"), 0o644)
	r := startPTY(t, dir, "hello.go:1:13")
	r.waitFor(t, altScreenOn)
	r.waitFor(t, "hello.go")
	time.Sleep(100 * time.Millisecond)
	io.WriteString(r.f, "\r// e2e")
	time.Sleep(100 * time.Millisecond)
	io.WriteString(r.f, "\x13") // Ctrl+S
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, _ := os.ReadFile(p)
		if string(data) == "package main\n// e2e\n" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("file = %q", data)
		}
		time.Sleep(20 * time.Millisecond)
	}
	io.WriteString(r.f, "\x11") // Ctrl+Q
	if err := r.wait(t); err != nil {
		t.Fatalf("exit: %v", err)
	}
	out := r.output()
	if strings.LastIndex(out, altScreenOff) < strings.LastIndex(out, altScreenOn) {
		t.Fatal("alternate screen not left on exit")
	}
}

func TestE2ESignalRestoresTerminalAndSavesRecovery(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.txt")
	os.WriteFile(p, []byte("x\n"), 0o644)
	r := startPTY(t, dir, "a.txt")
	r.waitFor(t, "a.txt")
	time.Sleep(100 * time.Millisecond)
	io.WriteString(r.f, "unsaved")
	time.Sleep(150 * time.Millisecond)
	r.cmd.Process.Signal(syscall.SIGTERM)
	r.wait(t)
	if !strings.Contains(r.output(), altScreenOff) {
		t.Fatal("terminal not restored after SIGTERM")
	}
	full, err := filepath.EvalSymlinks(p) // macOS: /var is /private/var
	if err != nil {
		t.Fatal(err)
	}
	copies, _ := filepath.Glob(filepath.Join(r.state, "recovered", "*", strings.TrimPrefix(full, "/")))
	if len(copies) != 1 {
		t.Fatalf("recovery copies: %q", copies)
	}
	data, err := os.ReadFile(copies[0])
	if err != nil || string(data) != "unsavedx\n" {
		t.Fatalf("recovery file: %q %v", data, err)
	}
	// The user is told where it is, and the project gets no file it did
	// not have: Helm, for one, renders every file it finds in templates/.
	r.waitFor(t, "unsaved changes to ")
	r.waitFor(t, copies[0])
	if es, _ := os.ReadDir(dir); len(es) != 1 {
		t.Errorf("files in the project: %v", es)
	}
	if orig, _ := os.ReadFile(p); string(orig) != "x\n" {
		t.Fatal("original file must not be modified by a signal")
	}
}

// Output in the terminal panel that its emulator could not handle used to
// freeze the editor (huge counts) or kill it from a background goroutine,
// leaving the user's terminal with no cursor and with mouse reporting on.
func TestE2EPanelOutputCannotFreezeOrKillTheEditor(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644)
	r := startPTY(t, dir, "main.go")
	r.waitFor(t, "main.go")
	r.f.Write([]byte("\x1b[24;3~")) // Alt+F12: open the terminal panel
	time.Sleep(time.Second)
	io.WriteString(r.f, "printf 'x\\033[2147483647I\\033[-1@'; echo; echo again-$((40+2))\r")
	r.waitFor(t, "again-42")
	if strings.Contains(r.output(), "Terminal stopped") {
		t.Error("the panel's shell stopped")
	}
	select {
	case err := <-r.done:
		t.Fatalf("codevim exited: %v", err)
	default:
	}
}

func TestE2EVersion(t *testing.T) {
	out, err := exec.Command(binary(t), "--version").Output()
	if err != nil || !strings.HasPrefix(string(out), "codevim ") {
		t.Fatalf("%q %v", out, err)
	}
}
