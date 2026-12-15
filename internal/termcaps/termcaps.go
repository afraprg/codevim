// Package termcaps asks the terminal which keyboard protocols it supports.
//
// Legacy terminals send the same byte for Ctrl+Shift+A and Ctrl+A, so
// shortcuts that need Shift (or Cmd) with Ctrl only work when the terminal
// implements the kitty keyboard protocol or xterm's modifyOtherKeys. tcell
// turns those protocols on when present but cannot tell whether they are;
// Probe finds out before tcell takes over the terminal.
package termcaps

import (
	"os"
	"regexp"
)

// Caps describes the keyboard reporting of the terminal.
type Caps struct {
	Answered        bool   // the terminal replied to the probe
	Kitty           bool   // kitty keyboard protocol (CSI ? flags u)
	ModifyOtherKeys bool   // xterm modifyOtherKeys (XTQMODKEYS reply)
	Win32Input      bool   // Windows Terminal win32-input-mode
	Program         string // TERM_PROGRAM / known emulator name, if any
}

// Extended reports whether Ctrl+Shift+letter and similar combinations can
// be told apart from their legacy twins.
func (c Caps) Extended() bool { return c.Kitty || c.ModifyOtherKeys || c.Win32Input }

// The probe: kitty flags query, XTQMODKEYS for modifyOtherKeys, and primary
// device attributes, which every terminal answers, as the end marker.
const query = "\x1b[?u" + "\x1b[?4m" + "\x1b[c"

var (
	kittyReply = regexp.MustCompile(`\x1b\[\?(\d+)u`)
	modkeysRep = regexp.MustCompile(`\x1b\[>4(?:;(\d*))?m`)
	da1Reply   = regexp.MustCompile(`\x1b\[\?[\d;]*c`)
)

// parse interprets the terminal's replies to query.
func parse(reply []byte) (c Caps, complete bool) {
	if m := kittyReply.FindSubmatch(reply); m != nil {
		c.Kitty = true
		c.Answered = true
	}
	if m := modkeysRep.FindSubmatch(reply); m != nil {
		c.ModifyOtherKeys = true
		c.Answered = true
	}
	if da1Reply.Match(reply) {
		c.Answered = true
		complete = true
	}
	return c, complete
}

// program names the terminal emulator from the environment.
func program() string {
	switch {
	case os.Getenv("TERMINAL_EMULATOR") == "JetBrains-JediTerm":
		return "JetBrains terminal"
	case os.Getenv("WT_SESSION") != "":
		return "Windows Terminal"
	case os.Getenv("KITTY_WINDOW_ID") != "":
		return "kitty"
	}
	p := os.Getenv("TERM_PROGRAM")
	switch p {
	case "Apple_Terminal":
		return "Terminal.app"
	case "iTerm.app":
		return "iTerm2"
	case "vscode":
		return "VS Code terminal"
	case "":
		return ""
	}
	return p
}

// Advice tells the user how to get Ctrl+Shift shortcuts in this terminal,
// or "" when nothing can be done there.
func (c Caps) Advice() string {
	switch c.Program {
	case "Terminal.app":
		return "Terminal.app cannot report Ctrl+Shift keys; use the Ctrl+K or F-key alternatives, or a terminal such as iTerm2, Ghostty, kitty, WezTerm or Alacritty"
	case "iTerm2":
		return "in iTerm2 enable CSI u key reporting (Settings → Profiles → Keys)"
	case "WezTerm":
		return "in WezTerm set enable_kitty_keyboard = true in wezterm.lua"
	case "tmux":
		return "in tmux add: set -s extended-keys on"
	}
	if os.Getenv("TMUX") != "" {
		return "in tmux add: set -s extended-keys on (and use a terminal that supports it)"
	}
	return ""
}
