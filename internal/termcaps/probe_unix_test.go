//go:build !windows

package termcaps

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// fakeTerminal answers the probe like a terminal emulator would.
func fakeTerminal(t *testing.T, reply string) Caps {
	t.Helper()
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Skipf("pty: %v", err)
	}
	defer ptmx.Close()
	defer tty.Close()
	got := make(chan string, 1)
	go func() {
		var b bytes.Buffer
		buf := make([]byte, 64)
		for !strings.HasSuffix(b.String(), "\x1b[c") {
			n, err := ptmx.Read(buf)
			if err != nil {
				return
			}
			b.Write(buf[:n])
		}
		got <- b.String()
		if reply != "" {
			ptmx.WriteString(reply)
		}
	}()
	start := time.Now()
	caps := probeTTY(tty, 300*time.Millisecond)
	if q := <-got; q != query {
		t.Fatalf("query %q", q)
	}
	if reply != "" && time.Since(start) > 200*time.Millisecond {
		t.Errorf("probe waited %v although the terminal answered", time.Since(start))
	}
	return caps
}

func TestProbeTTY(t *testing.T) {
	if c := fakeTerminal(t, "\x1b[?1;2c"); !c.Answered || c.Extended() {
		t.Errorf("legacy terminal: %+v", c)
	}
	if c := fakeTerminal(t, "\x1b[?0u\x1b[?62;22c"); !c.Kitty {
		t.Errorf("kitty terminal: %+v", c)
	}
	if c := fakeTerminal(t, "\x1b[>4;2m\x1b[?64c"); !c.ModifyOtherKeys {
		t.Errorf("xterm: %+v", c)
	}
	if c := fakeTerminal(t, ""); c.Answered {
		t.Errorf("silent terminal: %+v", c)
	}
}
