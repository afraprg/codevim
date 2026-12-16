//go:build !windows

package termpanel

import (
	"github.com/hinshun/vt10x"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestShellRoundTrip(t *testing.T) {
	var mu sync.Mutex
	exited := make(chan struct{})
	var once sync.Once
	term, err := Start("/bin/sh", t.TempDir(), 60, 10, func() {}, func() { once.Do(func() { close(exited) }) })
	if err != nil {
		t.Skipf("pty unavailable: %v", err)
	}
	defer term.Close()
	term.Write([]byte("echo codevim-$((40+2))\r"))
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		cells, _, _, _ := term.Snapshot()
		mu.Unlock()
		var sb strings.Builder
		for _, row := range cells {
			for _, c := range row {
				if c.Ch == 0 {
					sb.WriteByte(' ')
				} else {
					sb.WriteRune(c.Ch)
				}
			}
			sb.WriteByte('\n')
		}
		if strings.Contains(sb.String(), "codevim-42") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("output not seen:\n%s", sb.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	term.Resize(80, 20)
	term.Write([]byte("exit\r"))
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("exit not reported")
	}
	if !term.Exited() {
		t.Fatal("Exited() = false")
	}
}

// A panic in the emulator ends the terminal, not the program: the reader runs
// on its own goroutine, where a panic would kill the editor before it
// restored the user's terminal.
func TestEmulatorPanicEndsOnlyTheTerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	exited := make(chan struct{})
	term := &Terminal{pty: r, cmd: &exec.Cmd{}, vt: panicky{vt10x.New()}, done: make(chan struct{}),
		onExit: func() { close(exited) }}
	go term.readLoop()
	w.Write([]byte("fine, then BOOM"))
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the terminal did not stop")
	}
	<-term.done
	if !term.Exited() {
		t.Error("Exited() is false")
	}
	if got := term.Failure(); got != "emulator failed" {
		t.Errorf("Failure() = %q", got)
	}
}

type panicky struct{ vt10x.Terminal }

func (p panicky) Write(b []byte) (int, error) {
	if strings.Contains(string(b), "BOOM") {
		panic("emulator failed")
	}
	return p.Terminal.Write(b)
}

// Counts the emulator would loop on for minutes, or panic on, are capped
// before it reads them: the shell keeps running.
func TestHugeCountsDoNotStopTheShell(t *testing.T) {
	term, err := Start("/bin/sh", t.TempDir(), 60, 10, func() {}, func() {})
	if err != nil {
		t.Skipf("pty unavailable: %v", err)
	}
	defer term.Close()
	term.Write([]byte("printf 'x\\033[2147483647I\\033[2147483647Z\\033[-1@'; echo; echo still-$((40+2))\r"))
	deadline := time.Now().Add(5 * time.Second)
	for {
		cells, _, _, _ := term.Snapshot()
		var sb strings.Builder
		for _, row := range cells {
			for _, c := range row {
				sb.WriteRune(c.Ch)
			}
		}
		if strings.Contains(sb.String(), "still-42") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the shell's output stopped; screen %q", sb.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if term.Exited() {
		t.Errorf("the terminal stopped: %s", term.Failure())
	}
}
