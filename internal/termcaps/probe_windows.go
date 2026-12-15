//go:build windows

package termcaps

import "time"

// Probe on Windows relies on the environment: Windows Terminal supports
// win32-input-mode, which tcell enables.
func Probe(timeout time.Duration) Caps {
	c := Caps{Program: program()}
	if c.Program == "Windows Terminal" {
		c.Win32Input = true
		c.Answered = true
	}
	return c
}
