package keymap

import (
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
)

// eventsFor feeds raw terminal bytes through tcell's real input parser.
func eventsFor(t *testing.T, raw string) []*tcell.EventKey {
	t.Helper()
	q := make(chan tcell.Event, 16)
	tcell.NewInputProcessor(q).ScanUTF8([]byte(raw))
	var out []*tcell.EventKey
	timeout := time.After(120 * time.Millisecond) // lone ESC needs the escape timeout
	for {
		select {
		case ev := <-q:
			if k, ok := ev.(*tcell.EventKey); ok {
				out = append(out, k)
			}
		case <-timeout:
			return out
		}
	}
}

func TestFromEventLegacyAndModernEncodings(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"\x13", "ctrl+s"},
		{"\x1f", "ctrl+/"},              // legacy Ctrl+/
		{"\x1b[47;5u", "ctrl+/"},        // kitty Ctrl+/
		{"\x1b[27;5;47~", "ctrl+/"},     // modifyOtherKeys Ctrl+/
		{"\x1b[122;6u", "ctrl+shift+z"}, // kitty
		{"\x1b[27;6;90~", "ctrl+shift+z"},
		{"\x1a", "ctrl+z"},
		{"\x1bj", "alt+j"},
		{"\x1bJ", "alt+shift+j"},
		{"\x1b[106;4u", "alt+shift+j"},
		{"\x1b[1;4A", "alt+shift+up"},
		{"\x1b[6;5~", "ctrl+pgdn"},
		{"\x1b[9;5u", "ctrl+tab"},
		{"\x1b[9;6u", "ctrl+shift+tab"},
		{"\x1b[Z", "shift+tab"},
		{"\x1b[115;9u", "cmd+s"},
		{"\x1b[127;5u", "ctrl+backspace"},
		{"\x1b\x7f", "alt+backspace"},
		{"\x7f", "backspace"},
		{"\x00", "ctrl+space"},
		{"\x1b[96;5u", "ctrl+`"},
		{"\x1bOP", "f1"},
		{"\x1b[24;3~", "alt+f12"},
		{"\x1b[13;2u", "shift+enter"},
		{"\r", "enter"},
		{"\x1b\x18", "ctrl+alt+x"},
		{"\x1b[106;8u", "ctrl+alt+shift+j"},
		{"\x1d", "ctrl+]"},
	}
	for _, c := range cases {
		evs := eventsFor(t, c.raw)
		if len(evs) != 1 {
			t.Fatalf("%q: %d events", c.raw, len(evs))
		}
		ch, _, isText := FromEvent(evs[0])
		if isText {
			t.Fatalf("%q: reported as text", c.raw)
		}
		if ch.String() != c.want {
			t.Errorf("%q: got %s, want %s", c.raw, ch, c.want)
		}
	}
	for _, raw := range []string{"a", "A", "é", "日"} {
		evs := eventsFor(t, raw)
		_, r, isText := FromEvent(evs[0])
		if !isText || string(r) != raw {
			t.Errorf("%q: text=%v rune=%q", raw, isText, r)
		}
	}
}

func TestParseChord(t *testing.T) {
	cases := map[string]string{
		"Ctrl+Shift+Z":     "ctrl+shift+z",
		"ctrl+Z":           "ctrl+shift+z",
		"cmd+s":            "cmd+s",
		"super+s":          "cmd+s",
		"option+left":      "alt+left",
		"ctrl++":           "ctrl++",
		"PageDown":         "pgdn",
		"F12":              "f12",
		"shift+alt+ctrl+j": "ctrl+alt+shift+j",
	}
	for in, want := range cases {
		c, err := ParseChord(in)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if c.String() != want {
			t.Errorf("%s: got %s want %s", in, c, want)
		}
	}
	for _, bad := range []string{"", "hyperctrl+x", "ctrl+nosuchkey"} {
		if _, err := ParseChord(bad); err == nil {
			t.Errorf("%q: expected error", bad)
		}
	}
}

func TestDefaultsHaveNoConflicts(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		k, errs := New(Defaults(goos), nil)
		if len(errs) > 0 {
			t.Fatal(errs)
		}
		if len(k.Conflicts) > 0 {
			t.Errorf("%s conflicts: %+v", goos, k.Conflicts)
		}
	}
}

func TestLookupSequencesAndContexts(t *testing.T) {
	k, _ := New(Defaults("linux"), nil)
	seq := func(s string) Sequence {
		q, err := ParseSequence(s)
		if err != nil {
			t.Fatal(err)
		}
		return q
	}
	if cmd, _ := k.Lookup(Global, seq("ctrl+s")); cmd != "file.save" {
		t.Fatalf("ctrl+s -> %q", cmd)
	}
	if cmd, prefix := k.Lookup(Global, seq("ctrl+k")); cmd != "" || !prefix {
		t.Fatalf("ctrl+k -> %q %v", cmd, prefix)
	}
	if cmd, _ := k.Lookup(Global, seq("ctrl+k f")); cmd != "find.inProject" {
		t.Fatalf("ctrl+k f -> %q", cmd)
	}
	if cmd, _ := k.Lookup(Explorer, seq("enter")); cmd != "explorer.open" {
		t.Fatalf("explorer enter -> %q", cmd)
	}
	if cmd, _ := k.Lookup(Explorer, seq("ctrl+s")); cmd != "file.save" {
		t.Fatalf("explorer falls back to global: %q", cmd)
	}
	mk, _ := New(Defaults("darwin"), nil)
	if cmd, _ := mk.Lookup(Global, seq("ctrl+g")); cmd != "edit.selectNextOccurrence" {
		t.Fatalf("mac ctrl+g -> %q", cmd)
	}
	if cmd, _ := mk.Lookup(Global, seq("cmd+l")); cmd != "nav.gotoLine" {
		t.Fatalf("mac cmd+l -> %q", cmd)
	}
}

func TestUserOverridesAndConflicts(t *testing.T) {
	user, err := ParseUser(`
"edit.redo" = ["ctrl+y"]          # steals ctrl+y from edit.deleteLine
"nav.gotoLine" = []                # unbind
"my.a" = "f9"
"my.b" = ["f9"]                    # conflict with my.a
"my.c" = "ctrl+j"
"my.d" = "ctrl+j x"                # prefix conflict
[explorer]
"explorer.newFile" = ["a"]
`)
	if err != nil {
		t.Fatal(err)
	}
	k, errs := New(Defaults("linux"), user)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	seq := func(s string) Sequence { q, _ := ParseSequence(s); return q }
	if cmd, _ := k.Lookup(Global, seq("ctrl+y")); cmd != "edit.redo" {
		t.Fatalf("ctrl+y -> %q", cmd)
	}
	if cmd, _ := k.Lookup(Global, seq("ctrl+shift+z")); cmd != "" {
		t.Fatalf("old redo key still bound to %q", cmd)
	}
	if cmd, _ := k.Lookup(Global, seq("ctrl+g")); cmd != "" {
		t.Fatalf("unbound key still bound to %q", cmd)
	}
	if cmd, _ := k.Lookup(Explorer, seq("a")); cmd != "explorer.newFile" {
		t.Fatalf("explorer a -> %q", cmd)
	}
	if cmd, _ := k.Lookup(Explorer, seq("n")); cmd != "" {
		t.Fatalf("explorer n should be unbound, got %q", cmd)
	}
	if len(k.Conflicts) != 2 {
		t.Fatalf("conflicts = %+v", k.Conflicts)
	}
	if _, err := ParseUser(`"x" = 3`); err == nil {
		t.Fatal("expected type error")
	}
}
