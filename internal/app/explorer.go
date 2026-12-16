package app

import (
	"context"
	"errors"

	"codevim/internal/search"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/workspace"
)

type explorerState struct {
	userSized bool // the sidebar width was set by dragging its edge
	visible   bool
	width     int
	sel       int
	scroll    int
	rows      []*workspace.Node
	listTop   int
	listH     int
	// Multi-selection (see multiselect.go).
	multi     map[string]bool
	anchor    string
	multiLead string
}

func (e *explorerState) clamp() {
	if e.sel >= len(e.rows) {
		e.sel = len(e.rows) - 1
	}
	if e.sel < 0 {
		e.sel = 0
	}
	h := e.listH
	if h < 1 {
		h = 1
	}
	if e.sel < e.scroll {
		e.scroll = e.sel
	}
	if e.sel >= e.scroll+h {
		e.scroll = e.sel - h + 1
	}
	if max := len(e.rows) - h; e.scroll > max {
		e.scroll = max
	}
	if e.scroll < 0 {
		e.scroll = 0
	}
}

func (e *explorerState) scrollBy(n int) {
	e.scroll += n
	if max := len(e.rows) - e.listH; e.scroll > max {
		e.scroll = max
	}
	if e.scroll < 0 {
		e.scroll = 0
	}
	if e.sel < e.scroll {
		e.sel = e.scroll
	}
	if e.listH > 0 && e.sel >= e.scroll+e.listH {
		e.sel = e.scroll + e.listH - 1
	}
}

func (a *App) explorerRows() []*workspace.Node {
	a.explorer.rows = a.tree.Rows()
	return a.explorer.rows
}

func (a *App) selectedNode() *workspace.Node {
	rows := a.explorerRows()
	if a.explorer.sel >= 0 && a.explorer.sel < len(rows) {
		return rows[a.explorer.sel]
	}
	return nil
}

func (a *App) selectNode(n *workspace.Node) {
	for i, r := range a.explorerRows() {
		if r == n {
			a.explorer.sel = i
			a.explorer.clamp()
			return
		}
	}
}

// toggleExplorer implements GoLand's Alt+1: show and focus, focus, or hide.
func (a *App) toggleExplorer() {
	switch {
	case !a.explorer.visible:
		a.explorer.visible = true
		a.focus = focusExplorer
		if t := a.activeTab(); t != nil && t.ds.doc.Path != "" {
			if n := a.tree.Reveal(t.ds.doc.Path); n != nil {
				a.selectNode(n)
			}
		}
	case a.focus != focusExplorer:
		a.focus = focusExplorer
	default:
		a.explorer.visible = false
		a.focus = focusEditor
	}
}

func (a *App) revealInExplorer() {
	t := a.activeTab()
	if t == nil || t.ds.doc.Path == "" {
		return
	}
	a.explorer.visible = true
	n := a.tree.Reveal(t.ds.doc.Path)
	if n == nil {
		a.setStatus(statusWarn, "File is not in the project tree (hidden or ignored)")
		return
	}
	a.selectNode(n)
	a.focus = focusExplorer
}

func (a *App) explorerOpen() {
	if a.explorerOpenSelection() {
		return
	}
	n := a.selectedNode()
	if n == nil {
		return
	}
	if n.IsDir {
		if n.Expanded {
			a.tree.Collapse(n)
		} else {
			a.tree.Expand(n)
		}
		return
	}
	if err := a.openFile(n.Path, 0, 0); err != nil {
		a.errorf("%v", err)
		return
	}
	a.focus = focusEditor
}

func (a *App) explorerExpand() {
	n := a.selectedNode()
	if n == nil {
		return
	}
	if n.IsDir {
		if !n.Expanded {
			a.tree.Expand(n)
		} else if len(n.Children) > 0 {
			a.explorer.sel++
		}
		return
	}
	// Preview a file without leaving the explorer.
	if err := a.openFile(n.Path, 0, 0); err != nil {
		a.errorf("%v", err)
	}
	a.focus = focusExplorer
}

func (a *App) explorerCollapse() {
	n := a.selectedNode()
	if n == nil {
		return
	}
	if n.IsDir && n.Expanded {
		a.tree.Collapse(n)
		return
	}
	if n.Parent != nil && n.Parent != a.tree.Root {
		a.selectNode(n.Parent)
	}
}

func (a *App) explorerMove(delta int) {
	a.explorerRows()
	a.explorer.sel += delta
	a.explorer.clamp()
}

func (a *App) explorerTypeAhead(r rune) {
	rows := a.explorerRows()
	if len(rows) == 0 {
		return
	}
	lr := unicode.ToLower(r)
	for k := 1; k <= len(rows); k++ {
		i := (a.explorer.sel + k) % len(rows)
		name := []rune(strings.ToLower(rows[i].Name))
		if len(name) > 0 && name[0] == lr {
			a.explorer.sel = i
			a.explorer.clamp()
			return
		}
	}
}

// explorerClick handles a left press in the explorer. It selects the row and
// starts a possible drag; what a click does happens on release
// (explorerActivate), so a row can be dragged without opening it.
func (a *App) explorerClick(x, y, clicks int, mods tcell.ModMask) {
	a.focus = focusExplorer
	if y < a.explorer.listTop {
		return
	}
	idx := a.explorer.scroll + y - a.explorer.listTop
	rows := a.explorerRows()
	if idx < 0 || idx >= len(rows) {
		return
	}
	switch {
	case mods&tcell.ModShift != 0:
		a.explorerExtendTo(idx)
		return
	}
	// Ctrl/Alt/Cmd: a click toggles the row in the selection, a drag copies.
	toggle := mods&(tcell.ModCtrl|tcell.ModAlt|tcell.ModMeta) != 0
	n := rows[idx]
	nodes := []*workspace.Node{n}
	if toggle {
		if a.multiActive() && a.explorer.multi[n.Path] {
			nodes = a.selectedTopNodes()
		}
	} else if a.multiActive() && a.explorer.multi[n.Path] {
		// Pressing a selected row keeps the selection so it can be dragged;
		// releasing without dragging selects just this row.
		a.explorer.sel = idx
		a.explorer.multiLead = n.Path
		nodes = a.selectedTopNodes()
	} else {
		a.clearMulti()
		a.explorer.sel = idx
	}
	a.dnd = dragDrop{node: n, nodes: nodes, x0: x, y0: y, clicks: clicks, toggle: toggle}
	a.mouse.drag = dragExplorer
}

// explorerActivate is a click (press and release without dragging) on n.
func (a *App) explorerActivate(n *workspace.Node, clicks int) {
	a.clearMulti()
	if n.IsDir {
		if clicks == 2 {
			return // the first click already toggled it
		}
		if n.Expanded {
			a.tree.Collapse(n)
		} else {
			a.tree.Expand(n)
		}
		return
	}
	if err := a.openFile(n.Path, 0, 0); err != nil {
		a.errorf("%v", err)
		return
	}
	if clicks >= 2 {
		a.focus = focusEditor
	} else {
		a.focus = focusExplorer
	}
}

// targetDir is where new files go: the selected folder, the folder of the
// selected file, or the folder of the active document.
func (a *App) targetDir() string {
	if a.focus == focusExplorer {
		if n := a.selectedNode(); n != nil {
			return workspace.Dir(n)
		}
	}
	if t := a.activeTab(); t != nil && t.ds.doc.Path != "" {
		return filepath.Dir(t.ds.doc.Path)
	}
	return a.root
}

func (a *App) explorerNewFile(dir bool) { a.explorerNewFileIn(a.targetDir(), dir) }

// explorerNewFileIn asks for a name and creates a file or folder in parent.
func (a *App) explorerNewFileIn(parent string, dir bool) {
	title := "New File"
	label := "Name (use / to create sub-folders) in " + a.relDir(parent) + ":"
	if dir {
		title = "New Folder"
	}
	a.openDialog(newPrompt(title, label, "", func(name string) error {
		name = strings.TrimSpace(name)
		top := workspace.FirstMissing(parent, name)
		var p string
		var err error
		if dir {
			p, err = workspace.CreateDir(parent, name)
		} else {
			p, err = workspace.CreateFile(parent, name)
		}
		if err != nil {
			return err
		}
		if st, ok := a.createdStep(top, dir || top != p); ok {
			a.recordFileOp("Create "+a.relPath(p), []fileStep{st})
		}
		a.afterFileSystemChange(true)
		if n := a.tree.Reveal(p); n != nil {
			a.selectNode(n)
		}
		if !dir {
			a.closeDialog()
			if err := a.openFile(p, 0, 0); err != nil {
				a.errorf("%v", err)
			}
		}
		return nil
	}))
}

func (a *App) relDir(p string) string {
	r := a.relPath(p)
	if r == "." || r == "" {
		return "/"
	}
	return r + "/"
}

func (a *App) explorerRename() {
	if a.focus == focusExplorer && len(a.selectedNodes()) > 1 {
		a.infof("Select a single item to rename")
		return
	}
	n := a.selectedNode()
	if a.focus != focusExplorer || n == nil {
		// Rename the active file.
		t := a.activeTab()
		if t == nil || t.ds.doc.Path == "" {
			return
		}
		n = &workspace.Node{Name: filepath.Base(t.ds.doc.Path), Path: t.ds.doc.Path}
	}
	old := n.Path
	isDir := n.IsDir
	a.openDialog(newPrompt("Rename", "New name for "+n.Name+":", n.Name, func(name string) error {
		np, err := workspace.Rename(old, strings.TrimSpace(name))
		if err != nil {
			return err
		}
		if np == old {
			return nil
		}
		a.retargetDocs(old, np, isDir)
		a.recordFileOp(fmt.Sprintf("Rename %s to %s", filepath.Base(old), a.relPath(np)), []fileStep{{from: old, to: np, isDir: isDir}})
		a.afterFileSystemChange(true)
		if nn := a.tree.Reveal(np); nn != nil {
			a.selectNode(nn)
		}
		a.infof("Renamed to %s%s", a.relPath(np), a.undoHint())
		return nil
	}))
}

// retargetDocs points open documents at their new paths after old (a file,
// or a folder when isDir) was renamed or moved to np.
func (a *App) retargetDocs(old, np string, isDir bool) {
	a.retargetFileClip(old, np)
	for _, ds := range a.docs {
		p := ds.doc.Path
		if p == old || (isDir && strings.HasPrefix(p, old+string(filepath.Separator))) {
			ds.doc.Path = np + strings.TrimPrefix(p, old)
			a.recent.Remove(p)
		}
	}
}

func (a *App) explorerDelete() {
	nodes := a.selectedTopNodes()
	if len(nodes) == 0 {
		return
	}
	msg := "Delete " + confirmText(nodes)
	if len(nodes) == 1 {
		what := "file"
		if nodes[0].IsDir {
			what = "folder and everything in it"
		}
		msg = fmt.Sprintf("Delete %s %q", what, a.relPath(nodes[0].Path))
	}
	type victim struct {
		path  string
		isDir bool
	}
	var victims []victim
	for _, n := range nodes {
		victims = append(victims, victim{n.Path, n.IsDir})
	}
	undoable := a.trashSlot("probe") != ""
	tail := "? This cannot be undone."
	if undoable {
		tail = "? You can undo this (" + a.explorerKeyHint("explorer.undo") + ")."
	}
	desc := "Delete " + describeNodes(nodes)
	a.openDialog(newConfirm("Delete", msg+tail,
		[]string{"Delete", "Cancel"}, 1, func(choice int) {
			if choice != 0 {
				return
			}
			var failed []string
			var steps []fileStep
			for _, v := range victims {
				st, ok, err := a.deleteToTrash(v.path, v.isDir)
				if err != nil {
					failed = append(failed, filepath.Base(v.path)+": "+err.Error())
					continue
				}
				if ok {
					steps = append(steps, st)
				}
			}
			a.recordFileOp(desc, steps)
			hint := ""
			if len(steps) > 0 {
				hint = a.undoHint()
			}
			a.clearMulti()
			a.afterFileSystemChange(true)
			switch {
			case len(failed) > 0:
				a.errorf("Delete failed: %s", strings.Join(failed, "; "))
			case len(victims) == 1:
				a.infof("Deleted %s%s", a.relPath(victims[0].path), hint)
			default:
				a.infof("Deleted %d items%s", len(victims), hint)
			}
		}))
}

func (a *App) explorerRefresh() {
	a.afterFileSystemChange(true)
	a.infof("Project tree refreshed")
}

func (a *App) explorerToggleHidden() {
	a.tree.ShowHidden = !a.tree.ShowHidden
	a.tree.Refresh()
	if a.tree.ShowHidden {
		a.infof("Showing hidden files")
	} else {
		a.infof("Hiding hidden files")
	}
}

// afterFileSystemChange refreshes git status and, when the tree changed,
// the explorer and the cached file list.
func (a *App) afterFileSystemChange(treeChanged bool) {
	if treeChanged {
		// Keep the cursor on the same item when rows appear above it.
		var cur string
		if n := a.selectedNode(); n != nil {
			cur = n.Path
		}
		a.tree.Refresh()
		if i := a.rowIndex(cur); i >= 0 {
			a.explorer.sel = i
			a.explorer.clamp()
		}
		a.refreshFiles()
	}
	a.refreshGit()
}

func (a *App) refreshGit() {
	if !a.cfg.Appearance.GitStatus {
		return
	}
	if a.gitLoading {
		a.gitAgain = true
		return
	}
	a.gitLoading = true
	root := a.root
	a.goSafe(func(ctx context.Context) {
		var st *workspace.GitStatus
		err := errors.New("git status failed")
		defer a.post(func() { // also when LoadGitStatus panics
			a.gitLoading = false
			if err == nil {
				a.git = st
			}
			if a.gitAgain {
				a.gitAgain = false
				a.refreshGit()
			}
		})
		st, err = workspace.LoadGitStatus(ctx, root)
	})
}

// loadFiles builds the project file list in the background; then is called
// on the UI goroutine when it is ready, after a listing that is running.
func (a *App) loadFiles(then func()) {
	if a.filesStale && !a.filesLoading {
		a.listFiles()
	}
	if a.filesLoaded && !a.filesLoading {
		if then != nil {
			then()
		}
		return
	}
	if then != nil {
		a.filesWaiters = append(a.filesWaiters, then)
	}
	if !a.filesLoading {
		a.listFiles()
	}
}

// refreshFiles lists the project again in the background, for files added
// or removed since. The current list stays in use until the new one is ready.
func (a *App) refreshFiles() {
	if !a.filesLoaded && !a.filesLoading {
		return // nothing listed yet: the first use lists it
	}
	a.listFiles()
}

// listFiles starts a listing, or asks for one more when a listing is already
// running: that one may have read a folder before the change.
func (a *App) listFiles() {
	if a.filesLoading {
		a.filesAgain = true
		return
	}
	a.filesLoading = true
	a.filesStale = false
	root, ign, exclude := a.root, a.ign, a.cfg.Search.Exclude
	a.goSafe(func(ctx context.Context) {
		files, err := search.ListFiles(ctx, root, ign, exclude)
		a.post(func() {
			a.filesLoading = false
			if a.filesAgain {
				a.filesAgain = false
				a.listFiles()
				return
			}
			if err != nil && len(files) == 0 {
				a.errorf("Listing project files failed: %v", err)
			}
			a.files = files
			a.filesLoaded = true
			waiters := a.filesWaiters
			a.filesWaiters = nil
			for _, w := range waiters {
				w()
			}
			if a.onFilesListed != nil {
				a.onFilesListed()
			}
		})
	})
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
