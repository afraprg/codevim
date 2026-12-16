//go:build !windows

package termpanel

import (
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

// Output the emulator cannot handle ends the terminal, not the program: the
// reader runs on its own goroutine, where a panic would kill the editor before
// it restored the user's terminal.
func TestEmulatorPanicEndsOnlyTheTerminal(t *testing.T) {
	exited := make(chan struct{})
	var once sync.Once
	term, err := Start("/bin/sh", t.TempDir(), 60, 10, func() {}, func() { once.Do(func() { close(exited) }) })
	if err != nil {
		t.Skipf("pty unavailable: %v", err)
	}
	defer term.Close()
	term.Write([]byte("printf 'x\\033[-1@'\r")) // a negative count: vt10x slices out of range
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the terminal did not stop")
	}
	if !term.Exited() {
		t.Error("Exited() is false")
	}
	if term.Failure() == "" {
		t.Error("Failure() is empty")
	}
}
