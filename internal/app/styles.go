package app

import (
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/syntax"
	"codevim/internal/theme"
)

// styles caches tcell styles derived from the active theme.
type styles struct {
	th     *theme.Theme
	cache  map[string]tcell.Style
	syntax [syntax.NumKinds]theme.Style

	// ansi holds the theme's own 16 terminal colours; ansiOK is false for
	// an entry the theme leaves to the host terminal's palette.
	ansi   [16]tcell.Color
	ansiOK [16]bool
}

func newStyles(th *theme.Theme) *styles {
	s := &styles{th: th, cache: map[string]tcell.Style{}}
	for k := syntax.Kind(0); k < syntax.NumKinds; k++ {
		role := "syntax." + syntax.KindNames[k]
		if th.Has(role) {
			s.syntax[k] = th.Get(role)
		}
	}
	for i := range s.ansi {
		role := "terminal.ansi" + strconv.Itoa(i)
		if th.Has(role) {
			s.ansi[i], s.ansiOK[i] = parseColor(th.Get(role).Fg)
		}
	}
	return s
}

func parseColor(c string) (tcell.Color, bool) {
	c = strings.TrimSpace(strings.ToLower(c))
	if c == "" {
		return tcell.ColorDefault, false
	}
	if c == "default" || c == "none" {
		return tcell.ColorDefault, true
	}
	if strings.HasPrefix(c, "color") {
		if n, err := strconv.Atoi(c[5:]); err == nil && n >= 0 && n < 256 {
			return tcell.PaletteColor(n), true
		}
	}
	col := tcell.GetColor(c)
	if col == tcell.ColorDefault && c != "default" {
		return col, false
	}
	return col, true
}

// apply layers a theme style over a tcell style; empty colors keep the base.
func apply(base tcell.Style, ts theme.Style) tcell.Style {
	if c, ok := parseColor(ts.Fg); ok {
		base = base.Foreground(c)
	}
	if c, ok := parseColor(ts.Bg); ok {
		base = base.Background(c)
	}
	if ts.Bold {
		base = base.Bold(true)
	}
	if ts.Italic {
		base = base.Italic(true)
	}
	if ts.Underline {
		base = base.Underline(true)
	}
	if ts.Reverse {
		base = base.Reverse(true)
	}
	if ts.Dim {
		base = base.Dim(true)
	}
	return base
}

// get returns the full style for a role (layered over "editor").
func (s *styles) get(role string) tcell.Style {
	if st, ok := s.cache[role]; ok {
		return st
	}
	base := apply(tcell.StyleDefault, s.th.Get("editor"))
	st := base
	if role != "editor" {
		// Parent roles provide the background of dotted roles.
		if i := strings.IndexByte(role, '.'); i > 0 && s.th.Has(role[:i]) {
			st = apply(st, s.th.Get(role[:i]))
		}
		st = apply(st, s.th.Get(role))
	}
	s.cache[role] = st
	return st
}

// layer applies a role's colors on top of an existing style.
func (s *styles) layer(base tcell.Style, role string) tcell.Style {
	return apply(base, s.th.Get(role))
}

// syntaxStyle applies a token kind's style over base.
func (s *styles) syntaxStyle(base tcell.Style, k syntax.Kind) tcell.Style {
	if k == syntax.None || int(k) >= len(s.syntax) {
		return base
	}
	return apply(base, s.syntax[k])
}
