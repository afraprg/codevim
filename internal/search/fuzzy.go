// Package search implements fuzzy matching, project file listing and
// concurrent project-wide text search.
package search

import (
	"runtime"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Match is a scored fuzzy match.
type Match struct {
	Index     int   // index into the candidate list
	Score     int   // higher is better
	Positions []int // byte offsets of matched characters in the candidate
}

func isSep(r rune) bool {
	return r == '/' || r == '\\' || r == '_' || r == '-' || r == '.' || r == ' ' || r == ':'
}

// Score fuzzy-matches pattern against candidate. Matching is
// case-insensitive unless the pattern contains an upper-case letter.
func Score(pattern, candidate string) (int, []int, bool) {
	if pattern == "" {
		return 0, nil, true
	}
	smart := strings.IndexFunc(pattern, unicode.IsUpper) >= 0
	pr := []rune(pattern)
	if !smart {
		for i, r := range pr {
			pr[i] = unicode.ToLower(r)
		}
	}
	best, bestPos, ok := scoreFrom(pr, candidate, 0, smart)
	// Prefer an alignment entirely inside the base name, if there is one.
	if slash := strings.LastIndexAny(candidate, "/\\"); slash >= 0 {
		if s, pos, ok2 := scoreFrom(pr, candidate, slash+1, smart); ok2 {
			s += 30
			if !ok || s > best {
				best, bestPos, ok = s, pos, true
			}
		}
	} else if ok {
		best += 30
	}
	if !ok {
		return 0, nil, false
	}
	return best, bestPos, true
}

// scoreFrom finds the tightest match of pr in cand starting at byte offset
// from and scores it.
func scoreFrom(pr []rune, cand string, from int, caseSensitive bool) (int, []int, bool) {
	norm := func(r rune) rune {
		if caseSensitive {
			return r
		}
		return unicode.ToLower(r)
	}
	// Forward pass: find where the full pattern is first matched.
	pi := 0
	end := -1
	for i, r := range cand[from:] {
		if norm(r) == pr[pi] {
			pi++
			if pi == len(pr) {
				_, sz := utf8.DecodeRuneInString(cand[from+i:])
				end = from + i + sz
				break
			}
		}
	}
	if end < 0 {
		return 0, nil, false
	}
	// Backward pass: tightest start that still matches before end.
	pi = len(pr) - 1
	start := from
	for i := end; i > from; {
		r, sz := utf8.DecodeLastRuneInString(cand[:i])
		i -= sz
		if norm(r) == pr[pi] {
			pi--
			if pi < 0 {
				start = i
				break
			}
		}
	}
	// Positions: greedy within [start, end), preferring word boundaries
	// when the next pattern char also appears at a boundary.
	pos := make([]int, 0, len(pr))
	pi = 0
	prev := rune(0)
	if start > 0 {
		prev, _ = utf8.DecodeLastRuneInString(cand[:start])
	}
	for i, r := range cand[start:end] {
		if pi < len(pr) && norm(r) == pr[pi] {
			pos = append(pos, start+i)
			pi++
		}
		_ = prev
	}
	score := 0
	last := -2
	for k, p := range pos {
		r, _ := utf8.DecodeRuneInString(cand[p:])
		score += 16
		var before rune
		if p > 0 {
			before, _ = utf8.DecodeLastRuneInString(cand[:p])
		}
		switch {
		case p == 0 || before == '/' || before == '\\':
			score += 14
		case isSep(before):
			score += 10
		case unicode.IsLower(before) && unicode.IsUpper(r):
			score += 9
		}
		if k > 0 {
			if p == last+utf8.RuneLen(prevRune(cand, last)) {
				score += 14
			} else {
				gap := p - last
				if gap > 24 {
					gap = 24
				}
				score -= 3 + gap
			}
		}
		last = p
	}
	score -= len(cand) / 10
	return score, pos, true
}

func prevRune(s string, i int) rune {
	if i < 0 || i >= len(s) {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return r
}

// Rank scores all candidates and returns the best limit matches, sorted.
// boost adds to the score of candidate i (e.g. recently opened files).
func Rank(pattern string, candidates []string, limit int, boost func(i int) int) []Match {
	score := func(lo, hi int) []Match {
		var out []Match
		for i := lo; i < hi; i++ {
			s, pos, ok := Score(pattern, candidates[i])
			if !ok {
				continue
			}
			if boost != nil {
				s += boost(i)
			}
			out = append(out, Match{Index: i, Score: s, Positions: pos})
		}
		return out
	}
	var all []Match
	if len(candidates) < 20000 {
		all = score(0, len(candidates))
	} else {
		workers := runtime.NumCPU()
		chunk := (len(candidates) + workers - 1) / workers
		parts := make([][]Match, workers)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			lo, hi := w*chunk, (w+1)*chunk
			if hi > len(candidates) {
				hi = len(candidates)
			}
			if lo >= hi {
				continue
			}
			wg.Add(1)
			go func(w, lo, hi int) {
				defer wg.Done()
				parts[w] = score(lo, hi)
			}(w, lo, hi)
		}
		wg.Wait()
		for _, p := range parts {
			all = append(all, p...)
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		la, lb := len(candidates[a.Index]), len(candidates[b.Index])
		if la != lb {
			return la < lb
		}
		return candidates[a.Index] < candidates[b.Index]
	})
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	return all
}
