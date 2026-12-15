// Package complete ranks code suggestions for the editor's completion popup.
//
// Suggestions come from several sources: identifiers in open documents and in
// the project (for every language), each language's keywords, and, for Go,
// the type checker (scope-aware names and the fields and methods of a value
// after a dot). This package knows nothing about terminals.
package complete

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Kind is what a suggestion names. The popup shows it as a one-letter badge.
type Kind uint8

// Suggestion kinds.
const (
	Word Kind = iota // an identifier seen in the text
	Keyword
	Function
	Method
	Field
	Variable
	Constant
	Type
	Interface
	Package
	NumKinds
)

var kindNames = [NumKinds]string{"word", "keyword", "function", "method", "field", "variable", "constant", "type", "interface", "package"}

// String returns the kind's name ("function").
func (k Kind) String() string {
	if k < NumKinds {
		return kindNames[k]
	}
	return "word"
}

// Badge returns the letter shown in front of a suggestion.
func (k Kind) Badge() rune {
	switch k {
	case Keyword:
		return 'k'
	case Function:
		return 'ƒ'
	case Method:
		return 'm'
	case Field:
		return 'f'
	case Variable:
		return 'v'
	case Constant:
		return 'c'
	case Type:
		return 't'
	case Interface:
		return 'i'
	case Package:
		return 'p'
	}
	return '·'
}

// Item is one suggestion.
type Item struct {
	Label  string // the text inserted
	Kind   Kind
	Params string // shown after the label: "(path string)"
	Detail string // shown on the right: a type, a result, an import path
	// Call is true for functions: accepting one also types the parentheses,
	// with the caret inside them when Params lists any parameters.
	Call  bool
	Boost int // relevance of the source; higher ranks first
}

// HasParams reports whether a call takes arguments.
func (it Item) HasParams() bool { return it.Call && it.Params != "" && it.Params != "()" }

// Ranked is an Item that matched what was typed.
type Ranked struct {
	Item
	Score     int
	Positions []int // byte offsets in Label of the matched characters
}

// IsIdentRune reports whether r can be part of an identifier.
func IsIdentRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// hump reports whether label[i] starts a word inside an identifier:
// the first character, a capital after a lower-case letter or digit, or
// any letter after an underscore.
func hump(label string, i int) bool {
	if i == 0 {
		return true
	}
	r, _ := utf8.DecodeRuneInString(label[i:])
	p, _ := utf8.DecodeLastRuneInString(label[:i])
	switch {
	case p == '_' || p == '$' || p == '-':
		return r != '_'
	case unicode.IsUpper(r) && (unicode.IsLower(p) || unicode.IsDigit(p)):
		return true
	case unicode.IsDigit(r) && !unicode.IsDigit(p):
		return true
	}
	// An upper-case run followed by a word: the "S" in "HTTPServer".
	if unicode.IsUpper(r) && unicode.IsUpper(p) {
		n, _ := utf8.DecodeRuneInString(label[i+utf8.RuneLen(r):])
		return unicode.IsLower(n)
	}
	return false
}

// Match reports whether pattern matches label the way an IDE matches what
// you type: case-insensitively, as a prefix, or by the starts of the words
// in the identifier ("nsm" and "NewSM" both match "NewServeMux"). The first
// character must match the start of a word. Higher scores are better.
func Match(pattern, label string) (score int, positions []int, ok bool) {
	if pattern == "" {
		return 0, nil, true
	}
	if len(pattern) > len(label) {
		return 0, nil, false
	}
	pos := matchHumps(pattern, label)
	if pos == nil {
		return 0, nil, false
	}
	pr := []rune(pattern)
	prev := -2
	for k, i := range pos {
		r, sz := utf8.DecodeRuneInString(label[i:])
		score++
		switch {
		case i == 0:
			score += 8
		case hump(label, i):
			score += 6
		case i != prev:
			score -= 15 // in the middle of a word, apart from the rest
		}
		if i == prev {
			score += 4
		}
		if r == pr[k] {
			score++
		}
		prev = i + sz
	}
	switch {
	case strings.HasPrefix(label, pattern):
		score += 30
	case len(label) >= len(pattern) && strings.EqualFold(label[:len(pattern)], pattern):
		score += 20
	}
	score -= (utf8.RuneCountInString(label) - len(pr)) / 3
	return score, pos, true
}

// matchHumps finds where each rune of pattern occurs in label, preferring,
// in order: the next character, the start of the next word, any later
// character. The first rune must start a word. It returns nil when there is
// no match.
func matchHumps(pattern, label string) []int {
	pr := []rune(pattern)
	for i := range pr {
		pr[i] = unicode.ToLower(pr[i])
	}
	lower := func(i int) (rune, int) {
		r, sz := utf8.DecodeRuneInString(label[i:])
		return unicode.ToLower(r), sz
	}
	pos := make([]int, 0, len(pr))
	i := 0
	for k, want := range pr {
		found := -1
		if k > 0 && i < len(label) {
			if r, _ := lower(i); r == want {
				found = i
			}
		}
		if found < 0 {
			for j := i; j < len(label); {
				r, sz := lower(j)
				if r == want && hump(label, j) {
					found = j
					break
				}
				j += sz
			}
		}
		if found < 0 && k > 0 {
			for j := i; j < len(label); {
				r, sz := lower(j)
				if r == want {
					found = j
					break
				}
				j += sz
			}
		}
		if found < 0 {
			return nil
		}
		pos = append(pos, found)
		_, sz := lower(found)
		i = found + sz
	}
	return pos
}

// Rank returns the items that match pattern, best first, at most limit of
// them (0 for all). An item whose label is exactly what was typed is left
// out: there is nothing to complete.
func Rank(pattern string, items []Item, limit int) []Ranked {
	var out []Ranked
	for _, it := range items {
		if it.Label == pattern {
			continue
		}
		s, pos, ok := Match(pattern, it.Label)
		if !ok {
			continue
		}
		out = append(out, Ranked{Item: it, Score: s*3 + it.Boost, Positions: pos})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if len(a.Label) != len(b.Label) {
			return len(a.Label) < len(b.Label)
		}
		return a.Label < b.Label
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Set collects suggestions from several sources, keeping one item per
// label: the most relevant one, with the richest description.
type Set struct {
	items map[string]*Item
	order []string
}

// NewSet returns an empty set.
func NewSet() *Set { return &Set{items: map[string]*Item{}} }

// Add adds it, or merges it into the item with the same label.
func (s *Set) Add(it Item) {
	if it.Label == "" {
		return
	}
	old, ok := s.items[it.Label]
	if !ok {
		c := it
		s.items[it.Label] = &c
		s.order = append(s.order, it.Label)
		return
	}
	// A typed description beats a plain word; relevance adds up a little
	// when several sources agree.
	if old.Kind == Word && it.Kind != Word || old.Detail == "" && it.Detail != "" {
		boost := max(old.Boost, it.Boost)
		*old = it
		old.Boost = boost
	}
	old.Boost = max(old.Boost, it.Boost) + 1
}

// Len returns the number of items.
func (s *Set) Len() int { return len(s.order) }

// Items returns the items in the order they were first added.
func (s *Set) Items() []Item {
	out := make([]Item, 0, len(s.order))
	for _, l := range s.order {
		out = append(out, *s.items[l])
	}
	return out
}
