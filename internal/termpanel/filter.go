package termpanel

import (
	"bytes"
	"strconv"
	"unicode/utf8"
)

// maxCSIArg caps every number in a CSI sequence. vt10x acts on counts as
// given: "CSI 2147483647 I" (cursor forward tab) steps two billion times
// while it holds its lock, which froze the editor, and negative counts slice
// out of range. 9999 is beyond any screen and above every mode number in use
// (1049, 2004, 2026).
const maxCSIArg = 9999

// csiFilter caps the numbers in CSI sequences before vt10x reads them. It
// follows vt10x's parser exactly (see its parse.go and csi.go), so that it
// sees the same sequences: vt10x keeps the low byte of each rune of a CSI,
// ends it at a byte in 0x40-0x7E or after 256 bytes, runs control codes
// such as CR and TAB in the middle of one, and starts over at ESC. Its state
// carries over from one chunk of output to the next.
type csiFilter struct {
	state filterState
	csi   []byte // the CSI's bytes after "ESC [", as vt10x buffers them
}

type filterState int

const (
	fGround  filterState = iota
	fEsc                 // after ESC
	fCSI                 // after ESC [
	fStr                 // OSC, DCS, APC, PM or the old title: until BEL or ESC
	fStrEnd              // ESC in a string
	fOneMore             // ESC ( or ESC #: one more character
)

// filter appends p to dst with the numbers of its CSI sequences capped. p
// must not end inside a UTF-8 sequence. Bytes of an unfinished CSI are kept
// for the next call.
func (f *csiFilter) filter(dst, p []byte) []byte {
	for len(p) > 0 {
		c, size := utf8.DecodeRune(p)
		raw := p[:size]
		p = p[size:]
		if c == utf8.RuneError && size == 1 {
			continue // vt10x skips invalid UTF-8
		}
		if f.state == fCSI {
			if isHandledControl(c) {
				// Run at once by vt10x, even inside a CSI.
				dst = append(dst, raw...)
				switch c {
				case 0x1b: // vt10x drops the unfinished CSI
					f.csi = f.csi[:0]
					f.state = fEsc
				case 0x18, 0x1a: // CAN, SUB: vt10x clears the CSI but stays in it
					f.csi = f.csi[:0]
				}
				continue
			}
			b := byte(c)
			f.csi = append(f.csi, b)
			if b >= 0x40 && b <= 0x7e || len(f.csi) >= 256 {
				dst = appendCSI(dst, f.csi)
				f.csi = f.csi[:0]
				f.state = fGround
			}
			continue
		}
		dst = append(dst, raw...)
		switch f.state {
		case fGround:
			if c == 0x1b {
				f.state = fEsc
			}
		case fEsc:
			if isHandledControl(c) {
				continue // ESC starts over; the others leave the state alone
			}
			switch c {
			case '[':
				f.state = fCSI
			case 'P', '_', '^', ']', 'k':
				f.state = fStr
			case '(', '#':
				f.state = fOneMore
			default:
				f.state = fGround
			}
		case fStr:
			switch c {
			case 0x1b:
				f.state = fStrEnd
			case 0x07:
				f.state = fGround
			}
		case fStrEnd, fOneMore:
			if isHandledControl(c) {
				if c == 0x1b {
					f.state = fEsc
				}
				continue
			}
			f.state = fGround
		}
	}
	return dst
}

// isHandledControl reports whether vt10x's handleControlCodes takes c in any
// state (a control code it does not know goes into a CSI like other bytes).
func isHandledControl(c rune) bool {
	switch c {
	case '\t', '\b', '\r', '\f', '\v', '\n', '\a', 0x1b, 0x0e, 0x0f, 0x1a, 0x18, 0x05, 0x00, 0x11, 0x13, 0x7f:
		return true
	}
	return false
}

// appendCSI appends a finished CSI (the bytes after "ESC [") with its numbers
// capped. vt10x reads the arguments as it does here: an optional leading '?',
// then numbers split at ';' until the first that strconv.Atoi rejects.
func appendCSI(dst, csi []byte) []byte {
	final := csi[len(csi)-1]
	if len(csi) >= 2 && final >= 0x40 && final <= 0x7e {
		body := csi[:len(csi)-1]
		var out []byte
		if body[0] == '?' {
			out = append(out, '?')
			body = body[1:]
		}
		for i, piece := range bytes.Split(body, []byte{';'}) {
			if i > 0 {
				out = append(out, ';')
			}
			n, err := strconv.Atoi(string(piece))
			if err != nil || n >= 0 && n <= maxCSIArg {
				out = append(out, piece...)
				continue
			}
			out = strconv.AppendInt(out, int64(min(max(n, 0), maxCSIArg)), 10)
		}
		csi = append(out, final)
	}
	// A CSI cut off at 256 bytes ends on a byte vt10x has no command for, so
	// its numbers are never used: it passes as it is.
	for _, b := range csi {
		if b < utf8.RuneSelf {
			dst = append(dst, b)
		} else {
			// vt10x keeps the low byte of a rune: a rune of that value
			// gives it the same byte.
			dst = utf8.AppendRune(dst, rune(b))
		}
	}
	return dst
}
