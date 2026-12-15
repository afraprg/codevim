package app

import (
	"fmt"

	"codevim/internal/session"
)

// closeTab closes tab i of pane p, asking about unsaved changes when this is
// the last view of the document.
func (a *App) closeTab(p *pane, i int) {
	if i < 0 || i >= len(p.tabs) {
		return
	}
	t := p.tabs[i]
	if t.ds.refs == 1 && t.ds.doc.Dirty() && a.cfg.Files.ConfirmUnsavedClose {
		a.openDialog(newConfirm("Unsaved changes",
			fmt.Sprintf("Save changes to %s before closing?", t.ds.doc.DisplayName()),
			[]string{"Save", "Don't Save", "Cancel"}, 0, func(choice int) {
				switch choice {
				case 0:
					a.saveDoc(t.ds, func() { a.removeTab(p, t) })
				case 1:
					a.removeTab(p, t)
				}
			}))
		return
	}
	a.removeTab(p, t)
}

func (a *App) removeTab(p *pane, t *tab) {
	idx := -1
	for i, x := range p.tabs {
		if x == t {
			idx = i
		}
	}
	if idx < 0 {
		return
	}
	p.tabs = append(p.tabs[:idx], p.tabs[idx+1:]...)
	if p.active > idx || p.active >= len(p.tabs) {
		p.active--
	}
	if p.active < 0 {
		p.active = 0
	}
	a.releaseView(t)
	if len(p.tabs) == 0 && len(a.allPanes()) > 1 {
		a.closePane(p)
	}
	if a.activeView() == nil && a.focus == focusEditor && a.explorer.visible {
		a.focus = focusExplorer
	}
	a.onTabActivated()
}

// closeTabs closes several tabs, asking once about unsaved documents.
func (a *App) closeTabs(p *pane, keep *tab) {
	var victims []*tab
	for _, t := range p.tabs {
		if t != keep {
			victims = append(victims, t)
		}
	}
	a.closeTabList(p, victims)
}

// closeTabList closes the given tabs of p, asking once about unsaved ones.
func (a *App) closeTabList(p *pane, victims []*tab) {
	dirty := 0
	for _, t := range victims {
		if t.ds.refs == 1 && t.ds.doc.Dirty() {
			dirty++
		}
	}
	doClose := func() {
		for _, t := range victims {
			a.removeTab(p, t)
		}
	}
	if dirty == 0 || !a.cfg.Files.ConfirmUnsavedClose {
		doClose()
		return
	}
	a.openDialog(newConfirm("Unsaved changes", fmt.Sprintf("%d file(s) have unsaved changes.", dirty),
		[]string{"Save All", "Discard", "Cancel"}, 0, func(choice int) {
			switch choice {
			case 0:
				if a.saveAll() {
					doClose()
				}
			case 1:
				doClose()
			}
		}))
}

func (a *App) cycleTab(delta int) {
	p := a.activePane
	if len(p.tabs) < 2 {
		return
	}
	p.active = (p.active + delta + len(p.tabs)) % len(p.tabs)
	a.focus = focusEditor
	a.onTabActivated()
}

func (a *App) moveTab(delta int) {
	p := a.activePane
	j := p.active + delta
	if j < 0 || j >= len(p.tabs) {
		return
	}
	p.tabs[p.active], p.tabs[j] = p.tabs[j], p.tabs[p.active]
	p.active = j
}

func (a *App) focusNextPane() {
	panes := a.allPanes()
	if len(panes) < 2 {
		return
	}
	for i, p := range panes {
		if p == a.activePane {
			a.activePane = panes[(i+1)%len(panes)]
			break
		}
	}
	a.focus = focusEditor
	a.onTabActivated()
}

// onTabActivated runs checks when the visible document changes.
func (a *App) onTabActivated() {
	t := a.activeTab()
	if t == nil {
		return
	}
	if t.ds.doc.ChangedOnDisk() {
		a.checkExternalChanges()
	}
	if t.ds.doc.Path != "" {
		a.recent.Add(t.ds.doc.Path)
	}
}

// --- sessions --------------------------------------------------------------------

func (a *App) saveSession() {
	if !a.cfg.Files.RestoreSession || a.noSess {
		return
	}
	s := &session.Session{Root: a.root, SidebarVisible: a.explorer.visible, Expanded: a.tree.ExpandedPaths()}
	seen := map[string]bool{}
	activeView := a.activeView()
	for _, p := range a.allPanes() {
		for _, t := range p.tabs {
			path := t.ds.doc.Path
			if path == "" || seen[path] {
				continue
			}
			seen[path] = true
			c := t.view.Primary().Pos
			if t.view == activeView {
				s.Active = len(s.Files)
			}
			s.Files = append(s.Files, session.FileState{Path: path, Line: c.Line, Col: c.Col, TopLine: t.view.TopLine})
		}
	}
	if err := session.Save(a.stateDir, s); err != nil {
		a.errorf("Saving session: %v", err)
	}
}

func (a *App) restoreSession() bool {
	s, err := session.Load(a.stateDir, a.root)
	if err != nil || s == nil {
		return false
	}
	a.explorer.visible = s.SidebarVisible
	for _, p := range s.Expanded {
		if n := a.tree.Reveal(p); n != nil {
			a.tree.Expand(n)
		}
	}
	opened := 0
	for _, f := range s.Files {
		if !fileExists(f.Path) {
			continue
		}
		if err := a.openFile(f.Path, 0, 0); err != nil {
			continue
		}
		if v := a.activeView(); v != nil {
			v.SetCursor(editorPos(f.Line, f.Col))
			v.TopLine = f.TopLine
			v.ScrollToCursor()
		}
		opened++
	}
	if opened > 0 && s.Active >= 0 && s.Active < len(a.activePane.tabs) {
		a.activePane.active = s.Active
	}
	return opened > 0
}
