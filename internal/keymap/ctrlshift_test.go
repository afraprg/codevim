package keymap

import "testing"

// Every way a terminal can encode Ctrl+Shift+A / Ctrl+Shift+F must reach the
// command palette / find in project, on Linux and macOS defaults.
func TestCtrlShiftLetterEncodings(t *testing.T) {
	cases := []struct {
		raw, chord, cmd string
	}{
		{"\x1b[97;6u", "ctrl+shift+a", "view.commandPalette"},    // kitty (base key)
		{"\x1b[65;6u", "ctrl+shift+a", "view.commandPalette"},    // CSI u with shifted key (iTerm2, xterm formatOtherKeys=1)
		{"\x1b[27;6;65~", "ctrl+shift+a", "view.commandPalette"}, // xterm modifyOtherKeys=2
		{"\x1b[27;6;97~", "ctrl+shift+a", "view.commandPalette"},
		{"\x1b[102;6u", "ctrl+shift+f", "find.inProject"},
		{"\x1b[70;6u", "ctrl+shift+f", "find.inProject"},
		{"\x1b[27;6;70~", "ctrl+shift+f", "find.inProject"},
		{"\x1b[70;33;6;1;24;1_", "ctrl+shift+f", "find.inProject"}, // Windows Terminal win32-input-mode
		{"\x1b[65;30;1;1;24;1_", "ctrl+shift+a", "view.commandPalette"},
		{"\x01", "ctrl+a", "edit.selectAll"}, // legacy: Shift is lost
		{"\x06", "ctrl+f", "find.find"},
	}
	for _, goos := range []string{"linux", "darwin"} {
		km, _ := New(Defaults(goos), nil)
		for _, c := range cases {
			evs := eventsFor(t, c.raw)
			if len(evs) == 0 {
				t.Errorf("%q: no event", c.raw)
				continue
			}
			ch, _, _ := FromEvent(evs[len(evs)-1])
			if ch.String() != c.chord {
				t.Errorf("%q: chord %q, want %q", c.raw, ch.String(), c.chord)
				continue
			}
			if cmd, _ := km.Lookup(Global, Sequence{ch}); cmd != c.cmd {
				t.Errorf("%s %q: command %q, want %q", goos, c.raw, cmd, c.cmd)
			}
		}
	}
}
