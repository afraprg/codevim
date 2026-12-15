package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/config"
	"codevim/internal/keymap"
	"codevim/internal/termcaps"
)

// runKeys is `codevim --keys`: it shows what the terminal reports for each
// key press and which command it triggers, to diagnose shortcuts that "do
// nothing" (usually a terminal sending Ctrl+Shift+F as Ctrl+F).
func runKeys() int {
	caps := termcaps.Probe(150 * time.Millisecond)
	user, err := keymap.LoadUserFile(filepath.Join(config.Dir(), "keybindings.toml"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "codevim: keybindings.toml:", err)
	}
	km, _ := keymap.New(keymap.Defaults(runtime.GOOS), user)
	s, err := tcell.NewScreen()
	if err == nil {
		err = s.Init()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "codevim:", err)
		return 1
	}
	defer s.Fini()
	keyTest(s, caps, km, runtime.GOOS == "darwin")
	return 0
}

// keyTest runs the key diagnostic on s until Esc is pressed twice.
func keyTest(s tcell.Screen, caps termcaps.Caps, km *keymap.Keymap, mac bool) {
	var log []string
	lastEsc := false
	header := func() []string {
		prog := caps.Program
		if prog == "" {
			prog = "unknown"
		}
		yes := func(b bool) string {
			if b {
				return "yes"
			}
			return "no"
		}
		h := []string{
			"codevim key test — press keys to see what arrives; Esc twice to quit",
			fmt.Sprintf("terminal: %s   TERM=%s", prog, os.Getenv("TERM")),
			fmt.Sprintf("kitty keyboard protocol: %s   modifyOtherKeys: %s   answered probe: %s",
				yes(caps.Kitty), yes(caps.ModifyOtherKeys), yes(caps.Answered)),
		}
		if caps.Extended() {
			h = append(h, "Ctrl+Shift+letter shortcuts should arrive intact.")
		} else {
			h = append(h, "Ctrl+Shift+letter arrives as Ctrl+letter here; shortcuts marked † in the Keyboard Shortcuts list will not work.")
			if adv := caps.Advice(); adv != "" {
				h = append(h, "Fix: "+adv)
			}
		}
		return append(h, "")
	}()
	draw := func() {
		s.Clear()
		w, h := s.Size()
		row := 0
		put := func(text string, st tcell.Style) {
			col := 0
			for _, r := range text {
				if col >= w {
					break
				}
				s.SetContent(col, row, r, nil, st)
				col++
			}
			row++
		}
		bold := tcell.StyleDefault.Bold(true)
		for i, l := range header {
			st := tcell.StyleDefault
			if i == 0 {
				st = bold
			}
			put(l, st)
		}
		start := max(0, len(log)-(h-row))
		for _, l := range log[start:] {
			put(l, tcell.StyleDefault)
		}
		s.Show()
	}
	describe := func(ev *tcell.EventKey) string {
		chord, r, text := keymap.FromEvent(ev)
		raw := fmt.Sprintf("tcell %-12q", ev.Name())
		if text {
			return fmt.Sprintf("%s → text %q", raw, r)
		}
		line := fmt.Sprintf("%s → %-18s", raw, chord.Display(mac))
		cmd, prefix := km.Lookup(keymap.Global, keymap.Sequence{chord})
		switch {
		case cmd != "":
			line += " runs " + cmd
		case prefix:
			line += " starts a key sequence"
		default:
			line += " (unbound)"
		}
		if !chord.Legacy() {
			line += "  [extended encoding]"
		}
		return line
	}
	draw()
	for {
		switch ev := s.PollEvent().(type) {
		case nil:
			return
		case *tcell.EventResize:
			s.Sync()
		case *tcell.EventKey:
			esc := ev.Key() == tcell.KeyEscape && ev.Modifiers() == 0
			if esc && lastEsc {
				return
			}
			lastEsc = esc
			log = append(log, describe(ev))
		}
		draw()
	}
}
