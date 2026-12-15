package app

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/workspace"
)

// dragDrop is an explorer drag in progress: a row pressed with the left
// button and, once the pointer moves, carried to a folder (move, or copy
// with Alt/Ctrl held) or onto an editor pane (open there).
type dragDrop struct {
	node   *workspace.Node   // the row pressed
	nodes  []*workspace.Node // what is dragged: node, or the selection it is in
	x0, y0 int               // where the press happened
	clicks int
	toggle bool // Ctrl/Alt/Cmd held at the press: a click toggles selection
	active bool // the pointer moved: this is a drag, not a click
	x, y   int
	copy   bool
	target string // folder to drop into ("" = none)
	reason string // why target refuses the drop
	pane   *pane  // editor pane to open the file in
}

func (a *App) explorerDrag(x, y int, mods tcell.ModMask) {
	d := &a.dnd
	if d.node == nil {
		return
	}
	if !d.active {
		if y == d.y0 && abs(x-d.x0) < 2 {
			return // jitter, still a click
		}
		d.active = true
	}
	d.x, d.y = x, y
	d.copy = mods&(tcell.ModAlt|tcell.ModCtrl|tcell.ModMeta) != 0
	d.target, d.reason, d.pane = "", "", nil
	g := &a.geo
	switch {
	case g.sidebar.contains(x, y):
		// Scroll when held at the top or bottom edge.
		if y <= a.explorer.listTop {
			a.explorer.scrollBy(-1)
		} else if y >= g.sidebar.y+g.sidebar.h-1 {
			a.explorer.scrollBy(1)
		}
		dir := a.root
		if y >= a.explorer.listTop {
			idx := a.explorer.scroll + y - a.explorer.listTop
			if rows := a.explorerRows(); idx < len(rows) {
				dir = workspace.Dir(rows[idx])
			}
		}
		d.target = dir
		d.reason = dropReason(d.nodes, dir, d.copy)
	case len(dragFiles(d.nodes)) > 0 && a.paneAt(x, y) != nil && !g.terminal.contains(x, y) && !g.status.contains(x, y):
		d.pane = a.paneAt(x, y)
	}
	a.setStatus(statusInfo, a.dragHint())
}

func (a *App) dragHint() string {
	d := &a.dnd
	name := describeNodes(d.nodes)
	switch {
	case d.pane != nil:
		return "Open " + name + " here"
	case d.target == "":
		return "Drop on a folder to move " + name + " · Esc cancels"
	case d.reason != "":
		return "Cannot drop here: " + d.reason
	case d.copy:
		return fmt.Sprintf("Copy %s to %s", name, a.relDir(d.target))
	}
	return fmt.Sprintf("Move %s to %s · Alt copies · Esc cancels", name, a.relDir(d.target))
}

func (a *App) explorerDrop(x, y int, mods tcell.ModMask) {
	if a.dnd.node == nil {
		return
	}
	if a.dnd.active {
		a.explorerDrag(x, y, mods)
	}
	d := a.dnd
	a.dnd = dragDrop{}
	if !d.active {
		if d.toggle {
			a.explorerToggleRow(a.rowIndex(d.node.Path))
		} else {
			a.explorerActivate(d.node, d.clicks)
		}
		return
	}
	a.setStatus(statusInfo, "")
	switch {
	case d.pane != nil:
		a.activePane = d.pane
		for _, n := range dragFiles(d.nodes) {
			if err := a.openFile(n.Path, 0, 0); err != nil {
				a.errorf("%v", err)
				return
			}
		}
		a.focus = focusEditor
	case d.target == "":
	case d.reason != "":
		if d.reason != "already in that folder" {
			a.setStatus(statusWarn, "Cannot drop here: "+d.reason)
		}
	case d.copy:
		a.copyInto(nodePaths(d.nodes), d.target)
	default:
		paths, dir := nodePaths(d.nodes), d.target
		a.openDialog(newConfirm("Move",
			fmt.Sprintf("Move %s to %s?", confirmText(d.nodes), a.relDir(dir)),
			[]string{"Move", "Cancel"}, 0, func(choice int) {
				if choice == 0 {
					a.moveItems(paths, dir)
				}
			}))
	}
}

// cancelDrag abandons a drag in progress (Esc).
func (a *App) cancelDrag() bool {
	if a.mouse.drag != dragExplorer || !a.dnd.active {
		return false
	}
	a.dnd = dragDrop{}
	a.mouse.drag = dragNone
	a.setStatus(statusInfo, "Drag cancelled")
	return true
}

// dragFiles are the files (not folders) among nodes.
func dragFiles(nodes []*workspace.Node) []*workspace.Node {
	var out []*workspace.Node
	for _, n := range nodes {
		if !n.IsDir {
			out = append(out, n)
		}
	}
	return out
}

func (a *App) copyInto(paths []string, dir string) {
	var copied, failed []string
	var desc string // what the single copy did, e.g. "store.go as store copy.go"
	for _, p := range paths {
		np, err := workspace.Copy(p, dir)
		if err != nil {
			failed = append(failed, filepath.Base(p)+": "+err.Error())
			continue
		}
		copied = append(copied, np)
		desc = a.copyDesc(p, np)
	}
	var steps []fileStep
	for _, np := range copied {
		if st, ok := a.createdStep(np, isDirPath(np)); ok {
			steps = append(steps, st)
		}
	}
	if len(copied) == 1 {
		a.recordFileOp("Copy "+desc, steps)
	} else {
		a.recordFileOp(fmt.Sprintf("Copy %d items to %s", len(copied), a.relDir(dir)), steps)
	}
	a.afterFileSystemChange(true)
	a.selectPaths(copied)
	a.focus = focusExplorer
	done := len(paths) - len(failed)
	switch {
	case len(failed) > 0:
		a.errorf("Copied %s to %s; failed: %s", plural(done, "item", "items"), a.relDir(dir), strings.Join(failed, "; "))
	case done == 1:
		a.infof("Copied %s%s", desc, a.undoHint())
	default:
		a.infof("Copied %d items to %s%s", done, a.relDir(dir), a.undoHint())
	}
}

// copyDesc describes one copy by its source, and by its new name when the
// copy had to be renamed: "a.go to sub/", "a.go as a copy.go",
// "a.go to sub/ as a copy.go".
func (a *App) copyDesc(src, dst string) string {
	desc := filepath.Base(src)
	if filepath.Dir(src) != filepath.Dir(dst) {
		desc += " to " + a.relDir(filepath.Dir(dst))
	}
	if filepath.Base(src) != filepath.Base(dst) {
		desc += " as " + filepath.Base(dst)
	}
	return desc
}

// drawDrag paints the drop target and a label that follows the pointer.
func (a *App) drawDrag() {
	d := &a.dnd
	if !d.active || d.node == nil {
		return
	}
	label := " " + d.node.Name + " "
	switch {
	case len(d.nodes) > 1:
		label = " " + describeNodes(d.nodes) + " "
	case d.node.IsDir:
		label = " " + d.node.Name + "/ "
	}
	// The thing being carried is an accent chip; it greys out over a
	// place that will not take it.
	st := a.st.get("statusbar.accent")
	switch {
	case d.reason != "" || (d.target == "" && d.pane == nil):
		st = a.st.get("dialog.button")
	case d.copy:
		label = " + " + label[1:]
	}
	w, h := a.screen.Size()
	// Below and right of the pointer, so the row under it stays readable.
	x := min(d.x+2, max(0, w-textWidth(label)))
	y := d.y + 1
	if y > h-2 {
		y = max(0, d.y-1)
	}
	a.drawText(x, y, w-x, label, st)
}

// --- files dropped from outside ---------------------------------------------

// Terminals turn files dropped on their window into pasted text: shell-quoted
// paths (Terminal.app, iTerm2, GNOME Terminal) or file:// URIs. While the
// explorer has focus such a paste copies the files into the selected folder.
func (a *App) explorerPaste(text string) bool {
	paths := droppedPaths(text)
	if len(paths) == 0 {
		return false
	}
	if len(a.fileClip.paths) > 0 && slices.Equal(paths, a.fileClip.paths) {
		a.explorerPasteFiles()
		return true
	}
	dir := a.targetDir()
	names := make([]string, 0, 3)
	for i, p := range paths {
		if i == 3 {
			names = append(names, fmt.Sprintf("and %d more", len(paths)-3))
			break
		}
		names = append(names, filepath.Base(p))
	}
	a.openDialog(newConfirm("Copy into project",
		fmt.Sprintf("Copy %s into %s?", strings.Join(names, ", "), a.relDir(dir)),
		[]string{"Copy", "Cancel"}, 0, func(choice int) {
			if choice == 0 {
				a.copyInto(paths, dir)
			}
		}))
	return true
}

// droppedPaths parses pasted text as a list of existing absolute paths, or
// returns nil when it is anything else.
func droppedPaths(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 1<<16 {
		return nil
	}
	// One path per line (file managers, URI lists)...
	if ps := checkPaths(strings.Split(text, "\n"), func(s string) string {
		s = strings.TrimSpace(s)
		if len(s) >= 2 && (s[0] == '\'' || s[0] == '"') && s[len(s)-1] == s[0] {
			s = s[1 : len(s)-1]
		}
		return s
	}); ps != nil {
		return ps
	}
	// ...or shell words: /a/My\ File.txt '/b/c d.go'
	return checkPaths(shellWords(text), func(s string) string { return s })
}

func checkPaths(items []string, clean func(string) string) []string {
	var out []string
	for _, it := range items {
		s := clean(it)
		if s == "" {
			continue
		}
		if strings.HasPrefix(s, "file://") {
			u, err := url.Parse(s)
			if err != nil {
				return nil
			}
			s = u.Path
			if runtime.GOOS == "windows" {
				s = strings.TrimPrefix(s, "/")
			}
			s = filepath.FromSlash(s)
		}
		if !filepath.IsAbs(s) {
			return nil
		}
		if _, err := os.Lstat(s); err != nil {
			return nil
		}
		out = append(out, filepath.Clean(s))
	}
	return out
}

// shellWords splits s like a POSIX shell: whitespace separates words,
// backslash escapes (not on Windows, where it separates paths), quotes group.
func shellWords(s string) []string {
	var words []string
	var cur strings.Builder
	inWord := false
	var quote rune
	escape := false
	backslashEscapes := runtime.GOOS != "windows"
	for _, r := range s {
		switch {
		case escape:
			cur.WriteRune(r)
			escape = false
		case quote != 0:
			if r == quote {
				quote = 0
			} else if r == '\\' && quote == '"' && backslashEscapes {
				escape = true
			} else {
				cur.WriteRune(r)
			}
		case r == '\\' && backslashEscapes:
			escape, inWord = true, true
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words
}
