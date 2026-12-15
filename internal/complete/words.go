package complete

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"unicode"
	"unicode/utf8"
)

// Limits on what a WordSet keeps, so that a huge project cannot use much
// memory.
const (
	maxWords          = 60000
	maxReceivers      = 20000
	maxMembersPerRecv = 300
	maxLineBytes      = 2000 // longer lines are usually minified code or data
)

// WordSet counts the identifiers of some text. It also remembers which names
// were used after "x." for each x, so that suggestions after a dot work in
// any language.
type WordSet struct {
	Count   map[string]int            // identifier → occurrences
	Dotted  map[string]int            // identifiers that followed a dot
	Members map[string]map[string]int // receiver → member → occurrences
}

// NewWordSet returns an empty set.
func NewWordSet() *WordSet {
	return &WordSet{Count: map[string]int{}, Dotted: map[string]int{}, Members: map[string]map[string]int{}}
}

// Scan calls fn for each identifier in line that is at least two characters
// long and does not start with a digit, with its byte range. When the
// identifier follows a dot, dotted is true and recv is the identifier before
// the dot, if there is one ("" after "f().").
func Scan(line string, fn func(start, end int, recv string, dotted bool)) {
	if len(line) > maxLineBytes {
		return
	}
	prevStart, prevEnd := -1, -1
	for i := 0; i < len(line); {
		r, sz := utf8.DecodeRuneInString(line[i:])
		if !IsIdentRune(r) {
			i += sz
			continue
		}
		start := i
		for i < len(line) {
			r2, sz2 := utf8.DecodeRuneInString(line[i:])
			if !IsIdentRune(r2) {
				break
			}
			i += sz2
		}
		if !unicode.IsDigit(r) && utf8.RuneCountInString(line[start:i]) >= 2 {
			dotted := start > 0 && line[start-1] == '.' && !(start > 1 && line[start-2] == '.')
			recv := ""
			if dotted && prevEnd == start-1 {
				recv = line[prevStart:prevEnd]
			}
			fn(start, i, recv, dotted)
		}
		prevStart, prevEnd = start, i
	}
}

// AddLine counts the identifiers of line. The identifier that contains byte
// skip, or ends at it, is left out (the word being typed); pass -1 to count
// everything.
func (w *WordSet) AddLine(line string, skip int) {
	Scan(line, func(s, e int, recv string, dotted bool) {
		if skip >= s && skip <= e {
			return
		}
		w.add(line[s:e], recv, dotted)
	})
}

func (w *WordSet) add(word, recv string, dotted bool) {
	if _, ok := w.Count[word]; ok || len(w.Count) < maxWords {
		w.Count[word]++
	}
	if !dotted {
		return
	}
	if _, ok := w.Dotted[word]; ok || len(w.Dotted) < maxWords {
		w.Dotted[word]++
	}
	if recv == "" {
		return
	}
	m := w.Members[recv]
	if m == nil {
		if len(w.Members) >= maxReceivers {
			return
		}
		m = map[string]int{}
		w.Members[recv] = m
	}
	if _, ok := m[word]; ok || len(m) < maxMembersPerRecv {
		m[word]++
	}
}

// AddText counts the identifiers of every line of text.
func (w *WordSet) AddText(text []byte) {
	sc := bufio.NewScanner(bytes.NewReader(text))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		w.AddLine(sc.Text(), -1)
	}
}

// ScanFiles counts the identifiers of project files (paths relative to
// root): at most maxFiles of them and maxBytes in all, skipping files over
// 1 MB and anything that looks binary. It stops early when ctx is done.
func ScanFiles(ctx context.Context, root string, rels []string, maxFiles int, maxBytes int64) *WordSet {
	w := NewWordSet()
	var total int64
	n := 0
	for _, rel := range rels {
		if n >= maxFiles || total >= maxBytes || ctx.Err() != nil {
			break
		}
		p := filepath.Join(root, rel)
		fi, err := os.Stat(p)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > 1<<20 {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil || bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
			continue
		}
		total += int64(len(data))
		n++
		w.AddText(data)
	}
	return w
}
