package termpanel

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/hinshun/vt10x"
)

func filtered(chunks ...string) string {
	var f csiFilter
	var out []byte
	for _, c := range chunks {
		out = f.filter(out, []byte(c))
	}
	return string(out)
}

func TestFilterCapsCounts(t *testing.T) {
	cases := []struct{ in, want string }{
		{"\x1b[2147483647I", "\x1b[9999I"},
		{"\x1b[99999Z", "\x1b[9999Z"},
		{"\x1b[-1@", "\x1b[0@"},
		{"x\x1b[-5P", "x\x1b[0P"},
		{"\x1b[5;-3H", "\x1b[5;0H"},
		{"\x1b[?99999h", "\x1b[?9999h"},
		// Left alone: numbers in range, modes, colours, text and strings.
		{"\x1b[?1049h\x1b[?2004h\x1b[?2026l", "\x1b[?1049h\x1b[?2004h\x1b[?2026l"},
		{"\x1b[38;2;255;128;0mhi\x1b[0m", "\x1b[38;2;255;128;0mhi\x1b[0m"},
		{"\x1b[9999I", "\x1b[9999I"},
		{"order 2147483647 shipped", "order 2147483647 shipped"},
		{"\x1b]0;2147483647\x07", "\x1b]0;2147483647\x07"},
		{"\x1b]2;99999\x1b\\after", "\x1b]2;99999\x1b\\after"},
		{"\x1b[H\x1b[2J", "\x1b[H\x1b[2J"},
		// Control codes inside a CSI run at once, as vt10x runs them.
		{"\x1b[21\r47483647I", "\x1b[\r9999I"},
		// ESC drops an unfinished CSI; CAN and SUB clear its arguments.
		{"\x1b[99999\x1b[3I", "\x1b[\x1b[3I"},
		{"\x1b[99999\x18" + "7I", "\x1b[\x18" + "7I"},
		// A number Atoi rejects ends vt10x's arguments; it is left as it is.
		{"\x1b[99999999999999999999I", "\x1b[99999999999999999999I"},
	}
	for _, c := range cases {
		if got := filtered(c.in); got != c.want {
			t.Errorf("filter(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFilterAcrossChunks(t *testing.T) {
	if got, want := filtered("ab\x1b", "[2147", "483647", "I", "cd"), "ab\x1b[9999Icd"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := filtered("\x1b]0;tit", "le 99999\x07\x1b[99999", "A"), "\x1b]0;title 99999\x07\x1b[9999A"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// These used to make vt10x loop for minutes or panic.
func TestFilteredHugeCountsAreQuick(t *testing.T) {
	vt := vt10x.New(vt10x.WithSize(80, 24))
	done := make(chan struct{})
	go func() {
		defer close(done)
		vt.Write([]byte(filtered("x\x1b[2147483647I\x1b[2147483647Z\x1b[-1@\x1b[-5P\x1b[-9L\x1b[-9M\x1b[-9S\x1b[-9X")))
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("still running after 2s")
	}
}

// With numbers in range the filter must change nothing: the same random
// output, cut at random places, gives the same screen with and without it.
func TestFilterKeepsTheScreen(t *testing.T) {
	nums := []string{"", "0", "1", "2", "3", "7", "12", "25", "80", "255", "1049", "2004", "9999", "0007"}
	finals := "@ABCDEFGHIJKLMPSTXZ`abcdefghlmnqrsu"
	extras := []string{"\x1b]0;a title\x07", "\x1b]2;x\x1b\\", "\x1bP1$r\x1b\\", "日本", "🙂", "é", "\x1b#8", "\x1b(0lqk\x1b(B",
		"\x1bc", "\x1b7", "\x1b8", "\x1bD", "\x1bM", "\x1bE", "\x1bH", "\r\n", "\t", "\b", "word ", "\x1b[", "\x18", "\x1a", "\x01", "\x7f", "\xff", "ı", "ŀ", "Ż"}
	for seed := 0; seed < 1500; seed++ {
		r := rand.New(rand.NewSource(int64(seed)))
		var b strings.Builder
		for i := 0; i < 40; i++ {
			if r.Intn(3) == 0 {
				b.WriteString(extras[r.Intn(len(extras))])
				continue
			}
			b.WriteString("\x1b[")
			if r.Intn(4) == 0 {
				b.WriteString("?")
			}
			for j := r.Intn(4); j >= 0; j-- {
				b.WriteString(nums[r.Intn(len(nums))])
				if j > 0 {
					b.WriteString(";")
				}
				if r.Intn(10) == 0 {
					b.WriteString(extras[r.Intn(len(extras))]) // a control or rune inside the CSI
				}
			}
			b.WriteByte(finals[r.Intn(len(finals))])
		}
		stream := b.String()
		w, h := 1+r.Intn(60), 1+r.Intn(20)
		plain, through := vt10x.New(vt10x.WithSize(w, h)), vt10x.New(vt10x.WithSize(w, h))
		var f csiFilter
		var pending []byte
		for rest := []byte(stream); len(rest) > 0; {
			n := min(len(rest), 1+r.Intn(12))
			chunk := append(pending, rest[:n]...)
			rest = rest[n:]
			cut := len(chunk)
			for cut > 0 && !fullRunesUpTo(chunk, cut) {
				cut--
			}
			if len(rest) == 0 {
				cut = len(chunk)
			}
			plain.Write(chunk[:cut])
			through.Write(f.filter(nil, chunk[:cut]))
			pending = append([]byte(nil), chunk[cut:]...)
		}
		if a, b := screen(plain), screen(through); a != b {
			al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
			for i := range al {
				if al[i] != bl[i] {
					t.Fatalf("seed %d (%dx%d): the filter changed line %d for %q\nwithout: %.300s\nwith:    %.300s", seed, w, h, i, stream, al[i], bl[i])
				}
			}
		}
	}
}

// fullRunesUpTo reports whether b[:n] does not end inside a UTF-8 sequence,
// as readLoop ensures before it filters.
func fullRunesUpTo(b []byte, n int) bool {
	for i := n - 1; i >= 0 && i >= n-4; i-- {
		if b[i] < 0x80 || b[i] >= 0xc0 {
			return b[i] < 0x80 || n-i >= seqLen(b[i])
		}
	}
	return true
}

func seqLen(lead byte) int {
	switch {
	case lead >= 0xf0:
		return 4
	case lead >= 0xe0:
		return 3
	default:
		return 2
	}
}

func screen(vt vt10x.Terminal) string {
	vt.Lock()
	defer vt.Unlock()
	cols, rows := vt.Size()
	var b strings.Builder
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			g := vt.Cell(x, y)
			fmt.Fprintf(&b, "%c", g.Char)
			if g.FG != vt10x.DefaultFG || g.BG != vt10x.DefaultBG || g.Mode != 0 {
				fmt.Fprintf(&b, "{%d.%d.%d}", g.FG, g.BG, g.Mode)
			}
		}
		b.WriteString("\n")
	}
	c := vt.Cursor()
	fmt.Fprintf(&b, "cursor %d,%d visible %v mode %d title %q", c.X, c.Y, vt.CursorVisible(), vt.Mode(), vt.Title())
	return b.String()
}

// Whatever a program prints, the filtered emulator neither panics nor hangs.
func TestFilteredWildOutput(t *testing.T) {
	alpha := []byte("\x1b\x1b\x1b[[[[];;;;?>-+0123456789012345678901234567890ABCDEFGHIJKLMPSTXZ@`abcdefghlmnqrsu78DEHM()#%=\r\n\t\b\x07\x0e\x0f\x18x日 ")
	nums := []string{"2147483647", "4294967296", "9223372036854775807", "-1", "-2147483648", "65536", "99999"}
	start := time.Now()
	for seed := 0; seed < 4000; seed++ {
		r := rand.New(rand.NewSource(int64(seed)))
		w, h := 1+r.Intn(100), 1+r.Intn(40)
		vt := vt10x.New(vt10x.WithSize(w, h))
		var f csiFilter
		var log []string
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Fatalf("seed %d: panic %v after %q", seed, p, log[max(0, len(log)-6):])
				}
			}()
			for i := 0; i < 30; i++ {
				switch r.Intn(6) {
				case 0:
					w, h = 1+r.Intn(100), 1+r.Intn(40)
					vt.Resize(w, h)
					log = append(log, fmt.Sprintf("resize %dx%d", w, h))
					continue
				case 1:
					s := "\x1b[" + nums[r.Intn(len(nums))] + string(alpha[r.Intn(len(alpha))])
					log = append(log, s)
					vt.Write(f.filter(nil, []byte(s)))
					continue
				}
				b := make([]byte, 1+r.Intn(40))
				for j := range b {
					b[j] = alpha[r.Intn(len(alpha))]
				}
				log = append(log, string(b))
				vt.Write(f.filter(nil, b))
			}
		}()
	}
	if d := time.Since(start); d > 30*time.Second {
		t.Errorf("took %v", d)
	}
}
