package app

import (
	"path/filepath"
	"sort"
	"strings"

	"codevim/internal/config"
	"codevim/internal/editor"
	"codevim/internal/syntax"
	"codevim/internal/workspace"
)

// command is an action reachable from key bindings and the command palette.
type command struct {
	ID       string
	Title    string
	Category string
	Hidden   bool // not listed in the palette (e.g. raw cursor movement)
	run      func(a *App)
}

// registry is the central list of commands.
type registry struct {
	byID  map[string]*command
	order []*command
}

func newRegistry() *registry { return &registry{byID: map[string]*command{}} }

func (r *registry) add(c *command) {
	if _, dup := r.byID[c.ID]; dup {
		panic("duplicate command " + c.ID)
	}
	r.byID[c.ID] = c
	r.order = append(r.order, c)
}

func (r *registry) get(id string) *command { return r.byID[id] }

// all returns the commands sorted by category and title.
func (r *registry) all() []*command {
	out := append([]*command(nil), r.order...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return out[i].Category < out[j].Category
		}
		return out[i].Title < out[j].Title
	})
	return out
}

func editorPos(line, col int) editor.Pos { return editor.Pos{Line: line, Col: col} }

// withView runs fn on the active editor view (if the editor is focused or
// focusable) and keeps the caret visible.
func withView(fn func(a *App, v *editor.View)) func(a *App) {
	return func(a *App) {
		v := a.activeView()
		if v == nil {
			return
		}
		if a.focus != focusEditor && a.focus != focusFind {
			a.focus = focusEditor
		}
		fn(a, v)
		v.ScrollToCursor()
	}
}

func registerCommands(a *App) {
	r := a.cmds
	add := func(id, cat, title string, fn func(a *App)) {
		r.add(&command{ID: id, Category: cat, Title: title, run: fn})
	}
	hidden := func(id, title string, fn func(a *App)) {
		r.add(&command{ID: id, Category: "Caret", Title: title, Hidden: true, run: fn})
	}

	// --- cursor movement (hidden from the palette) ---
	moves := []struct {
		name, move, sel string
		fn              func(v *editor.View, extend bool)
	}{
		{"left", "Move Left", "Select Left", (*editor.View).MoveLeft},
		{"right", "Move Right", "Select Right", (*editor.View).MoveRight},
		{"up", "Move Up", "Select Up", (*editor.View).MoveUp},
		{"down", "Move Down", "Select Down", (*editor.View).MoveDown},
		{"wordLeft", "Move Word Left", "Select Word Left", (*editor.View).WordLeft},
		{"wordRight", "Move Word Right", "Select Word Right", (*editor.View).WordRight},
		{"lineStart", "Move to Line Start", "Select to Line Start", (*editor.View).LineStart},
		{"lineEnd", "Move to Line End", "Select to Line End", (*editor.View).LineEnd},
		{"pageUp", "Move Page Up", "Select Page Up", (*editor.View).PageUp},
		{"pageDown", "Move Page Down", "Select Page Down", (*editor.View).PageDown},
		{"docStart", "Move to File Start", "Select to File Start", (*editor.View).DocStart},
		{"docEnd", "Move to File End", "Select to File End", (*editor.View).DocEnd},
	}
	for _, m := range moves {
		m := m
		hidden("cursor."+m.name, m.move, withView(func(a *App, v *editor.View) { m.fn(v, false) }))
		hidden("cursor."+m.name+"Select", m.sel, withView(func(a *App, v *editor.View) { m.fn(v, true) }))
	}

	// --- editing ---
	add("edit.backspace", "Edit", "Backspace", withView(func(a *App, v *editor.View) { v.Backspace() }))
	add("edit.delete", "Edit", "Delete", withView(func(a *App, v *editor.View) { v.DeleteForward() }))
	add("edit.deleteWordLeft", "Edit", "Delete Word Left", withView(func(a *App, v *editor.View) { v.DeleteWordLeft() }))
	add("edit.deleteWordRight", "Edit", "Delete Word Right", withView(func(a *App, v *editor.View) { v.DeleteWordRight() }))
	add("edit.newline", "Edit", "New Line", withView(func(a *App, v *editor.View) { v.Newline() }))
	add("edit.insertLineBelow", "Edit", "Start New Line Below", withView(func(a *App, v *editor.View) { v.InsertLineBelow() }))
	add("edit.insertLineAbove", "Edit", "Start New Line Above", withView(func(a *App, v *editor.View) { v.InsertLineAbove() }))
	add("edit.tab", "Edit", "Insert Tab / Indent", withView(func(a *App, v *editor.View) { v.Tab() }))
	add("edit.unindent", "Edit", "Unindent", withView(func(a *App, v *editor.View) { v.Unindent() }))
	add("edit.indent", "Edit", "Indent Selection", withView(func(a *App, v *editor.View) { v.Indent() }))
	add("edit.undo", "Edit", "Undo", withView(func(a *App, v *editor.View) {
		if t := a.activeTab(); t != nil && a.undoRefactoring(t.ds, true) {
			return
		}
		if !v.Undo() {
			a.infof("Nothing to undo")
		}
	}))
	add("edit.redo", "Edit", "Redo", withView(func(a *App, v *editor.View) {
		if t := a.activeTab(); t != nil && a.undoRefactoring(t.ds, false) {
			return
		}
		if !v.Redo() {
			a.infof("Nothing to redo")
		}
	}))
	add("edit.copy", "Edit", "Copy", withView(func(a *App, v *editor.View) {
		text, lw := v.Copy()
		a.clip.Copy(text, lw)
	}))
	add("edit.cut", "Edit", "Cut", withView(func(a *App, v *editor.View) {
		text, lw := v.Cut()
		a.clip.Copy(text, lw)
	}))
	add("edit.paste", "Edit", "Paste", withView(func(a *App, v *editor.View) {
		text, lw := a.clip.Paste()
		if text != "" {
			v.Paste(text, lw)
		}
	}))
	add("edit.selectAll", "Selection", "Select All", withView(func(a *App, v *editor.View) { v.SelectAll() }))
	add("edit.duplicate", "Edit", "Duplicate Line or Selection", withView(func(a *App, v *editor.View) { v.Duplicate() }))
	add("edit.deleteLine", "Edit", "Delete Line", withView(func(a *App, v *editor.View) { v.DeleteLines() }))
	add("edit.moveLineUp", "Edit", "Move Line Up", withView(func(a *App, v *editor.View) { v.MoveLinesUp() }))
	add("edit.moveLineDown", "Edit", "Move Line Down", withView(func(a *App, v *editor.View) { v.MoveLinesDown() }))
	add("edit.toggleComment", "Edit", "Toggle Line Comment", withView(func(a *App, v *editor.View) {
		if v.Doc.Comment.Line == "" && v.Doc.Comment.BlockStart == "" {
			a.setStatus(statusWarn, "No comment syntax for "+v.Doc.Language)
			return
		}
		v.ToggleComment()
	}))
	add("edit.addCursorAbove", "Selection", "Add Caret Above", withView(func(a *App, v *editor.View) { v.AddCursorAbove() }))
	add("edit.addCursorBelow", "Selection", "Add Caret Below", withView(func(a *App, v *editor.View) { v.AddCursorBelow() }))
	add("edit.selectNextOccurrence", "Selection", "Add Selection for Next Occurrence", withView(func(a *App, v *editor.View) {
		if !v.SelectNextOccurrence() {
			a.infof("No more occurrences")
		}
	}))
	add("edit.unselectOccurrence", "Selection", "Unselect Occurrence", withView(func(a *App, v *editor.View) { v.UnselectOccurrence() }))
	add("edit.selectAllOccurrences", "Selection", "Select All Occurrences", withView(func(a *App, v *editor.View) {
		if n := v.SelectAllOccurrences(); n > 0 {
			a.infof("%d occurrences", n)
		}
	}))
	add("edit.escape", "Edit", "Escape", func(a *App) {
		switch {
		case a.focus == focusExplorer:
			a.focus = focusEditor
		case a.find.open:
			a.closeFind()
		default:
			if v := a.activeView(); v != nil {
				v.Escape()
			}
		}
	})
	r.get("edit.escape").Hidden = true
	add("edit.suggest", "Edit", "Show Suggestions", func(a *App) {
		if a.focus == focusFind {
			a.focus = focusEditor
		}
		a.openSuggest(true)
	})
	add("edit.parameterInfo", "Edit", "Show Parameter Info", func(a *App) {
		if a.focus == focusFind {
			a.focus = focusEditor
		}
		a.showHint(true)
	})

	// --- files ---
	add("file.new", "File", "New File", func(a *App) { a.newUntitled() })
	add("file.open", "File", "Open File…", func(a *App) { a.openFilePrompt() })
	add("file.save", "File", "Save", func(a *App) {
		if t := a.activeTab(); t != nil {
			a.saveDoc(t.ds, nil)
		}
	})
	add("file.saveAs", "File", "Save As…", func(a *App) {
		if t := a.activeTab(); t != nil {
			a.saveAs(t.ds, nil)
		}
	})
	add("file.saveAll", "File", "Save All", func(a *App) { a.saveAll() })
	add("file.reload", "File", "Reload from Disk", func(a *App) { a.reloadActive() })
	add("file.closeAll", "File", "Close All Tabs", func(a *App) { a.closeTabs(a.activePane, nil) })
	add("file.closeOthers", "File", "Close Other Tabs", func(a *App) { a.closeTabs(a.activePane, a.activeTab()) })
	add("app.quit", "File", "Quit", func(a *App) { a.requestQuit() })
	activePath := func() string {
		if t := a.activeTab(); t != nil {
			return t.ds.doc.Path
		}
		return ""
	}
	add("file.rename", "File", "Rename File…", func(a *App) {
		if activePath() == "" {
			a.infof("The file has not been saved yet")
			return
		}
		a.focus = focusEditor
		a.explorerRename()
	})
	add("file.copyPath", "File", "Copy Path", func(a *App) { a.copyPath(activePath(), false) })
	add("file.copyRelativePath", "File", "Copy Relative Path", func(a *App) { a.copyPath(activePath(), true) })
	add("file.revealInOS", "File", revealInOSTitle(), func(a *App) { a.revealInOS(activePath()) })

	// --- tabs and panes ---
	add("tab.close", "Tabs", "Close Tab", func(a *App) {
		p := a.activePane
		if len(p.tabs) == 0 {
			if len(a.allPanes()) > 1 {
				a.closePane(p)
			}
			return
		}
		a.closeTab(p, p.active)
	})
	add("tab.next", "Tabs", "Next Tab", func(a *App) { a.cycleTab(1) })
	add("tab.prev", "Tabs", "Previous Tab", func(a *App) { a.cycleTab(-1) })
	add("tab.moveLeft", "Tabs", "Move Tab Left", func(a *App) { a.moveTab(-1) })
	add("tab.moveRight", "Tabs", "Move Tab Right", func(a *App) { a.moveTab(1) })
	add("pane.splitRight", "Panes", "Split Right", func(a *App) { a.splitActive(true) })
	add("pane.splitDown", "Panes", "Split Down", func(a *App) { a.splitActive(false) })
	add("pane.close", "Panes", "Close Pane", func(a *App) {
		if len(a.allPanes()) < 2 {
			a.infof("Only one pane")
			return
		}
		p := a.activePane
		a.closeTabs(p, nil)
		if len(p.tabs) == 0 && len(a.allPanes()) > 1 {
			a.closePane(p)
		}
	})
	add("pane.focusNext", "Panes", "Focus Next Pane", func(a *App) { a.focusNextPane() })

	// --- navigation ---
	add("nav.gotoLine", "Navigate", "Go to Line:Column…", func(a *App) { a.gotoLinePrompt() })
	add("nav.searchFiles", "Navigate", "Search Files…", func(a *App) { a.fileSearch() })
	add("nav.recentFiles", "Navigate", "Recent Files…", func(a *App) { a.recentFiles() })
	add("nav.matchingBracket", "Navigate", "Jump to Matching Bracket", withView(func(a *App, v *editor.View) {
		if !v.JumpToMatchingBracket(a.bracketSkip(v)) {
			a.infof("No matching bracket")
		}
	}))
	add("nav.declaration", "Navigate", "Go to Declaration", func(a *App) { a.focusEditorForNav(); a.goToDeclaration() })
	add("nav.usages", "Navigate", "Find Usages", func(a *App) { a.focusEditorForNav(); a.findUsages() })
	add("refactor.rename", "Refactor", "Rename…", func(a *App) { a.renameSymbol() })
	add("refactor.extractMethod", "Refactor", "Extract Method…", func(a *App) { a.extractMethod() })
	add("refactor.extractVariable", "Refactor", "Extract Variable…", func(a *App) { a.extractVariable() })
	add("refactor.inline", "Refactor", "Inline…", func(a *App) { a.inlineSymbol() })
	add("refactor.changeSignature", "Refactor", "Change Signature…", func(a *App) { a.changeSignature() })
	add("refactor.safeDelete", "Refactor", "Safe Delete…", func(a *App) { a.safeDelete() })
	add("nav.back", "Navigate", "Back", func(a *App) { a.navigate(-1) })
	add("nav.forward", "Navigate", "Forward", func(a *App) { a.navigate(1) })

	// --- find ---
	add("find.find", "Find", "Find in File", func(a *App) { a.openFind(false) })
	add("find.replace", "Find", "Replace in File", func(a *App) { a.openFind(true) })
	add("find.next", "Find", "Find Next", func(a *App) { a.findStep(1) })
	add("find.prev", "Find", "Find Previous", func(a *App) { a.findStep(-1) })
	add("find.inProject", "Find", "Find in Project…", func(a *App) { a.projectSearch() })

	// --- view ---
	add("view.commandPalette", "View", "Command Palette", func(a *App) { a.commandPalette() })
	add("view.keyboardShortcuts", "Help", "Keyboard Shortcuts", func(a *App) { a.shortcutsDialog() })
	add("view.toggleExplorer", "View", "Toggle Project Explorer", func(a *App) { a.toggleExplorer() })
	add("view.contextMenu", "View", "Show Context Menu", func(a *App) { a.showContextMenu() })
	add("view.revealInExplorer", "View", "Reveal File in Explorer", func(a *App) { a.revealInExplorer() })
	add("view.toggleTerminal", "View", "Toggle Terminal", func(a *App) { a.toggleTerminal() })
	add("view.restartTerminal", "View", "Restart Terminal", func(a *App) { a.restartTerminal() })
	add("view.toggleLineNumbers", "View", "Toggle Line Numbers", func(a *App) {
		a.cfg.Editor.LineNumbers = !a.cfg.Editor.LineNumbers
	})
	add("view.toggleWordWrap", "View", "Toggle Word Wrap", func(a *App) {
		a.opts.WordWrap = !a.opts.WordWrap
		for _, p := range a.allPanes() {
			for _, t := range p.tabs {
				t.view.LeftCol = 0
				t.view.TopRow = 0
			}
		}
		if v := a.activeView(); v != nil {
			v.ScrollToCursor()
		}
		a.infof("Word wrap %s", onOff(a.opts.WordWrap))
	})
	add("view.toggleWhitespace", "View", "Toggle Whitespace Rendering", func(a *App) {
		a.cfg.Editor.ShowWhitespace = !a.cfg.Editor.ShowWhitespace
	})
	add("view.toggleStatusBar", "View", "Toggle Status Bar", func(a *App) {
		a.cfg.Appearance.StatusBarVisible = !a.cfg.Appearance.StatusBarVisible
	})
	add("view.toggleTabBar", "View", "Toggle Tab Bar", func(a *App) {
		a.cfg.Appearance.TabBarVisible = !a.cfg.Appearance.TabBarVisible
	})
	add("view.zen", "View", "Toggle Distraction-Free Mode", func(a *App) { a.toggleZen() })
	add("view.scrollUp", "View", "Scroll Up", withView(func(a *App, v *editor.View) { v.ScrollBy(-1) }))
	add("view.scrollDown", "View", "Scroll Down", withView(func(a *App, v *editor.View) { v.ScrollBy(1) }))
	r.get("view.scrollUp").Hidden = true
	r.get("view.scrollDown").Hidden = true
	add("view.changeTheme", "View", "Change Theme…", func(a *App) { a.themePicker() })

	// --- document settings ---
	add("editor.setLanguage", "Editor", "Change Language Mode…", func(a *App) { a.languagePicker() })
	add("editor.indentation", "Editor", "Change Indentation…", func(a *App) { a.indentationPicker() })
	add("editor.toggleLineEnding", "Editor", "Toggle Line Endings (LF/CRLF)", func(a *App) {
		t := a.activeTab()
		if t == nil {
			return
		}
		d := t.ds.doc
		if d.LineEnding == "\r\n" {
			d.LineEnding = "\n"
		} else {
			d.LineEnding = "\r\n"
		}
		d.MarkDirty()
		a.infof("Line endings: %s (save to apply)", lineEndingName(d.LineEnding))
	})

	// --- configuration ---
	add("config.open", "Preferences", "Open Settings (config.toml)", func(a *App) {
		a.openConfigFile("config.toml", config.Template)
	})
	add("config.openKeybindings", "Preferences", "Open Keybindings (keybindings.toml)", func(a *App) {
		a.openConfigFile("keybindings.toml", config.KeybindingsTemplate)
	})
	add("config.reload", "Preferences", "Reload Settings", func(a *App) { a.reloadConfig() })

	// --- explorer ---
	add("explorer.open", "Explorer", "Open Selected", func(a *App) { a.explorerOpen() })
	add("explorer.expand", "Explorer", "Expand", func(a *App) { a.explorerExpand() })
	add("explorer.collapse", "Explorer", "Collapse", func(a *App) { a.explorerCollapse() })
	add("explorer.collapseAll", "Explorer", "Collapse All", func(a *App) {
		a.tree.CollapseAll()
		a.explorer.sel = 0
	})
	add("explorer.up", "Explorer", "Up", func(a *App) { a.explorerMove(-1) })
	add("explorer.down", "Explorer", "Down", func(a *App) { a.explorerMove(1) })
	add("explorer.pageUp", "Explorer", "Page Up", func(a *App) { a.explorerMove(-max(1, a.explorer.listH-1)) })
	add("explorer.pageDown", "Explorer", "Page Down", func(a *App) { a.explorerMove(max(1, a.explorer.listH-1)) })
	add("explorer.first", "Explorer", "First", func(a *App) { a.explorerMove(-1 << 30) })
	add("explorer.last", "Explorer", "Last", func(a *App) { a.explorerMove(1 << 30) })
	add("explorer.newFile", "Explorer", "New File…", func(a *App) { a.explorerNewFile(false) })
	add("explorer.newFolder", "Explorer", "New Folder…", func(a *App) { a.explorerNewFile(true) })
	add("explorer.undo", "Explorer", "Undo File Operation", func(a *App) { a.undoFileOp() })
	add("explorer.redo", "Explorer", "Redo File Operation", func(a *App) { a.redoFileOp() })
	add("explorer.cut", "Explorer", "Cut File", func(a *App) { a.explorerCopyFiles(true) })
	add("explorer.copy", "Explorer", "Copy File", func(a *App) { a.explorerCopyFiles(false) })
	add("explorer.paste", "Explorer", "Paste File", func(a *App) { a.explorerPasteFiles() })
	add("explorer.rename", "Explorer", "Rename…", func(a *App) { a.explorerRename() })
	add("explorer.delete", "Explorer", "Delete…", func(a *App) { a.explorerDelete() })
	add("explorer.refresh", "Explorer", "Refresh", func(a *App) { a.explorerRefresh() })
	add("explorer.toggleHidden", "Explorer", "Toggle Hidden Files", func(a *App) { a.explorerToggleHidden() })
	add("explorer.selectUp", "Explorer", "Extend Selection Up", func(a *App) { a.explorerExtendTo(a.explorer.sel - 1) })
	add("explorer.selectDown", "Explorer", "Extend Selection Down", func(a *App) { a.explorerExtendTo(a.explorer.sel + 1) })
	add("explorer.selectPageUp", "Explorer", "Extend Selection Page Up", func(a *App) {
		a.explorerExtendTo(a.explorer.sel - max(1, a.explorer.listH-1))
	})
	add("explorer.selectPageDown", "Explorer", "Extend Selection Page Down", func(a *App) {
		a.explorerExtendTo(a.explorer.sel + max(1, a.explorer.listH-1))
	})
	add("explorer.selectFirst", "Explorer", "Extend Selection to First", func(a *App) { a.explorerExtendTo(0) })
	add("explorer.selectLast", "Explorer", "Extend Selection to Last", func(a *App) { a.explorerExtendTo(1 << 30) })
	add("explorer.selectAll", "Explorer", "Select All Items", func(a *App) { a.explorerSelectAll() })
	add("explorer.toggleSelection", "Explorer", "Toggle Item Selection", func(a *App) { a.explorerMarkAndNext() })
	add("explorer.focusEditor", "Explorer", "Focus Editor", func(a *App) {
		if a.multiActive() {
			a.clearMulti()
			a.setStatus(statusInfo, "")
			return
		}
		if a.activeView() != nil {
			a.focus = focusEditor
		}
	})
	for _, id := range []string{"explorer.up", "explorer.down", "explorer.pageUp", "explorer.pageDown",
		"explorer.first", "explorer.last", "explorer.expand", "explorer.collapse", "explorer.open", "explorer.focusEditor",
		"explorer.selectUp", "explorer.selectDown", "explorer.selectPageUp", "explorer.selectPageDown",
		"explorer.selectFirst", "explorer.selectLast"} {
		r.get(id).Hidden = true
	}
	// Explorer actions from the palette operate on the explorer selection, so
	// they need the sidebar visible.
	for _, id := range []string{"explorer.newFile", "explorer.newFolder", "explorer.rename", "explorer.delete"} {
		c := r.get(id)
		inner := c.run
		c.run = func(a *App) {
			if !a.explorer.visible {
				a.toggleExplorer()
			}
			inner(a)
		}
	}
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func lineEndingName(le string) string {
	if le == "\r\n" {
		return "CRLF"
	}
	return "LF"
}

// bracketSkip ignores brackets inside strings and comments when the
// highlighter knows about them.
func (a *App) bracketSkip(v *editor.View) editor.SkipFunc {
	for _, ds := range a.docs {
		if ds.doc == v.Doc && ds.hl.Enabled(ds.doc.Buffer().Size()) {
			hl := ds.hl
			return func(line, col int) bool {
				k := hl.KindAt(line, col)
				return k == syntax.String || k == syntax.Comment
			}
		}
	}
	return nil
}

func (a *App) toggleZen() {
	if !a.zen {
		a.zenSaved = [3]bool{a.explorer.visible, a.cfg.Appearance.StatusBarVisible, a.cfg.Appearance.TabBarVisible}
		a.explorer.visible = false
		a.cfg.Appearance.StatusBarVisible = false
		a.cfg.Appearance.TabBarVisible = false
		a.zen = true
		if a.focus == focusExplorer {
			a.focus = focusEditor
		}
		return
	}
	a.explorer.visible, a.cfg.Appearance.StatusBarVisible, a.cfg.Appearance.TabBarVisible = a.zenSaved[0], a.zenSaved[1], a.zenSaved[2]
	a.zen = false
}

func (a *App) reloadActive() {
	t := a.activeTab()
	if t == nil || t.ds.doc.Path == "" {
		return
	}
	do := func() {
		if err := t.ds.doc.Reload(); err != nil {
			a.errorf("Reload failed: %v", err)
			return
		}
		a.infof("Reloaded %s", a.relPath(t.ds.doc.Path))
	}
	if t.ds.doc.Dirty() {
		a.openDialog(newConfirm("Reload", "Discard unsaved changes and reload from disk? (Undo restores them.)",
			[]string{"Reload", "Cancel"}, 1, func(c int) {
				if c == 0 {
					do()
				}
			}))
		return
	}
	do()
}

func (a *App) openConfigFile(name, template string) {
	p := filepath.Join(a.configDir, name)
	if err := config.EnsureFile(p, template); err != nil {
		a.errorf("%s: %v", name, err)
		return
	}
	if err := a.openFile(p, 0, 0); err != nil {
		a.errorf("%v", err)
		return
	}
	a.infof("Save the file, then run \"Reload Settings\" (%s)", a.keyHint("config.reload"))
}

func (a *App) reloadConfig() {
	var warnings []string
	themeBefore := a.theme
	a.loadConfig(&warnings)
	if a.theme == nil {
		a.setTheme(themeBefore)
	}
	if a.cfg.Editor.MouseEnabled {
		a.screen.EnableMouse()
	} else {
		a.screen.DisableMouse()
	}
	for _, ds := range a.docs {
		ds.hl.MaxBytes = a.cfg.Editor.MaxHighlightBytes
		ds.hlDirty = true
	}
	a.scheduleHighlight()
	expanded := a.tree.ExpandedPaths()
	a.ign = workspace.NewIgnorer(a.root, a.cfg.Files.RespectGitignore)
	a.tree = workspace.NewTree(a.root, a.ign, a.cfg.Files.ShowHidden)
	for _, p := range expanded {
		if n := a.tree.Reveal(p); n != nil {
			a.tree.Expand(n)
		}
	}
	a.afterFileSystemChange(true)
	if len(warnings) > 0 {
		a.setStatus(statusWarn, strings.Join(warnings, "; "))
		return
	}
	a.infof("Settings reloaded")
}
