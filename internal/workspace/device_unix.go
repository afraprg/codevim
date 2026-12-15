//go:build !windows

package workspace

import (
	"os"
	"syscall"
)

// SameDevice reports whether a and b (existing paths) are on one file
// system, so renaming between them is instant.
func SameDevice(a, b string) bool {
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	if err1 != nil || err2 != nil {
		return false
	}
	sa, ok1 := fa.Sys().(*syscall.Stat_t)
	sb, ok2 := fb.Sys().(*syscall.Stat_t)
	return ok1 && ok2 && sa.Dev == sb.Dev
}
