package app

import (
	"testing"

	"github.com/gdamore/tcell/v2"
)

// countScreen records the cells a frameScreen gives tcell.
type countScreen struct {
	tcell.Screen // nil: only the methods below are called
	w, h         int
	puts         map[[2]int]string
}

func (s *countScreen) Size() (int, int) { return s.w, s.h }
func (s *countScreen) Show()            {}
func (s *countScreen) Sync()            {}
func (s *countScreen) Put(x, y int, str string, style tcell.Style) (string, int) {
	s.puts[[2]int{x, y}] = str
	return "", 1
}

func TestFrameScreenSendsOnlyChangedCells(t *testing.T) {
	cs := &countScreen{w: 10, h: 3, puts: map[[2]int]string{}}
	f := newFrameScreen(cs)
	frame := func(text string) map[[2]int]string {
		cs.puts = map[[2]int]string{}
		f.Fill(' ', tcell.StyleDefault)
		for i, r := range text {
			f.SetContent(i, 1, r, nil, tcell.StyleDefault)
		}
		f.Show()
		return cs.puts
	}
	if got := frame("hello"); len(got) != 30 {
		t.Fatalf("first frame sent %d cells, want all 30", len(got))
	}
	if got := frame("hello"); len(got) != 0 {
		t.Fatalf("the same frame again sent %v", got)
	}
	if got := frame("help"); len(got) != 2 || got[[2]int{3, 1}] != "p" || got[[2]int{4, 1}] != " " {
		t.Fatalf("changing two cells sent %v", got)
	}

	// A colour of ColorNone keeps the cell's own, as in tcell.
	red := tcell.StyleDefault.Background(tcell.ColorRed)
	f.SetContent(0, 0, 'x', nil, red)
	f.SetContent(0, 0, 'y', nil, tcell.StyleDefault.Foreground(tcell.ColorBlue).Background(tcell.ColorNone))
	if _, _, st, _ := f.GetContent(0, 0); st != red.Foreground(tcell.ColorBlue) {
		t.Fatalf("style = %v, want the background kept", st)
	}

	// After a resize every cell is sent again.
	cs.w, cs.h = 12, 3
	if got := frame("help"); len(got) != 36 {
		t.Fatalf("frame after a resize sent %d cells, want all 36", len(got))
	}
}
