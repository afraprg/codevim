package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"codevim/internal/workspace"
)

// The explorer has a cursor row (explorer.sel) and, once Shift or Ctrl is
// used, a set of selected paths (explorer.multi). The set belongs to the
// cursor position it was made at (multiLead): moving the cursor any other
// way drops it, so plain navigation never acts on a stale selection.

func (a *App) clearMulti() {
	e := &a.explorer
	e.multi, e.anchor, e.multiLead = nil, "", ""
}

// syncMulti drops the multi-selection when the cursor moved away from it,
// and forgets paths that are no longer shown (collapsed, deleted).
func (a *App) syncMulti() {
	e := &a.explorer
	if len(e.multi) == 0 {
		return
	}
	cur := a.selectedNode()
	if a.rowIndex(e.multiLead) < 0 {
		// The row the selection was made at went away (collapsed, deleted):
		// keep the selection and follow the cursor.
		if cur == nil {
			a.clearMulti()
			return
		}
		e.multiLead = cur.Path
	} else if cur == nil || cur.Path != e.multiLead {
		a.clearMulti()
		return
	}
	shown := map[string]bool{}
	for _, r := range a.explorerRows() {
		shown[r.Path] = true
	}
	for p := range e.multi {
		if !shown[p] {
			delete(e.multi, p)
		}
	}
	if len(e.multi) == 0 {
		a.clearMulti()
	}
}

func (a *App) multiActive() bool {
	a.syncMulti()
	return len(a.explorer.multi) > 0
}

// rowSelected reports whether row idx (node n) is drawn as selected.
func (a *App) rowSelected(idx int, n *workspace.Node) bool {
	if len(a.explorer.multi) > 0 {
		return a.explorer.multi[n.Path]
	}
	return idx == a.explorer.sel
}

// selectedNodes is the explorer selection in row order: the multi-selection,
// or the cursor row.
func (a *App) selectedNodes() []*workspace.Node {
	if !a.multiActive() {
		if n := a.selectedNode(); n != nil {
			return []*workspace.Node{n}
		}
		return nil
	}
	var out []*workspace.Node
	for _, r := range a.explorerRows() {
		if a.explorer.multi[r.Path] {
			out = append(out, r)
		}
	}
	return out
}

// selectedTopNodes is the selection without the project root and without
// items inside a selected folder (the folder covers them).
func (a *App) selectedTopNodes() []*workspace.Node {
	nodes := a.selectedNodes()
	var out []*workspace.Node
	for _, n := range nodes {
		if n.Path == a.root {
			continue
		}
		covered := false
		for _, m := range nodes {
			if m != n && m.IsDir && strings.HasPrefix(n.Path, m.Path+string(filepath.Separator)) {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, n)
		}
	}
	return out
}

func nodePaths(nodes []*workspace.Node) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.Path
	}
	return out
}

// describeNodes names a selection for messages: "a.go" or "3 items".
func describeNodes(nodes []*workspace.Node) string {
	if len(nodes) == 1 {
		return nodes[0].Name
	}
	return plural(len(nodes), "item", "items")
}

func (a *App) rowIndex(path string) int {
	for i, r := range a.explorerRows() {
		if r.Path == path {
			return i
		}
	}
	return -1
}

// explorerExtendTo selects every row from the anchor to idx (Shift+click,
// Shift+arrows).
func (a *App) explorerExtendTo(idx int) {
	rows := a.explorerRows()
	if len(rows) == 0 {
		return
	}
	idx = max(0, min(idx, len(rows)-1))
	e := &a.explorer
	a.syncMulti()
	if len(e.multi) == 0 || e.anchor == "" {
		if cur := a.selectedNode(); cur != nil {
			e.anchor = cur.Path
		} else {
			e.anchor = rows[idx].Path
		}
	}
	ai := a.rowIndex(e.anchor)
	if ai < 0 {
		ai = e.sel
	}
	e.multi = map[string]bool{}
	for i := min(ai, idx); i <= max(ai, idx); i++ {
		e.multi[rows[i].Path] = true
	}
	e.sel = idx
	e.clamp()
	e.multiLead = rows[idx].Path
	a.selectionStatus()
}

// explorerToggleRow adds row idx to the selection or removes it
// (Ctrl/Alt/Cmd+click, Insert).
func (a *App) explorerToggleRow(idx int) {
	rows := a.explorerRows()
	if idx < 0 || idx >= len(rows) {
		return
	}
	e := &a.explorer
	a.syncMulti()
	if len(e.multi) == 0 {
		e.multi = map[string]bool{}
		if cur := a.selectedNode(); cur != nil {
			e.multi[cur.Path] = true
		}
	}
	p := rows[idx].Path
	if e.multi[p] {
		delete(e.multi, p)
	} else {
		e.multi[p] = true
	}
	e.sel = idx
	e.clamp()
	e.anchor, e.multiLead = p, p
	if len(e.multi) == 0 {
		a.clearMulti()
	}
	a.selectionStatus()
}

// explorerMarkAndNext toggles the cursor row and moves down (Insert, as in
// Midnight Commander). With no selection yet it marks the row.
func (a *App) explorerMarkAndNext() {
	e := &a.explorer
	if !a.multiActive() {
		cur := a.selectedNode()
		if cur == nil {
			return
		}
		e.multi = map[string]bool{cur.Path: true}
		e.anchor, e.multiLead = cur.Path, cur.Path
	} else {
		a.explorerToggleRow(e.sel)
	}
	if e.sel+1 < len(a.explorerRows()) {
		e.sel++
		e.clamp()
		if len(e.multi) > 0 {
			e.multiLead = a.selectedNode().Path
		}
	}
	a.selectionStatus()
}

func (a *App) explorerSelectAll() {
	rows := a.explorerRows()
	if len(rows) == 0 {
		return
	}
	e := &a.explorer
	e.multi = map[string]bool{}
	for _, r := range rows {
		e.multi[r.Path] = true
	}
	e.anchor = rows[0].Path
	e.multiLead = rows[e.sel].Path
	a.selectionStatus()
}

func (a *App) selectionStatus() {
	if n := len(a.explorer.multi); n > 1 {
		a.infof("%d items selected", n)
	} else {
		a.setStatus(statusInfo, "")
	}
}

// selectPaths selects paths after a paste, move or drop, revealing them.
func (a *App) selectPaths(paths []string) {
	var nodes []*workspace.Node
	for _, p := range paths {
		if n := a.tree.Reveal(p); n != nil {
			nodes = append(nodes, n)
		}
	}
	a.clearMulti()
	if len(nodes) == 0 {
		return
	}
	last := nodes[len(nodes)-1]
	a.selectNode(last)
	if len(nodes) > 1 {
		e := &a.explorer
		e.multi = map[string]bool{}
		for _, n := range nodes {
			e.multi[n.Path] = true
		}
		e.anchor, e.multiLead = nodes[0].Path, last.Path
	}
}

// explorerOpenSelection opens every selected file (Enter with several
// selected).
func (a *App) explorerOpenSelection() bool {
	if !a.multiActive() {
		return false
	}
	opened := 0
	for _, n := range a.selectedNodes() {
		if n.IsDir {
			continue
		}
		if err := a.openFile(n.Path, 0, 0); err != nil {
			a.errorf("%v", err)
			continue
		}
		opened++
	}
	if opened > 0 {
		a.focus = focusEditor
	}
	return true
}

// moveItems moves paths into dir, skipping those already there. It returns
// the paths that were not moved.
func (a *App) moveItems(paths []string, dir string) (left []string) {
	var moved, skipped, failed []string
	var steps []fileStep
	for _, p := range paths {
		if filepath.Dir(p) == dir {
			skipped = append(skipped, p)
			left = append(left, p)
			continue
		}
		isDir := isDirPath(p)
		np, err := workspace.Move(p, dir)
		if err != nil {
			failed = append(failed, filepath.Base(p)+": "+err.Error())
			left = append(left, p)
			continue
		}
		a.retargetDocs(p, np, isDir)
		moved = append(moved, np)
		steps = append(steps, fileStep{from: p, to: np, isDir: isDir})
	}
	desc := "Move " + plural(len(moved), "item", "items") + " to " + a.relDir(dir)
	if len(moved) == 1 {
		desc = "Move " + filepath.Base(moved[0]) + " to " + a.relDir(dir)
	}
	a.recordFileOp(desc, steps)
	a.afterFileSystemChange(true)
	a.selectPaths(moved)
	a.focus = focusExplorer
	switch {
	case len(failed) > 0:
		a.errorf("Move failed: %s", strings.Join(failed, "; "))
	case len(moved) == 1:
		a.infof("Moved %s to %s%s", filepath.Base(moved[0]), a.relDir(dir), a.undoHint())
	case len(moved) > 1:
		a.infof("Moved %d items to %s%s", len(moved), a.relDir(dir), a.undoHint())
	case len(skipped) == 1:
		a.infof("%s is already in %s", filepath.Base(skipped[0]), a.relDir(dir))
	case len(skipped) > 1:
		a.infof("%d items are already in %s", len(skipped), a.relDir(dir))
	}
	return left
}

// dropReason says why nodes cannot be moved (or copied) into dir, or "".
func dropReason(nodes []*workspace.Node, dir string, copying bool) string {
	already := 0
	for _, n := range nodes {
		if n.IsDir && (dir == n.Path || strings.HasPrefix(dir, n.Path+string(filepath.Separator))) {
			if copying {
				return "cannot copy a folder into itself"
			}
			return "cannot move a folder into itself"
		}
		if copying {
			continue
		}
		if filepath.Dir(n.Path) == dir {
			already++
			continue
		}
		if err := workspace.CanMove(n.Path, dir); err != nil {
			return err.Error()
		}
	}
	if already == len(nodes) {
		return "already in that folder"
	}
	return ""
}

// confirmText lists what is about to be acted on: `file "a.go"` or
// `3 items (a.go, b.go, sub/)`.
func confirmText(nodes []*workspace.Node) string {
	if len(nodes) == 1 {
		what := "file"
		if nodes[0].IsDir {
			what = "folder"
		}
		return fmt.Sprintf("%s %q", what, nodes[0].Name)
	}
	var names []string
	for i, n := range nodes {
		if i == 3 {
			names = append(names, "…")
			break
		}
		name := n.Name
		if n.IsDir {
			name += "/"
		}
		names = append(names, name)
	}
	return fmt.Sprintf("%d items (%s)", len(nodes), strings.Join(names, ", "))
}

func isDirPath(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.IsDir()
}
