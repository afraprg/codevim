package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/buffer"
	"codevim/internal/workspace"
)

// Shared visual vocabulary. Three ideas carry the whole UI:
//
//   - one accent colour, and a thin accent bar (▎) that always means "this is
//     the current thing in the focused area": the active tab, the explorer
//     cursor, the selected row of a list or menu;
//   - floating surfaces (dialogs, menus) sit above the editor on a shadow;
//   - a scroll thumb is drawn on an existing border or divider whenever a
//     list is longer than its viewport, so it never costs a column.

const accentBar = '▎'

// accent returns st with the theme's accent foreground.
func (a *App) accent(st tcell.Style) tcell.Style { return a.st.layer(st, "accent") }

// withFg returns st with the foreground of another role.
func (a *App) withFg(st tcell.Style, role string) tcell.Style {
	return st.Foreground(fgOf(a.st.get(role)))
}

// shadow darkens the cells to the right of and below r, keeping their text,
// so that a floating box reads as being above what it covers.
func (a *App) shadow(r rect) {
	if !a.theme.Has("dialog.shadow") {
		return
	}
	sh := a.st.get("dialog.shadow")
	w, h := a.screen.Size()
	dim := func(x, y int) int {
		if x < 0 || y < 0 || x >= w || y >= h {
			return 1
		}
		mainc, comb, _, cw := a.screen.GetContent(x, y)
		a.screen.SetContent(x, y, mainc, comb, sh)
		if cw < 1 {
			cw = 1
		}
		return cw
	}
	for y := r.y + 1; y <= r.y+r.h; y++ {
		if dim(r.x+r.w, y) == 1 {
			dim(r.x+r.w+1, y)
		}
	}
	for x := r.x + 2; x < r.x+r.w; {
		x += dim(x, r.y+r.h)
	}
}

// scrollThumb draws a scroll thumb in column x over rows [y, y+h) for a list
// of total rows showing visible of them from offset. Nothing is drawn when
// everything fits.
func (a *App) scrollThumb(x, y, h, total, visible, offset int, base tcell.Style) {
	if total <= visible || h < 2 || visible < 1 {
		return
	}
	size := h * visible / total
	if size < 1 {
		size = 1
	}
	pos := 0
	if maxOff := total - visible; maxOff > 0 {
		if offset > maxOff {
			offset = maxOff
		}
		pos = (h - size) * offset / maxOff
	}
	st := a.st.layer(base, "scrollbar")
	for i := 0; i < size; i++ {
		a.screen.SetContent(x, y+pos+i, '┃', nil, st)
	}
}

// tildePath shortens a path under the home directory to ~/…
func tildePath(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == home {
		return "~"
	}
	if strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

// gitLetter is the badge shown for a file's git state.
func gitLetter(s workspace.GitState) string {
	switch s {
	case workspace.GitModified:
		return "M"
	case workspace.GitAdded:
		return "A"
	case workspace.GitUntracked:
		return "U"
	case workspace.GitDeleted:
		return "D"
	case workspace.GitConflict:
		return "!"
	}
	return ""
}

// --- welcome -----------------------------------------------------------------

type welcomeHit struct {
	r   rect
	cmd string
}

// drawWelcome fills an empty pane with the handful of actions that get you
// somewhere, as one left-aligned block centred in the pane. Rows are
// clickable.
func (a *App) drawWelcome(p *pane) {
	p.welcomeHits = p.welcomeHits[:0]
	r := p.text
	st := a.st.get("editor")
	dim := a.withFg(st, "tabs")
	label := a.withFg(st, "sidebar")
	key := a.accent(st)
	groups := [][]struct{ text, cmd string }{
		{{"Search files", "nav.searchFiles"}, {"Recent files", "nav.recentFiles"}, {"Open file", "file.open"}, {"New file", "file.new"}},
		{{"Find in project", "find.inProject"}, {"Project explorer", "view.toggleExplorer"}, {"Command palette", "view.commandPalette"}},
		{{"Keyboard shortcuts", "view.keyboardShortcuts"}, {"Quit", "app.quit"}},
	}
	labelW, keyW, rows := 0, 0, 0
	for _, g := range groups {
		for _, it := range g {
			labelW = max(labelW, textWidth(it.text))
			keyW = max(keyW, textWidth(a.keyHint(it.cmd)))
			rows++
		}
	}
	const gap = 4
	blockW := labelW + gap + keyW
	// Drop the spacing, then the header, as the pane gets short.
	header, spaced := 3, true
	if rows+header+len(groups)-1 > r.h {
		spaced = false
	}
	if rows+header > r.h {
		header = 0
	}
	total := rows + header
	if spaced {
		total += len(groups) - 1
	}
	x := r.x + (r.w-blockW)/2
	if x < r.x+1 {
		x = r.x + 1
	}
	y := r.y + (r.h-total)/2
	if y < r.y {
		y = r.y
	}
	maxW := r.x + r.w - x
	if maxW < 1 {
		return
	}
	if header > 0 {
		n := a.drawText(x, y, maxW, "codevim", st.Bold(true))
		a.drawText(x+n+1, y, maxW-n-1, Version, dim)
		a.drawText(x, y+1, maxW, truncate(filepath.Base(a.root), maxW), dim)
		y += header
	}
	for gi, g := range groups {
		for _, it := range g {
			if y >= r.y+r.h {
				return
			}
			a.drawText(x, y, maxW, it.text, label)
			if kx := x + labelW + gap; kx < r.x+r.w {
				a.drawText(kx, y, r.x+r.w-kx, a.keyHint(it.cmd), key)
			}
			p.welcomeHits = append(p.welcomeHits, welcomeHit{rect{x, y, min(blockW, maxW), 1}, it.cmd})
			y++
		}
		if spaced && gi < len(groups)-1 {
			y++
		}
	}
}

// --- status bar --------------------------------------------------------------

// statusSeg is one field on the right of the status bar. When the bar is
// too narrow, fields with the highest drop number go first.
type statusSeg struct {
	text, cmd string
	drop      int
}

func (a *App) statusSegments() []statusSeg {
	var segs []statusSeg
	if t := a.activeTab(); t != nil {
		v := t.view
		doc := t.ds.doc
		prim := v.Primary()
		pos := fmt.Sprintf("Ln %d, Col %d", prim.Pos.Line+1, buffer.VisualCol(doc.Line(prim.Pos.Line), prim.Pos.Col, doc.TabWidth)+1)
		if len(v.Cursors) > 1 {
			pos += fmt.Sprintf(" (%d carets)", len(v.Cursors))
		} else if prim.HasSelection() {
			s, e := prim.Range()
			n := len([]rune(doc.Buffer().Slice(s, e)))
			lines := e.Line - s.Line + 1
			if lines > 1 {
				pos += fmt.Sprintf(" (%d chars, %d lines)", n, lines)
			} else {
				pos += fmt.Sprintf(" (%d chars)", n)
			}
		}
		segs = append(segs, statusSeg{pos, "nav.gotoLine", 0})
		indent := fmt.Sprintf("Spaces: %d", doc.TabWidth)
		if doc.UseTabs {
			indent = fmt.Sprintf("Tabs: %d", doc.TabWidth)
		}
		segs = append(segs, statusSeg{indent, "editor.indentation", 4})
		segs = append(segs, statusSeg{doc.Encoding, "", 6})
		eol := "LF"
		if doc.LineEnding == "\r\n" {
			eol = "CRLF"
		}
		segs = append(segs, statusSeg{eol, "editor.toggleLineEnding", 5})
		segs = append(segs, statusSeg{t.ds.lang.Name, "editor.setLanguage", 2})
		if a.opts.WordWrap {
			segs = append(segs, statusSeg{"Wrap", "view.toggleWordWrap", 3})
		}
	}
	if a.git != nil && a.git.Branch != "" {
		segs = append(segs, statusSeg{"⎇ " + a.git.Branch, "", 1})
	}
	return segs
}
