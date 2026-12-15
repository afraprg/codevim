package termcaps

import "testing"

func TestParse(t *testing.T) {
	cases := []struct {
		name, reply                    string
		answered, kitty, modkeys, done bool
	}{
		{"legacy (Terminal.app)", "\x1b[?1;2c", true, false, false, true},
		{"kitty", "\x1b[?0u\x1b[?62;22c", true, true, false, true},
		{"xterm", "\x1b[>4;0m\x1b[?64;1;2;6;9;15;18;21;22c", true, false, true, true},
		{"xterm no value", "\x1b[>4m\x1b[?1;2c", true, false, true, true},
		{"partial", "\x1b[?1u", true, true, false, false},
		{"nothing", "", false, false, false, false},
	}
	for _, c := range cases {
		got, done := parse([]byte(c.reply))
		if got.Answered != c.answered || got.Kitty != c.kitty || got.ModifyOtherKeys != c.modkeys || done != c.done {
			t.Errorf("%s: %+v done=%v", c.name, got, done)
		}
		if got.Extended() != (c.kitty || c.modkeys) {
			t.Errorf("%s: Extended", c.name)
		}
	}
}

func TestAdvice(t *testing.T) {
	t.Setenv("TMUX", "")
	if (Caps{Program: "Terminal.app"}).Advice() == "" || (Caps{Program: "iTerm2"}).Advice() == "" {
		t.Fatal("missing advice")
	}
	if (Caps{Program: "SomethingElse"}).Advice() != "" {
		t.Fatal("unexpected advice")
	}
}
