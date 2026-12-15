//go:build windows

package workspace

import (
	"path/filepath"
	"strings"
)

// SameDevice reports whether a and b are on one volume.
func SameDevice(a, b string) bool {
	return strings.EqualFold(filepath.VolumeName(a), filepath.VolumeName(b))
}
