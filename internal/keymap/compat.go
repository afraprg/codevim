package keymap

import "unicode/utf8"

// Legacy reports whether a terminal without extended key reporting (no kitty
// protocol, no modifyOtherKeys) can deliver c as a distinct key. Such
// terminals drop Shift from Ctrl combinations (Ctrl+Shift+A arrives as
// Ctrl+A), cannot express Ctrl with most punctuation, digits, Tab, Enter or
// Backspace, and never forward Cmd. Alt works when the terminal sends it as
// an Escape prefix ("Option as Meta" on macOS).
func (c Chord) Legacy() bool {
	if c.Mod&Cmd != 0 {
		return false
	}
	ctrl, shift := c.Mod&Ctrl != 0, c.Mod&Shift != 0
	if utf8.RuneCountInString(c.Key) == 1 {
		r, _ := utf8.DecodeRuneInString(c.Key)
		if !ctrl {
			// Shift+letter arrives as the upper-case letter; other shifted
			// printables arrive as a different character ("shift+1" is "!").
			return !shift || (r >= 'a' && r <= 'z')
		}
		if shift {
			return false
		}
		switch {
		case r >= 'a' && r <= 'z':
			// Ctrl+H, I, M and [ are Backspace, Tab, Enter and Esc.
			return r != 'h' && r != 'i' && r != 'm'
		case r == '/', r == '\\', r == ']', r == '^', r == '_', r == '@', r == '6':
			return true
		}
		return false
	}
	switch c.Key {
	case "space":
		return !shift
	case "enter", "backspace":
		return c.Mod == 0 || c.Mod == Alt
	case "tab":
		return !ctrl
	case "esc":
		return true
	}
	// Arrows, Home/End, PgUp/PgDn, Insert/Delete and F1–F12 carry modifiers
	// in the xterm encoding that legacy terminals already use.
	if len(c.Key) >= 2 && c.Key[0] == 'f' && c.Key[1] >= '0' && c.Key[1] <= '9' {
		n := 0
		for _, r := range c.Key[1:] {
			n = n*10 + int(r-'0')
		}
		return n <= 12
	}
	return true
}

// Legacy reports whether every chord of s works in a legacy terminal.
func (s Sequence) Legacy() bool {
	for _, c := range s {
		if !c.Legacy() {
			return false
		}
	}
	return true
}

// Preferred picks the binding to show for a command: one the terminal can
// deliver (any key when extended is true, else a Legacy one), favoring
// keys without Cmd (terminals usually keep Cmd for themselves) and single
// chords over sequences. It returns nil when nothing qualifies.
func Preferred(seqs []Sequence, extended bool) Sequence {
	var best Sequence
	bestScore := -1
	for _, s := range seqs {
		if !extended && !s.Legacy() {
			continue
		}
		score := 100
		for _, c := range s {
			if c.Mod&Cmd != 0 {
				score -= 50
			}
		}
		score -= 10 * (len(s) - 1)
		if score > bestScore {
			best, bestScore = s, score
		}
	}
	return best
}
