package keymap

import (
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

func TestLegacy(t *testing.T) {
	ok := []string{"ctrl+s", "ctrl+/", "ctrl+space", "alt+j", "alt+shift+up", "ctrl+pgdn", "shift+f3", "f1", "alt+f12", "shift+tab", "esc", "enter", "ctrl+k f", "ctrl+shift+home", "a"}
	bad := []string{"ctrl+shift+a", "ctrl+shift+f", "cmd+s", "ctrl+tab", "ctrl+backspace", "shift+enter", "ctrl+`", "ctrl+1", "ctrl+i", "ctrl+alt+shift+j", "ctrl+k cmd+s", "f13"}
	for _, s := range ok {
		if seq, _ := ParseSequence(s); !seq.Legacy() {
			t.Errorf("%s should work in legacy terminals", s)
		}
	}
	for _, s := range bad {
		if seq, _ := ParseSequence(s); seq.Legacy() {
			t.Errorf("%s should need extended key reporting", s)
		}
	}
}

func TestPreferred(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		km, _ := New(Defaults(goos), nil)
		legacy := Preferred(km.KeysFor(Global, "view.commandPalette"), false).String()
		if legacy != "f1" {
			t.Errorf("%s legacy palette key = %q", goos, legacy)
		}
		ext := Preferred(km.KeysFor(Global, "view.commandPalette"), true).String()
		if ext != "ctrl+shift+a" {
			t.Errorf("%s extended palette key = %q", goos, ext)
		}
		if got := Preferred(km.KeysFor(Global, "find.inProject"), false).String(); got != "ctrl+k f" {
			t.Errorf("%s legacy find-in-project key = %q", goos, got)
		}
		if got := Preferred(km.KeysFor(Global, "file.save"), true).String(); got != "ctrl+s" {
			t.Errorf("%s save key = %q (Cmd keys rarely reach terminal apps)", goos, got)
		}
	}
	// Every command with a default binding must stay reachable in a legacy
	// terminal, through some key.
	for _, goos := range []string{"linux", "darwin", "windows"} {
		km, _ := New(Defaults(goos), nil)
		seen := map[string]bool{}
		for _, b := range km.Bindings() {
			key := b.Context + "/" + b.Command
			if seen[key] {
				continue
			}
			seen[key] = true
			if Preferred(km.KeysFor(b.Context, b.Command), false) == nil {
				t.Errorf("%s: %s has no key that works in a legacy terminal", goos, key)
			}
		}
	}
}

// Nothing a legacy terminal can send (single bytes, Alt = Esc prefix, xterm
// cursor/function keys with modifiers) may decode to a chord that Legacy()
// says needs extended reporting: the app treats such a chord as proof that
// the terminal supports it.
func TestLegacyBytesDecodeToLegacyChords(t *testing.T) {
	var inputs []string
	for b := 0; b < 0x80; b++ {
		if b == 0x1b {
			continue
		}
		inputs = append(inputs, string(rune(b)), "\x1b"+string(rune(b)))
	}
	for _, m := range []string{"2", "3", "4", "5", "6", "7", "8"} {
		for _, k := range []string{"A", "B", "C", "D", "H", "F", "P", "Q", "R", "S"} {
			inputs = append(inputs, "\x1b[1;"+m+k)
		}
		for _, n := range []string{"2", "3", "5", "6", "15", "17", "18", "19", "20", "21", "23", "24"} {
			inputs = append(inputs, "\x1b["+n+";"+m+"~")
		}
	}
	inputs = append(inputs, "\x1b[Z", "\x1bOP", "\x1bOA")
	q := make(chan tcell.Event, 4096)
	for _, in := range inputs {
		tcell.NewInputProcessor(q).ScanUTF8([]byte(in))
	}
	deadline := time.After(300 * time.Millisecond)
	for {
		select {
		case ev := <-q:
			k, ok := ev.(*tcell.EventKey)
			if !ok {
				continue
			}
			c, _, text := FromEvent(k)
			if !text && !c.Legacy() {
				t.Errorf("legacy input decoded to %q (key %d rune %q mod %d), which Legacy() rejects", c.String(), k.Key(), k.Rune(), k.Modifiers())
			}
		case <-deadline:
			return
		}
	}
}

func TestLegacyAltKeys(t *testing.T) {
	for raw, want := range map[string]string{
		"\x1b\x7f": "alt+backspace", // Option+Backspace with Option as Meta
		"\x1b\r":   "alt+enter",
		"\x1bj":    "alt+j",
		"\x1bJ":    "alt+shift+j",
	} {
		evs := eventsFor(t, raw)
		if len(evs) == 0 {
			t.Errorf("%q: no event", raw)
			continue
		}
		if c, _, _ := FromEvent(evs[len(evs)-1]); c.String() != want {
			t.Errorf("%q: %q, want %q", raw, c.String(), want)
		}
	}
}
