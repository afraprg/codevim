package main

import (
	"os"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/keymap"
	"codevim/internal/termcaps"
)

func TestKeyTest(t *testing.T) {
	s := tcell.NewSimulationScreen("UTF-8")
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	s.SetSize(120, 20)
	km, _ := keymap.New(keymap.Defaults("linux"), nil)
	done := make(chan struct{})
	go func() {
		keyTest(s, termcaps.Caps{Answered: true, Program: "Terminal.app"}, km, false)
		close(done)
	}()
	s.InjectKey(tcell.KeyCtrlF, 0, tcell.ModCtrl)
	s.InjectKey(tcell.KeyRune, 'F', tcell.ModCtrl|tcell.ModShift)
	s.InjectKey(tcell.KeyEscape, 0, 0)
	s.InjectKey(tcell.KeyEscape, 0, 0)
	<-done
	cells, w, h := s.GetContents()
	var b strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			b.WriteRune(cells[y*w+x].Runes[0])
		}
		b.WriteByte('\n')
	}
	screen := b.String()
	for _, want := range []string{"Terminal.app", "arrives as Ctrl+letter", "Fix: Terminal.app cannot report", "Ctrl+F", "runs find.find", "Ctrl+Shift+F", "runs find.inProject", "[extended encoding]"} {
		if !strings.Contains(screen, want) {
			t.Errorf("missing %q in\n%s", want, screen)
		}
	}
}

func TestParseKeysFlag(t *testing.T) {
	c, err := parseArgs([]string{"--keys"}, t.TempDir(), os.Stat)
	if err != nil || !c.keys {
		t.Fatalf("--keys: %+v %v", c, err)
	}
	if !strings.Contains(usage, "--keys") {
		t.Fatal("--keys missing from --help")
	}
}
