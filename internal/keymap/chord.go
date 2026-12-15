// Package keymap turns terminal key events into normalized chords
// ("ctrl+shift+z"), resolves chord sequences ("ctrl+k f") to command IDs and
// manages default, platform-specific and user bindings.
package keymap

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"
)

// Mod is a set of modifier keys.
type Mod uint8

// Modifiers.
const (
	Ctrl Mod = 1 << iota
	Alt
	Shift
	Cmd
)

// Chord is one key press with modifiers. Key is a lowercase name: a single
// character ("a", "/", "]"), or a named key ("enter", "f5", "up").
type Chord struct {
	Mod Mod
	Key string
}

// Sequence is one or more chords pressed one after another.
type Sequence []Chord

var keyAliases = map[string]string{
	"return": "enter", "escape": "esc", "del": "delete", "ins": "insert",
	"pageup": "pgup", "pagedown": "pgdn", "page_up": "pgup", "page_down": "pgdn",
	"bs": "backspace", "spacebar": "space", "plus": "+", "minus": "-",
	"backtick": "`", "grave": "`", "comma": ",", "period": ".", "slash": "/",
	"backslash": "\\", "arrowup": "up", "arrowdown": "down", "arrowleft": "left", "arrowright": "right",
}

var namedKeys = map[string]bool{
	"enter": true, "tab": true, "esc": true, "backspace": true, "delete": true, "insert": true,
	"home": true, "end": true, "pgup": true, "pgdn": true, "up": true, "down": true,
	"left": true, "right": true, "space": true,
}

// ParseChord parses "ctrl+shift+z", "Cmd+S", "alt+f12", "ctrl++".
func ParseChord(s string) (Chord, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Chord{}, fmt.Errorf("empty key")
	}
	var parts []string
	if strings.HasSuffix(s, "++") {
		parts = append(strings.Split(strings.TrimSuffix(s, "++"), "+"), "+")
	} else if s == "+" {
		parts = []string{"+"}
	} else {
		parts = strings.Split(s, "+")
	}
	var c Chord
	for i, p := range parts {
		last := i == len(parts)-1
		lp := strings.ToLower(p)
		if !last {
			switch lp {
			case "ctrl", "control", "c":
				c.Mod |= Ctrl
			case "alt", "option", "opt", "a":
				c.Mod |= Alt
			case "shift", "s":
				c.Mod |= Shift
			case "cmd", "command", "super", "meta", "win", "m":
				c.Mod |= Cmd
			default:
				return Chord{}, fmt.Errorf("unknown modifier %q in %q", p, s)
			}
			continue
		}
		if a, ok := keyAliases[lp]; ok {
			lp = a
		}
		switch {
		case namedKeys[lp]:
			c.Key = lp
		case len(lp) >= 2 && lp[0] == 'f' && isDigits(lp[1:]):
			c.Key = lp
		case utf8.RuneCountInString(p) == 1:
			r, _ := utf8.DecodeRuneInString(p)
			if unicode.IsUpper(r) {
				c.Mod |= Shift
				r = unicode.ToLower(r)
			}
			c.Key = string(r)
		default:
			return Chord{}, fmt.Errorf("unknown key %q in %q", p, s)
		}
	}
	return c, nil
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// ParseSequence parses space-separated chords: "ctrl+k f".
func ParseSequence(s string) (Sequence, error) {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return nil, fmt.Errorf("empty key sequence")
	}
	seq := make(Sequence, 0, len(fields))
	for _, f := range fields {
		c, err := ParseChord(f)
		if err != nil {
			return nil, err
		}
		seq = append(seq, c)
	}
	return seq, nil
}

// String returns the canonical form, e.g. "ctrl+alt+shift+cmd+k".
func (c Chord) String() string {
	var sb strings.Builder
	if c.Mod&Ctrl != 0 {
		sb.WriteString("ctrl+")
	}
	if c.Mod&Alt != 0 {
		sb.WriteString("alt+")
	}
	if c.Mod&Shift != 0 {
		sb.WriteString("shift+")
	}
	if c.Mod&Cmd != 0 {
		sb.WriteString("cmd+")
	}
	sb.WriteString(c.Key)
	return sb.String()
}

// String returns the canonical form of the sequence.
func (s Sequence) String() string {
	parts := make([]string, len(s))
	for i, c := range s {
		parts[i] = c.String()
	}
	return strings.Join(parts, " ")
}

var displayKeys = map[string]string{
	"up": "↑", "down": "↓", "left": "←", "right": "→", "pgup": "PgUp", "pgdn": "PgDn",
	"esc": "Esc", "enter": "Enter", "tab": "Tab", "backspace": "Backspace", "delete": "Delete",
	"insert": "Insert", "home": "Home", "end": "End", "space": "Space",
}

// Display returns a human-readable form ("Ctrl+Shift+Z", "Cmd+S").
func (c Chord) Display(mac bool) string {
	var parts []string
	if c.Mod&Ctrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if c.Mod&Alt != 0 {
		if mac {
			parts = append(parts, "Opt")
		} else {
			parts = append(parts, "Alt")
		}
	}
	if c.Mod&Shift != 0 {
		parts = append(parts, "Shift")
	}
	if c.Mod&Cmd != 0 {
		parts = append(parts, "Cmd")
	}
	k := c.Key
	if d, ok := displayKeys[k]; ok {
		k = d
	} else {
		k = strings.ToUpper(k)
	}
	parts = append(parts, k)
	return strings.Join(parts, "+")
}

// Display returns a human-readable form of the sequence ("Ctrl+K F").
func (s Sequence) Display(mac bool) string {
	parts := make([]string, len(s))
	for i, c := range s {
		parts[i] = c.Display(mac)
	}
	return strings.Join(parts, " ")
}

var tcellNamed = map[tcell.Key]string{
	tcell.KeyEnter: "enter", tcell.KeyTab: "tab", tcell.KeyBackspace: "backspace",
	tcell.KeyEsc: "esc", tcell.KeyDelete: "delete", tcell.KeyInsert: "insert",
	tcell.KeyHome: "home", tcell.KeyEnd: "end", tcell.KeyPgUp: "pgup", tcell.KeyPgDn: "pgdn",
	tcell.KeyUp: "up", tcell.KeyDown: "down", tcell.KeyLeft: "left", tcell.KeyRight: "right",
}

// FromEvent normalizes a tcell key event. For plain printable input it
// returns isText=true and the rune to insert.
//
// Legacy terminals cannot report every modifier; this function maps their
// encodings onto the same chords the modern protocols produce, e.g. 0x1F
// (what most terminals send for Ctrl+/) becomes "ctrl+/".
func FromEvent(ev *tcell.EventKey) (c Chord, text rune, isText bool) {
	m := ev.Modifiers()
	if m&tcell.ModCtrl != 0 {
		c.Mod |= Ctrl
	}
	if m&tcell.ModAlt != 0 {
		c.Mod |= Alt
	}
	if m&tcell.ModShift != 0 {
		c.Mod |= Shift
	}
	if m&(tcell.ModMeta|tcell.ModHyper) != 0 {
		c.Mod |= Cmd
	}
	k := ev.Key()
	switch {
	case k == tcell.KeyRune:
		r := ev.Rune()
		if c.Mod&(Ctrl|Alt|Cmd) == 0 {
			return Chord{}, r, true
		}
		if unicode.IsUpper(r) {
			r = unicode.ToLower(r)
			c.Mod |= Shift
		}
		if r == ' ' {
			c.Key = "space"
		} else {
			c.Key = string(r)
		}
		if c.Mod&(Ctrl|Alt) == Ctrl|Alt {
			// Legacy Alt is an Esc prefix, and tcell reports Esc followed by
			// a control byte as Ctrl+Alt+<byte+0x60>. Map the bytes that are
			// really keys back to them (Esc ^M is Alt+Enter, not Ctrl+Alt+M).
			switch r {
			case 'h':
				c.Mod &^= Ctrl
				c.Key = "backspace"
			case 'm':
				c.Mod &^= Ctrl
				c.Key = "enter"
			case 'i':
				c.Mod &^= Ctrl
				c.Key = "tab"
			case '`', '@':
				c.Key = "space"
			case '|':
				c.Key = "\\"
			case '}':
				c.Key = "]"
			case '~':
				c.Key = "6"
			}
		}
	case k >= tcell.KeyCtrlA && k <= tcell.KeyCtrlZ:
		c.Mod |= Ctrl
		c.Key = string(rune('a' + (k - tcell.KeyCtrlA)))
		if unicode.IsUpper(ev.Rune()) {
			c.Mod |= Shift
		}
	case k == tcell.KeyCtrlSpace || k == tcell.KeyNUL:
		c.Mod |= Ctrl
		c.Key = "space"
	case k == tcell.KeyCtrlUnderscore:
		c.Mod |= Ctrl
		c.Key = "/"
	case k == tcell.KeyCtrlBackslash:
		c.Mod |= Ctrl
		c.Key = "\\"
	case k == tcell.KeyCtrlRightSq:
		c.Mod |= Ctrl
		c.Key = "]"
	case k == tcell.KeyCtrlLeftSq:
		c.Mod |= Ctrl
		c.Key = "["
	case k == tcell.KeyCtrlCarat:
		c.Mod |= Ctrl
		c.Key = "6"
	case k == tcell.KeyBacktab:
		c.Mod |= Shift
		c.Key = "tab"
	case k >= tcell.KeyF1 && k <= tcell.KeyF64:
		c.Key = fmt.Sprintf("f%d", int(k-tcell.KeyF1)+1)
	default:
		if name, ok := tcellNamed[k]; ok {
			c.Key = name
			if k == tcell.KeyBackspace && ev.Rune() == 0x7f && c.Mod&Alt != 0 {
				c.Mod &^= Ctrl // Esc DEL: legacy Alt+Backspace
			}
		} else if k > 0 && k < 0x20 {
			c.Mod |= Ctrl
			c.Key = string(rune('a' + k - 1))
		} else {
			c.Key = fmt.Sprintf("key%d", int(k))
		}
	}
	return c, 0, false
}
