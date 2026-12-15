//go:build !windows

package termcaps

import (
	"bytes"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// Probe queries the controlling terminal. It must run before the screen is
// initialized; it waits at most timeout for the replies.
func Probe(timeout time.Duration) Caps {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return Caps{Program: program()}
	}
	defer tty.Close()
	return probeTTY(tty, timeout)
}

func probeTTY(tty *os.File, timeout time.Duration) Caps {
	caps := Caps{Program: program()}
	fd := int(tty.Fd())
	if !term.IsTerminal(fd) {
		return caps
	}
	old, err := term.MakeRaw(fd)
	if err != nil {
		return caps
	}
	defer term.Restore(fd, old)
	if _, err := tty.WriteString(query); err != nil {
		return caps
	}
	var buf bytes.Buffer
	chunk := make([]byte, 256)
	deadline := time.Now().Add(timeout)
	for {
		left := time.Until(deadline)
		if left <= 0 {
			break
		}
		// select(2) rather than deadlines or poll: macOS supports neither
		// for terminal devices.
		var rs unix.FdSet
		rs.Set(fd)
		tv := unix.NsecToTimeval(left.Nanoseconds())
		n, err := unix.Select(fd+1, &rs, nil, nil, &tv)
		if err == unix.EINTR {
			continue
		}
		if err != nil || n == 0 {
			break
		}
		m, err := unix.Read(fd, chunk)
		if err != nil || m <= 0 {
			break
		}
		buf.Write(chunk[:m])
		if c, done := parse(buf.Bytes()); done {
			c.Program = caps.Program
			return c
		}
	}
	c, _ := parse(buf.Bytes())
	c.Program = caps.Program
	return c
}
