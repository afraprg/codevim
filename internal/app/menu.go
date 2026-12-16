package app

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/keymap"
	"codevim/internal/workspace"
)

// --- popup menu -------------------------------------------------------------

// menuItem is one row of a context menu. cmd names the command whose
// shortcut is shown on the right (looked up in ctx); run is what the item
// does, defaulting to running cmd.
type menuItem struct {
	label    string
	cmd      string
	ctx      string
	run      func()
	disabled bool
	sep      bool
}

func menuSep() menuItem { return menuItem{sep: true} }

// contextMenu is a popup list of actions, opened by a right click or by
// Shift+F10. It behaves like a desktop menu: click an item, or press the
// right button, drag onto an item and release.
type contextMenu struct {
	items []menuItem
	keys  []string // shortcut label per item
	x, y  int      // where it was opened
	sel   int
	box   rect
	held  bool // opened by a right press that is still down
	moved bool // the pointer moved while held
	down  bool // a press started inside the menu
}

// openContextMenu shows items with the top-left corner at (x, y), moved
// as needed to stay on screen.
func (a *App) openContextMenu(x, y int, items []menuItem, held bool) {
	// Drop leading, trailing and doubled separators.
	var clean []menuItem
	for _, it := range items {
		if it.sep && (len(clean) == 0 || clean[len(clean)-1].sep) {
			continue
		}
		clean = append(clean, it)
	}
	for len(clean) > 0 && clean[len(clean)-1].sep {
		clean = clean[:len(clean)-1]
	}
	if len(clean) == 0 {
		return
	}
	m := &contextMenu{items: clean, x: x, y: y, held: held, sel: -1}
	m.keys = make([]string, len(clean))
	for i, it := range clean {
		if it.cmd != "" {
			if seq := keymap.Preferred(a.keys.KeysFor(it.ctx, it.cmd), a.extKeys); seq != nil {
				m.keys[i] = seq.Display(a.mac)
			}
		}
	}
	if !held {
		// Opened from the keyboard: preselect the first item.
		m.move(1)
	}
	a.openDialog(m)
}

func (m *contextMenu) selectable(i int) bool {
	return i >= 0 && i < len(m.items) && !m.items[i].sep && !m.items[i].disabled
}

func (m *contextMenu) move(delta int) {
	n := len(m.items)
	i := m.sel
	if i < 0 && delta < 0 {
		i = n
	}
	for range n {
		i = ((i+delta)%n + n) % n
		if m.selectable(i) {
			m.sel = i
			return
		}
	}
}

func (m *contextMenu) activate(a *App, i int) {
	if !m.selectable(i) {
		return
	}
	it := m.items[i]
	a.closeDialog()
	if it.run != nil {
		it.run()
	} else if it.cmd != "" {
		a.runCommand(it.cmd)
	}
}

func (m *contextMenu) key(a *App, k keyEvent) {
	switch {
	case k.is("esc"), k.is("left"), k.is("shift+f10"):
		a.closeDialog()
	case k.is("up"), k.is("shift+tab"):
		m.move(-1)
	case k.is("down"), k.is("tab"):
		m.move(1)
	case k.is("home"), k.is("pgup"):
		m.sel = -1
		m.move(1)
	case k.is("end"), k.is("pgdn"):
		m.sel = -1
		m.move(-1)
	case k.is("enter"), k.text && k.r == ' ':
		m.activate(a, m.sel)
	case k.text:
		// Type the first letter of an item: a unique match runs it, several
		// matches are cycled through.
		var hits []int
		for i, it := range m.items {
			if m.selectable(i) {
				r, _ := utf8.DecodeRuneInString(it.label)
				if unicode.ToLower(r) == unicode.ToLower(k.r) {
					hits = append(hits, i)
				}
			}
		}
		switch len(hits) {
		case 0:
		case 1:
			m.activate(a, hits[0])
		default:
			next := hits[0]
			for _, h := range hits {
				if h > m.sel {
					next = h
					break
				}
			}
			m.sel = next
		}
	}
}

func (m *contextMenu) paste(*App, string) {}

func (m *contextMenu) itemAt(x, y int) int {
	if !m.box.contains(x, y) || x == m.box.x || x == m.box.x+m.box.w-1 {
		return -1
	}
	i := y - m.box.y - 1
	if i < 0 || i >= len(m.items) {
		return -1
	}
	return i
}

func (m *contextMenu) mouse(a *App, ev *tcell.EventMouse) {
	x, y := ev.Position()
	btn := ev.Buttons()
	if btn&(tcell.WheelUp|tcell.WheelDown|tcell.WheelLeft|tcell.WheelRight) != 0 {
		return
	}
	idx := m.itemAt(x, y)
	if btn&(tcell.Button1|tcell.Button2) != 0 {
		if m.held {
			if x != m.x || y != m.y {
				m.moved = true
			}
		} else if !m.down && !m.box.contains(x, y) {
			// A fresh click outside closes the menu; a right click
			// elsewhere opens the menu for that spot instead.
			a.closeDialog()
			if btn&tcell.Button2 != 0 {
				a.rightClick(x, y, true)
			}
			return
		} else {
			m.down = true
		}
		if m.selectable(idx) {
			m.sel = idx
		} else if m.held {
			m.sel = -1
		}
		return
	}
	// Release.
	held, moved, down := m.held, m.moved, m.down
	m.held, m.down = false, false
	if m.selectable(idx) && ((held && moved) || down) {
		m.activate(a, idx)
	}
}

func (m *contextMenu) draw(a *App) {
	sw, sh := a.screen.Size()
	labelW, keyW := 0, 0
	for i, it := range m.items {
		labelW = max(labelW, textWidth(it.label))
		keyW = max(keyW, textWidth(m.keys[i]))
	}
	w := labelW + 4
	if keyW > 0 {
		w += keyW + 3
	}
	w = min(w, sw)
	h := min(len(m.items)+2, sh)
	x, y := m.x, m.y
	if x+w > sw {
		x = max(0, sw-w)
	}
	if y+h > sh {
		y = max(0, sh-h)
	}
	m.box = rect{x, y, w, h}
	bg := a.st.get("dialog")
	border := a.st.get("dialog.border")
	a.shadow(m.box)
	a.box(m.box, "", border, border, bg)
	for i, it := range m.items {
		ry := y + 1 + i
		if ry >= y+h-1 {
			break
		}
		if it.sep {
			a.screen.SetContent(x, ry, '├', nil, border)
			for cx := x + 1; cx < x+w-1; cx++ {
				a.screen.SetContent(cx, ry, '─', nil, border)
			}
			a.screen.SetContent(x+w-1, ry, '┤', nil, border)
			continue
		}
		st, keySt := bg, a.st.get("dialog.key")
		switch {
		case it.disabled:
			st, keySt = a.st.get("dialog.dim"), a.st.get("dialog.dim")
		case i == m.sel:
			st = a.st.get("dialog.selected")
			keySt = st
		}
		a.fill(rect{x + 1, ry, w - 2, 1}, st)
		if i == m.sel && !it.disabled {
			a.screen.SetContent(x+1, ry, accentBar, nil, a.accent(st))
		}
		a.drawText(x+2, ry, w-4, it.label, st)
		if k := m.keys[i]; k != "" && w-4-labelW-2 >= textWidth(k) {
			a.drawText(x+w-2-textWidth(k), ry, textWidth(k), k, keySt)
		}
	}
}

// --- what a right click opens ----------------------------------------------

// rightClick opens the context menu for whatever is at (x, y). held is true
// when the right button is still down (press–drag–release selection).
func (a *App) rightClick(x, y int, held bool) {
	g := &a.geo
	switch {
	case g.sidebar.contains(x, y):
		a.focus = focusExplorer
		var n *workspace.Node
		if y >= a.explorer.listTop {
			idx := a.explorer.scroll + y - a.explorer.listTop
			if rows := a.explorerRows(); idx >= 0 && idx < len(rows) {
				n = rows[idx]
				if a.multiActive() && a.explorer.multi[n.Path] {
					// Right-click inside the selection acts on all of it.
					a.explorer.sel = idx
					a.explorer.multiLead = n.Path
					if len(a.selectedNodes()) > 1 {
						a.openContextMenu(x, y, a.explorerMultiMenu(), held)
						return
					}
				}
				a.clearMulti()
				a.explorer.sel = idx
			}
		}
		a.openContextMenu(x, y, a.explorerMenu(n), held)
		return
	case g.terminal.contains(x, y), g.status.contains(x, y):
		return
	}
	p := a.paneAt(x, y)
	if p == nil {
		return
	}
	a.activePane = p
	a.focus = focusEditor
	if p.tabBar.contains(x, y) {
		for _, h := range p.tabHits {
			if x >= h.x0 && x < h.x1 {
				p.active = h.index
				a.onTabActivated()
				a.openContextMenu(x, y, a.tabMenu(p, h.index), held)
				return
			}
		}
		return
	}
	if p.findRect.contains(x, y) {
		return
	}
	t := p.current()
	if t == nil {
		return
	}
	v := t.view
	// Like GoLand: keep the selection when clicking inside it, otherwise
	// move the caret to the click first.
	pos := a.screenToPos(p, v, max(x, p.text.x), y)
	inside := false
	for _, c := range v.Cursors {
		s, e := c.Range()
		if c.HasSelection() && s.LessEq(pos) && pos.LessEq(e) {
			inside = true
			break
		}
	}
	if !inside {
		v.SetCursor(pos)
		v.Doc.SealUndo()
	}
	a.openContextMenu(x, y, a.editorMenu(), held)
}

// showContextMenu opens the menu for the focused area from the keyboard.
func (a *App) showContextMenu() {
	if a.focus == focusExplorer && a.explorer.visible {
		n := a.selectedNode()
		y := a.explorer.listTop + a.explorer.sel - a.explorer.scroll
		items := a.explorerMenu(n)
		if len(a.selectedNodes()) > 1 {
			items = a.explorerMultiMenu()
		}
		a.openContextMenu(a.geo.sidebar.x+2, y+1, items, false)
		return
	}
	p := a.activePane
	t := p.current()
	if t == nil {
		return
	}
	x, y, ok := a.caretScreenPos(p, t.view, t.view.Primary().Pos)
	if !ok {
		x, y = p.text.x+2, p.text.y+1
	}
	a.focus = focusEditor
	a.openContextMenu(x, y+1, a.editorMenu(), false)
}

// fileItems are the path actions shared by the tab and editor menus.
func (a *App) fileItems(path string) []menuItem {
	none := path == ""
	return []menuItem{
		{label: "Copy Path", cmd: "file.copyPath", disabled: none, run: func() { a.copyPath(path, false) }},
		{label: "Copy Relative Path", cmd: "file.copyRelativePath", disabled: none, run: func() { a.copyPath(path, true) }},
		{label: "Reveal in Explorer", cmd: "view.revealInExplorer", disabled: none},
		{label: revealInOSTitle(), cmd: "file.revealInOS", disabled: none, run: func() { a.revealInOS(path) }},
		menuSep(),
		{label: "Rename File…", cmd: "file.rename", disabled: none},
	}
}

func (a *App) editorMenu() []menuItem {
	path := ""
	if t := a.activeTab(); t != nil {
		path = t.ds.doc.Path
	}
	items := []menuItem{
		{label: "Cut", cmd: "edit.cut"},
		{label: "Copy", cmd: "edit.copy"},
		{label: "Paste", cmd: "edit.paste"},
		menuSep(),
		{label: "Go to Declaration", cmd: "nav.declaration"},
		{label: "Find Usages", cmd: "nav.usages"},
		{label: "Rename…", cmd: "refactor.rename"},
		{label: "Extract Variable…", cmd: "refactor.extractVariable"},
		{label: "Extract Method…", cmd: "refactor.extractMethod"},
		{label: "Inline…", cmd: "refactor.inline"},
		{label: "Change Signature…", cmd: "refactor.changeSignature"},
		{label: "Safe Delete…", cmd: "refactor.safeDelete"},
		menuSep(),
		{label: "Select All", cmd: "edit.selectAll"},
		{label: "Toggle Line Comment", cmd: "edit.toggleComment"},
		{label: "Duplicate Line or Selection", cmd: "edit.duplicate"},
		menuSep(),
		{label: "Find in File…", cmd: "find.find"},
		{label: "Find in Project…", cmd: "find.inProject"},
		{label: "Go to Line…", cmd: "nav.gotoLine"},
		menuSep(),
		{label: "Split Right", cmd: "pane.splitRight"},
		{label: "Split Down", cmd: "pane.splitDown"},
		menuSep(),
	}
	return append(items, a.fileItems(path)...)
}

func (a *App) tabMenu(p *pane, i int) []menuItem {
	t := p.tabs[i]
	n := len(p.tabs)
	items := []menuItem{
		{label: "Close", cmd: "tab.close", run: func() { a.closeTab(p, i) }},
		{label: "Close Other Tabs", cmd: "file.closeOthers", disabled: n < 2, run: func() { a.closeTabs(p, t) }},
		{label: "Close Tabs to the Left", disabled: i == 0, run: func() {
			a.closeTabList(p, append([]*tab(nil), p.tabs[:i]...))
		}},
		{label: "Close Tabs to the Right", disabled: i == n-1, run: func() {
			a.closeTabList(p, append([]*tab(nil), p.tabs[i+1:]...))
		}},
		{label: "Close All Tabs", cmd: "file.closeAll", run: func() { a.closeTabs(p, nil) }},
		menuSep(),
		{label: "Split Right", cmd: "pane.splitRight"},
		{label: "Split Down", cmd: "pane.splitDown"},
		menuSep(),
	}
	items = append(items, a.fileItems(t.ds.doc.Path)...)
	return append(items, menuItem{label: "Reload from Disk", cmd: "file.reload", disabled: t.ds.doc.Path == ""})
}

// explorerMenu is the menu for node n, or for the project root when n is nil
// (a click below the last row).
func (a *App) explorerMenu(n *workspace.Node) []menuItem {
	ctx := keymap.Explorer
	dir := a.root
	path := a.root
	isRoot := true
	if n != nil {
		dir = workspace.Dir(n)
		path = n.Path
		isRoot = n.Path == a.root
	}
	isFile := n != nil && !n.IsDir
	searchDir := dir
	pasteLabel := "Paste"
	if fc := a.fileClip; len(fc.paths) > 0 {
		pasteLabel = "Paste " + filepath.Base(fc.paths[0])
		if len(fc.paths) > 1 {
			pasteLabel = "Paste " + plural(len(fc.paths), "item", "items")
		}
	}
	hidden := "Show Hidden Files"
	if a.tree.ShowHidden {
		hidden = "Hide Hidden Files"
	}
	on := func(fn func()) func() {
		return func() {
			a.focus = focusExplorer
			if n != nil {
				a.selectNode(n)
			}
			fn()
		}
	}
	items := []menuItem{
		{label: "New File…", cmd: "explorer.newFile", ctx: ctx, run: func() { a.explorerNewFileIn(dir, false) }},
		{label: "New Folder…", cmd: "explorer.newFolder", ctx: ctx, run: func() { a.explorerNewFileIn(dir, true) }},
		menuSep(),
	}
	if isFile {
		items = append(items,
			menuItem{label: "Open", cmd: "explorer.open", ctx: ctx, run: func() { a.openFromMenu(path, 0) }},
			menuItem{label: "Open in Split Right", run: func() { a.openFromMenu(path, 1) }},
			menuItem{label: "Open in Split Down", run: func() { a.openFromMenu(path, 2) }},
			menuSep(),
		)
	}
	items = append(items,
		menuItem{label: "Find in Folder…", run: func() { a.projectSearchIn(searchDir) }},
		menuSep(),
		menuItem{label: "Cut", cmd: "explorer.cut", ctx: ctx, disabled: isRoot, run: on(func() { a.explorerCopyFiles(true) })},
		menuItem{label: "Copy", cmd: "explorer.copy", ctx: ctx, disabled: isRoot, run: on(func() { a.explorerCopyFiles(false) })},
		menuItem{label: pasteLabel, cmd: "explorer.paste", ctx: ctx, disabled: len(a.fileClip.paths) == 0, run: on(a.explorerPasteFiles)},
		menuSep(),
		menuItem{label: "Copy Path", run: func() { a.copyPath(path, false) }},
		menuItem{label: "Copy Relative Path", disabled: isRoot, run: func() { a.copyPath(path, true) }},
		menuItem{label: "Copy Name", run: func() { a.copyText(filepath.Base(path), "name") }},
		menuItem{label: revealInOSTitle(), run: func() { a.revealInOS(path) }},
		menuSep(),
		menuItem{label: "Rename…", cmd: "explorer.rename", ctx: ctx, disabled: isRoot, run: on(a.explorerRename)},
		menuItem{label: "Delete…", cmd: "explorer.delete", ctx: ctx, disabled: isRoot, run: on(a.explorerDelete)},
		menuSep(),
		menuItem{label: "Collapse All", cmd: "explorer.collapseAll", ctx: ctx},
		menuItem{label: hidden, cmd: "explorer.toggleHidden", ctx: ctx},
		menuItem{label: "Refresh", cmd: "explorer.refresh", ctx: ctx},
	)
	return items
}

// explorerMultiMenu is the menu for several selected explorer items.
func (a *App) explorerMultiMenu() []menuItem {
	ctx := keymap.Explorer
	top := a.selectedTopNodes()
	files := dragFiles(a.selectedNodes())
	paths := nodePaths(top)
	copyPaths := func(relative bool) {
		out := make([]string, len(paths))
		for i, p := range paths {
			out[i] = p
			if relative {
				if r, err := filepath.Rel(a.root, p); err == nil && !strings.HasPrefix(r, "..") {
					out[i] = filepath.ToSlash(r)
				}
			}
		}
		a.clip.Copy(strings.Join(out, "\n"), false)
		a.infof("Copied %s", plural(len(out), "path", "paths"))
	}
	openLabel := "Open Files"
	if len(files) == 1 {
		openLabel = "Open File"
	}
	return []menuItem{
		{label: openLabel, cmd: "explorer.open", ctx: ctx, disabled: len(files) == 0, run: func() { a.explorerOpenSelection() }},
		menuSep(),
		{label: "Cut", cmd: "explorer.cut", ctx: ctx, disabled: len(top) == 0},
		{label: "Copy", cmd: "explorer.copy", ctx: ctx, disabled: len(top) == 0},
		menuSep(),
		{label: "Copy Paths", disabled: len(top) == 0, run: func() { copyPaths(false) }},
		{label: "Copy Relative Paths", disabled: len(top) == 0, run: func() { copyPaths(true) }},
		menuSep(),
		{label: fmt.Sprintf("Delete %d Items…", len(top)), cmd: "explorer.delete", ctx: ctx, disabled: len(top) == 0},
		menuSep(),
		{label: "Select All", cmd: "explorer.selectAll", ctx: ctx},
		{label: "Collapse All", cmd: "explorer.collapseAll", ctx: ctx},
		{label: "Refresh", cmd: "explorer.refresh", ctx: ctx},
	}
}

// openFromMenu opens path in the active pane (split 0), or in a new pane
// to the right (1) or below (2) holding just that file.
func (a *App) openFromMenu(path string, split int) {
	if split != 0 && a.activeTab() != nil {
		a.splitActive(split == 1)
		np := a.activePane
		dup := np.current()
		if err := a.openFile(path, 0, 0); err != nil {
			a.errorf("%v", err)
			return
		}
		if dup != nil && np.current() != dup {
			a.removeTab(np, dup)
		}
		a.focus = focusEditor
		return
	}
	if err := a.openFile(path, 0, 0); err != nil {
		a.errorf("%v", err)
		return
	}
	a.focus = focusEditor
}

func (a *App) copyText(text, what string) {
	a.clip.Copy(text, false)
	a.infof("Copied %s: %s", what, text)
}

func (a *App) copyPath(path string, relative bool) {
	if path == "" {
		return
	}
	if relative {
		r, err := filepath.Rel(a.root, path)
		if err != nil || strings.HasPrefix(r, "..") {
			r = path
		}
		a.copyText(filepath.ToSlash(r), "relative path")
		return
	}
	a.copyText(path, "path")
}

func revealInOSTitle() string {
	switch runtime.GOOS {
	case "darwin":
		return "Reveal in Finder"
	case "windows":
		return "Show in Explorer"
	}
	return "Open Containing Folder"
}

// startProcess launches the system file manager; tests replace it.
var startProcess = func(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() //nolint:errcheck // reap; the result does not matter
	return nil
}

func (a *App) revealInOS(path string) {
	if path == "" {
		return
	}
	var err error
	switch runtime.GOOS {
	case "darwin":
		err = startProcess("open", "-R", path)
	case "windows":
		err = startProcess("explorer", "/select,"+path)
	default:
		dir := path
		if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
			dir = filepath.Dir(path)
		}
		err = startProcess("xdg-open", dir)
	}
	if err != nil {
		a.errorf("Could not open the file manager: %v", err)
	}
}
