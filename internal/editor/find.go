package editor

import (
	"regexp"
	"strings"
)

// SearchOptions configures in-file search.
type SearchOptions struct {
	Query         string
	CaseSensitive bool
	WholeWord     bool
	Regex         bool
}

// Match is a search hit within a single line.
type Match struct {
	Start, End Pos
}

// Searcher is a compiled search.
type Searcher struct {
	opts SearchOptions
	re   *regexp.Regexp
}

// NewSearcher compiles opts. An empty query yields a nil searcher.
func NewSearcher(opts SearchOptions) (*Searcher, error) {
	if opts.Query == "" {
		return nil, nil
	}
	pat := opts.Query
	if !opts.Regex {
		pat = regexp.QuoteMeta(pat)
	}
	if !opts.CaseSensitive {
		pat = "(?i)" + pat
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return nil, err
	}
	return &Searcher{opts: opts, re: re}, nil
}

// Regexp returns the compiled expression.
func (s *Searcher) Regexp() *regexp.Regexp { return s.re }

// Options returns the options used to compile the searcher.
func (s *Searcher) Options() SearchOptions { return s.opts }

// FindInLine returns matches in a line as byte ranges.
func (s *Searcher) FindInLine(line string) [][2]int {
	if s == nil {
		return nil
	}
	var out [][2]int
	for _, m := range s.re.FindAllStringIndex(line, -1) {
		if m[0] == m[1] {
			continue // ignore empty matches (e.g. "a*")
		}
		if s.opts.WholeWord && !isWholeWord(line, m[0], m[1]) {
			continue
		}
		out = append(out, [2]int{m[0], m[1]})
	}
	return out
}

// FindAll returns up to limit matches in the document (limit <= 0: no limit).
func (s *Searcher) FindAll(d *Document, limit int) []Match {
	if s == nil {
		return nil
	}
	var out []Match
	for ln := 0; ln < d.LineCount(); ln++ {
		line := d.Line(ln)
		if !s.opts.Regex && !s.opts.CaseSensitive {
			// Cheap pre-filter for the common literal case.
			if !containsFold(line, s.opts.Query) {
				continue
			}
		}
		for _, m := range s.FindInLine(line) {
			out = append(out, Match{Start: Pos{Line: ln, Col: m[0]}, End: Pos{Line: ln, Col: m[1]}})
			if limit > 0 && len(out) >= limit {
				return out
			}
		}
	}
	return out
}

func containsFold(s, sub string) bool {
	if len(sub) > len(s) {
		return false
	}
	isASCII := true
	for i := 0; i < len(sub); i++ {
		if sub[i] >= 0x80 {
			isASCII = false
			break
		}
	}
	if !isASCII {
		return true // let the regexp decide
	}
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

// Expand returns the replacement text for a match, expanding $1-style group
// references when the search is a regular expression.
func (s *Searcher) Expand(d *Document, m Match, repl string) string {
	if !s.opts.Regex {
		return repl
	}
	line := d.Line(m.Start.Line)
	for _, sm := range s.re.FindAllStringSubmatchIndex(line, -1) {
		if sm[0] == m.Start.Col && sm[1] == m.End.Col {
			return string(s.re.ExpandString(nil, repl, line, sm))
		}
	}
	return repl
}

// Next returns the first match at or after p (wrapping). ok is false if none.
func Next(matches []Match, p Pos) (int, bool) {
	if len(matches) == 0 {
		return 0, false
	}
	for i, m := range matches {
		if p.LessEq(m.Start) {
			return i, true
		}
	}
	return 0, true
}

// Prev returns the last match before p (wrapping).
func Prev(matches []Match, p Pos) (int, bool) {
	if len(matches) == 0 {
		return 0, false
	}
	for i := len(matches) - 1; i >= 0; i-- {
		if matches[i].Start.Less(p) {
			return i, true
		}
	}
	return len(matches) - 1, true
}

// ReplaceMatch replaces one match and selects the replacement.
func (v *View) ReplaceMatch(s *Searcher, m Match, repl string) {
	text := s.Expand(v.Doc, m, repl)
	v.transaction(KindOther, func() {
		c := v.Doc.Replace(m.Start, m.End, text)
		v.Cursors = []Cursor{{Pos: c.NewEnd, Anchor: c.NewEnd, Goal: -1, id: v.primary}}
	})
}

// ReplaceAll replaces every match in one undoable step and returns the count.
func (v *View) ReplaceAll(s *Searcher, repl string) int {
	matches := s.FindAll(v.Doc, 0)
	if len(matches) == 0 {
		return 0
	}
	texts := make([]string, len(matches))
	for i, m := range matches {
		texts[i] = s.Expand(v.Doc, m, repl)
	}
	v.transaction(KindOther, func() {
		for i := len(matches) - 1; i >= 0; i-- {
			v.Doc.Replace(matches[i].Start, matches[i].End, texts[i])
		}
	})
	return len(matches)
}
