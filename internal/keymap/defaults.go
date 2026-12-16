package keymap

type def struct {
	cmd   string
	linux []string // also used on Windows and other platforms
	mac   []string // nil: same as linux
	ctx   string
}

func both(cmd string, keys ...string) def { return def{cmd: cmd, linux: keys} }

// defaults lists the GoLand-inspired keymap. On macOS, Cmd shortcuts are
// paired with Ctrl twins because most terminals never deliver Cmd.
var defaults = []def{
	// Files, tabs, app.
	{cmd: "file.save", linux: []string{"ctrl+s"}, mac: []string{"cmd+s", "ctrl+s"}},
	both("file.saveAll", "ctrl+k s"),
	{cmd: "file.open", linux: []string{"ctrl+o"}, mac: []string{"cmd+o", "ctrl+o"}},
	{cmd: "file.new", linux: []string{"ctrl+n"}, mac: []string{"cmd+n", "ctrl+n"}},
	{cmd: "tab.close", linux: []string{"ctrl+w", "ctrl+f4"}, mac: []string{"cmd+w", "ctrl+w"}},
	{cmd: "app.quit", linux: []string{"ctrl+q"}, mac: []string{"cmd+q", "ctrl+q"}},
	{cmd: "tab.next", linux: []string{"ctrl+tab", "alt+right", "ctrl+pgdn", "ctrl+k right"}, mac: []string{"ctrl+tab", "cmd+shift+]", "ctrl+pgdn", "ctrl+k right"}},
	{cmd: "tab.prev", linux: []string{"ctrl+shift+tab", "alt+left", "ctrl+pgup", "ctrl+k left"}, mac: []string{"ctrl+shift+tab", "cmd+shift+[", "ctrl+pgup", "ctrl+k left"}},
	both("tab.moveLeft", "ctrl+shift+pgup", "ctrl+k ,"),
	both("tab.moveRight", "ctrl+shift+pgdn", "ctrl+k ."),
	{cmd: "nav.recentFiles", linux: []string{"ctrl+e"}, mac: []string{"cmd+e", "ctrl+e"}},

	// Editing.
	{cmd: "edit.undo", linux: []string{"ctrl+z"}, mac: []string{"cmd+z", "ctrl+z"}},
	{cmd: "edit.redo", linux: []string{"ctrl+shift+z", "ctrl+k z"}, mac: []string{"cmd+shift+z", "ctrl+shift+z", "ctrl+k z"}},
	{cmd: "edit.copy", linux: []string{"ctrl+c", "ctrl+insert"}, mac: []string{"cmd+c", "ctrl+c", "ctrl+insert"}},
	{cmd: "edit.cut", linux: []string{"ctrl+x", "shift+delete"}, mac: []string{"cmd+x", "ctrl+x", "shift+delete"}},
	{cmd: "edit.paste", linux: []string{"ctrl+v", "shift+insert"}, mac: []string{"cmd+v", "ctrl+v", "shift+insert"}},
	{cmd: "edit.selectAll", linux: []string{"ctrl+a"}, mac: []string{"cmd+a", "ctrl+a"}},
	{cmd: "edit.duplicate", linux: []string{"ctrl+d"}, mac: []string{"cmd+d", "ctrl+d"}},
	{cmd: "edit.deleteLine", linux: []string{"ctrl+y"}, mac: []string{"cmd+backspace", "ctrl+backspace", "ctrl+y"}},
	{cmd: "edit.toggleComment", linux: []string{"ctrl+/"}, mac: []string{"cmd+/", "ctrl+/"}},
	both("edit.moveLineUp", "alt+shift+up", "ctrl+k up"),
	both("edit.moveLineDown", "alt+shift+down", "ctrl+k down"),
	both("edit.tab", "tab"),
	both("edit.unindent", "shift+tab"),
	{cmd: "edit.selectNextOccurrence", linux: []string{"alt+j"}, mac: []string{"ctrl+g"}},
	{cmd: "edit.unselectOccurrence", linux: []string{"alt+shift+j", "ctrl+k u"}, mac: []string{"ctrl+shift+g", "ctrl+k u"}},
	{cmd: "edit.selectAllOccurrences", linux: []string{"ctrl+alt+shift+j", "ctrl+k j"}, mac: []string{"ctrl+cmd+g", "ctrl+k j"}},
	both("edit.suggest", "ctrl+space", "ctrl+k space"),
	{cmd: "edit.parameterInfo", linux: []string{"alt+p", "ctrl+k i"}, mac: []string{"cmd+p", "alt+p", "ctrl+k i"}},
	both("edit.addCursorAbove", "ctrl+k ["),
	both("edit.addCursorBelow", "ctrl+k ]"),
	both("edit.escape", "esc"),
	both("edit.newline", "enter"),
	both("edit.insertLineBelow", "shift+enter", "ctrl+k n"),
	{cmd: "edit.insertLineAbove", linux: []string{"ctrl+alt+enter", "ctrl+k shift+n"}, mac: []string{"cmd+alt+enter", "ctrl+alt+enter", "ctrl+k shift+n"}},
	both("edit.backspace", "backspace", "shift+backspace"),
	both("edit.delete", "delete"),
	{cmd: "edit.deleteWordLeft", linux: []string{"ctrl+backspace", "alt+backspace"}, mac: []string{"alt+backspace"}},
	{cmd: "edit.deleteWordRight", linux: []string{"ctrl+delete"}, mac: []string{"alt+delete"}},

	// Cursor movement.
	both("cursor.left", "left"),
	both("cursor.right", "right"),
	both("cursor.up", "up"),
	both("cursor.down", "down"),
	both("cursor.leftSelect", "shift+left"),
	both("cursor.rightSelect", "shift+right"),
	both("cursor.upSelect", "shift+up"),
	both("cursor.downSelect", "shift+down"),
	{cmd: "cursor.wordLeft", linux: []string{"ctrl+left", "alt+b"}, mac: []string{"alt+left", "alt+b"}},
	{cmd: "cursor.wordRight", linux: []string{"ctrl+right", "alt+f"}, mac: []string{"alt+right", "alt+f"}},
	{cmd: "cursor.wordLeftSelect", linux: []string{"ctrl+shift+left"}, mac: []string{"alt+shift+left"}},
	{cmd: "cursor.wordRightSelect", linux: []string{"ctrl+shift+right"}, mac: []string{"alt+shift+right"}},
	{cmd: "cursor.lineStart", linux: []string{"home"}, mac: []string{"home", "cmd+left"}},
	{cmd: "cursor.lineEnd", linux: []string{"end"}, mac: []string{"end", "cmd+right"}},
	{cmd: "cursor.lineStartSelect", linux: []string{"shift+home"}, mac: []string{"shift+home", "cmd+shift+left"}},
	{cmd: "cursor.lineEndSelect", linux: []string{"shift+end"}, mac: []string{"shift+end", "cmd+shift+right"}},
	{cmd: "cursor.docStart", linux: []string{"ctrl+home"}, mac: []string{"cmd+up", "ctrl+home"}},
	{cmd: "cursor.docEnd", linux: []string{"ctrl+end"}, mac: []string{"cmd+down", "ctrl+end"}},
	{cmd: "cursor.docStartSelect", linux: []string{"ctrl+shift+home"}, mac: []string{"cmd+shift+up", "ctrl+shift+home"}},
	{cmd: "cursor.docEndSelect", linux: []string{"ctrl+shift+end"}, mac: []string{"cmd+shift+down", "ctrl+shift+end"}},
	both("cursor.pageUp", "pgup"),
	both("cursor.pageDown", "pgdn"),
	both("cursor.pageUpSelect", "shift+pgup"),
	both("cursor.pageDownSelect", "shift+pgdn"),
	{cmd: "view.scrollUp", linux: []string{"ctrl+up"}, mac: []string{}},
	{cmd: "view.scrollDown", linux: []string{"ctrl+down"}, mac: []string{}},
	{cmd: "nav.gotoLine", linux: []string{"ctrl+g"}, mac: []string{"cmd+l", "ctrl+l"}},
	both("nav.matchingBracket", "ctrl+shift+m", "ctrl+k m"),
	{cmd: "nav.declaration", linux: []string{"ctrl+b", "f12", "ctrl+k g"}, mac: []string{"cmd+b", "ctrl+b", "f12", "ctrl+k g"}},
	both("nav.usages", "alt+f7", "shift+f12", "ctrl+k shift+g"),
	both("refactor.rename", "shift+f6", "f2", "ctrl+k shift+r"),
	{cmd: "refactor.extractVariable", linux: []string{"ctrl+alt+v", "ctrl+k shift+v"}, mac: []string{"cmd+alt+v", "ctrl+alt+v", "ctrl+k shift+v"}},
	{cmd: "refactor.safeDelete", linux: []string{"alt+delete", "ctrl+k shift+d"}, mac: []string{"cmd+delete", "ctrl+k shift+d"}},
	{cmd: "refactor.changeSignature", linux: []string{"ctrl+f6", "ctrl+k shift+s"}, mac: []string{"cmd+f6", "ctrl+f6", "ctrl+k shift+s"}},
	{cmd: "refactor.inline", linux: []string{"ctrl+alt+n", "ctrl+k shift+i"}, mac: []string{"cmd+alt+n", "ctrl+alt+n", "ctrl+k shift+i"}},
	{cmd: "refactor.extractMethod", linux: []string{"ctrl+alt+m", "ctrl+k shift+m"}, mac: []string{"cmd+alt+m", "ctrl+alt+m", "ctrl+k shift+m"}},
	{cmd: "nav.back", linux: []string{"ctrl+alt+left", "ctrl+k p"}, mac: []string{"cmd+[", "ctrl+alt+left", "ctrl+k p"}},
	{cmd: "nav.forward", linux: []string{"ctrl+alt+right", "ctrl+k shift+p"}, mac: []string{"cmd+]", "ctrl+alt+right", "ctrl+k shift+p"}},

	// Search.
	{cmd: "find.find", linux: []string{"ctrl+f"}, mac: []string{"cmd+f", "ctrl+f"}},
	{cmd: "find.replace", linux: []string{"ctrl+r"}, mac: []string{"cmd+r", "ctrl+r"}},
	{cmd: "find.next", linux: []string{"f3"}, mac: []string{"cmd+g", "f3"}},
	{cmd: "find.prev", linux: []string{"shift+f3"}, mac: []string{"cmd+shift+g", "shift+f3"}},
	{cmd: "find.inProject", linux: []string{"ctrl+shift+f", "ctrl+k f"}, mac: []string{"cmd+shift+f", "ctrl+shift+f", "ctrl+k f"}},
	{cmd: "nav.searchFiles", linux: []string{"ctrl+shift+n", "ctrl+p"}, mac: []string{"cmd+shift+o", "ctrl+shift+o", "ctrl+p"}},

	// Panels and layout.
	{cmd: "view.commandPalette", linux: []string{"ctrl+shift+a", "f1", "ctrl+k a"}, mac: []string{"cmd+shift+a", "ctrl+shift+a", "f1", "ctrl+k a"}},
	{cmd: "view.toggleExplorer", linux: []string{"alt+1", "ctrl+k e"}, mac: []string{"cmd+1", "alt+1", "ctrl+k e"}},
	both("view.revealInExplorer", "alt+f1", "ctrl+k r"),
	both("view.contextMenu", "shift+f10", "ctrl+k c"),
	both("view.toggleTerminal", "alt+f12", "ctrl+`", "ctrl+k t"),
	both("pane.splitRight", "ctrl+k \\"),
	both("pane.splitDown", "ctrl+k -"),
	both("pane.focusNext", "ctrl+k o"),
	both("pane.close", "ctrl+k x"),
	both("view.toggleWordWrap", "ctrl+k w"),
	both("view.toggleLineNumbers", "ctrl+k l"),
	both("view.zen", "ctrl+k d"),
	both("view.keyboardShortcuts", "ctrl+k h", "ctrl+k ?"),
	{cmd: "config.open", linux: []string{"ctrl+alt+s"}, mac: []string{"cmd+,", "ctrl+alt+s"}},

	// Explorer context.
	{cmd: "explorer.open", linux: []string{"enter", "space"}, ctx: Explorer},
	{cmd: "explorer.expand", linux: []string{"right"}, ctx: Explorer},
	{cmd: "explorer.collapse", linux: []string{"left"}, ctx: Explorer},
	{cmd: "explorer.up", linux: []string{"up"}, ctx: Explorer},
	{cmd: "explorer.down", linux: []string{"down"}, ctx: Explorer},
	{cmd: "explorer.pageUp", linux: []string{"pgup"}, ctx: Explorer},
	{cmd: "explorer.pageDown", linux: []string{"pgdn"}, ctx: Explorer},
	{cmd: "explorer.first", linux: []string{"home"}, ctx: Explorer},
	{cmd: "explorer.last", linux: []string{"end"}, ctx: Explorer},
	{cmd: "explorer.selectUp", linux: []string{"shift+up"}, ctx: Explorer},
	{cmd: "explorer.selectDown", linux: []string{"shift+down"}, ctx: Explorer},
	{cmd: "explorer.selectPageUp", linux: []string{"shift+pgup"}, ctx: Explorer},
	{cmd: "explorer.selectPageDown", linux: []string{"shift+pgdn"}, ctx: Explorer},
	{cmd: "explorer.selectFirst", linux: []string{"shift+home"}, ctx: Explorer},
	{cmd: "explorer.selectLast", linux: []string{"shift+end"}, ctx: Explorer},
	{cmd: "explorer.selectAll", linux: []string{"ctrl+a"}, mac: []string{"cmd+a", "ctrl+a"}, ctx: Explorer},
	{cmd: "explorer.toggleSelection", linux: []string{"insert"}, ctx: Explorer},
	{cmd: "explorer.newFile", linux: []string{"n", "alt+insert"}, ctx: Explorer},
	{cmd: "explorer.newFolder", linux: []string{"shift+n"}, ctx: Explorer},
	{cmd: "explorer.rename", linux: []string{"r", "f2", "shift+f6"}, ctx: Explorer},
	{cmd: "explorer.delete", linux: []string{"delete", "d"}, ctx: Explorer},
	{cmd: "explorer.undo", linux: []string{"ctrl+z"}, mac: []string{"cmd+z", "ctrl+z"}, ctx: Explorer},
	{cmd: "explorer.redo", linux: []string{"ctrl+shift+z", "ctrl+k z"}, mac: []string{"cmd+shift+z", "ctrl+shift+z", "ctrl+k z"}, ctx: Explorer},
	{cmd: "explorer.cut", linux: []string{"ctrl+x", "shift+delete"}, mac: []string{"cmd+x", "ctrl+x", "shift+delete"}, ctx: Explorer},
	{cmd: "explorer.copy", linux: []string{"ctrl+c", "ctrl+insert"}, mac: []string{"cmd+c", "ctrl+c", "ctrl+insert"}, ctx: Explorer},
	{cmd: "explorer.paste", linux: []string{"ctrl+v", "shift+insert"}, mac: []string{"cmd+v", "ctrl+v", "shift+insert"}, ctx: Explorer},
	{cmd: "explorer.refresh", linux: []string{"shift+r", "f5"}, ctx: Explorer},
	{cmd: "explorer.toggleHidden", linux: []string{"."}, ctx: Explorer},
	{cmd: "explorer.collapseAll", linux: []string{"-"}, ctx: Explorer},
	{cmd: "explorer.focusEditor", linux: []string{"esc"}, ctx: Explorer},
}

// Defaults returns the default bindings for an OS ("darwin", "linux", ...).
func Defaults(goos string) []Binding {
	mac := goos == "darwin"
	var out []Binding
	for _, d := range defaults {
		keys := d.linux
		if mac && d.mac != nil {
			keys = d.mac
		}
		for _, k := range keys {
			seq, err := ParseSequence(k)
			if err != nil {
				panic("bad default binding " + k + ": " + err.Error())
			}
			out = append(out, Binding{Seq: seq, Command: d.cmd, Context: d.ctx})
		}
	}
	return out
}
