package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"codevim/internal/buffer"
	"codevim/internal/keymap"
	"codevim/internal/search"
	"codevim/internal/syntax"
	"codevim/internal/theme"
)

const pickerLimit = 300

// splitLineSuffix splits "name:12:3" into ("name", 12, 3).
func splitLineSuffix(q string) (string, int, int) {
	line, col := 0, 0
	for i := 0; i < 2; i++ {
		j := strings.LastIndexByte(q, ':')
		if j < 0 {
			break
		}
		n, err := strconv.Atoi(q[j+1:])
		if err != nil || n <= 0 {
			break
		}
		col, line = line, n
		q = q[:j]
	}
	return q, line, col
}

// --- command palette ------------------------------------------------------------

func (a *App) commandPalette() {
	cmds := a.cmds.all()
	var visible []*command
	var labels []string
	for _, c := range cmds {
		if c.Hidden {
			continue
		}
		visible = append(visible, c)
		labels = append(labels, c.Category+": "+c.Title)
	}
	d := &listDialog{title: "Command Palette", placeholder: "Type a command name", width: 76}
	d.onQuery = func(d *listDialog, q string) {
		ms := search.Rank(q, labels, pickerLimit, nil)
		items := make([]listItem, 0, len(ms))
		for _, m := range ms {
			c := visible[m.Index]
			items = append(items, listItem{label: labels[m.Index], positions: m.Positions, hint: a.keyLabel(c.ID), data: c.ID})
		}
		d.setItems(items)
		d.status = fmt.Sprintf("%d commands", len(items))
	}
	d.onAccept = func(d *listDialog, it listItem) { a.runCommand(it.data.(string)) }
	d.refresh()
	a.openDialog(d)
}

// --- file search ------------------------------------------------------------------

func (a *App) fileSearch() {
	d := &listDialog{title: "Search Files", placeholder: "File name (append :line[:col] to jump)", width: 90}
	d.onQuery = func(d *listDialog, q string) {
		if !a.filesLoaded {
			d.status = "Indexing project files…"
			d.setItems(nil)
			return
		}
		pattern, _, _ := splitLineSuffix(strings.TrimSpace(q))
		pattern = strings.ReplaceAll(pattern, " ", "")
		files := a.files
		boost := func(i int) int {
			if r := a.recent.Rank(filepath.Join(a.root, files[i])); r >= 0 {
				return 60 - min(r, 50)
			}
			return 0
		}
		ms := search.Rank(pattern, files, pickerLimit, boost)
		items := make([]listItem, 0, len(ms))
		for _, m := range ms {
			rel := files[m.Index]
			it := listItem{label: rel, positions: m.Positions, data: rel}
			abs := filepath.Join(a.root, rel)
			if ds := a.findDoc(abs); ds != nil && ds.doc.Dirty() {
				it.hint = "modified"
			} else if a.recent.Rank(abs) >= 0 {
				it.hint = "recent"
			}
			items = append(items, it)
		}
		d.setItems(items)
		d.status = fmt.Sprintf("%d of %d files", len(items), len(files))
		if len(items) == pickerLimit {
			d.status = fmt.Sprintf("first %d of %d files", pickerLimit, len(files))
		}
	}
	d.onAccept = func(d *listDialog, it listItem) {
		_, line, col := splitLineSuffix(strings.TrimSpace(d.query()))
		if err := a.openFile(filepath.Join(a.root, it.data.(string)), line, col); err != nil {
			a.errorf("%v", err)
		}
	}
	d.refresh()
	a.openDialog(d)
	a.onFilesListed = func() {
		if a.dialog == d {
			d.refresh()
		}
	}
	if a.filesLoaded {
		a.refreshFiles() // for files added outside CodeVim since the last listing
	} else {
		a.loadFiles(nil)
	}
}

func (a *App) recentFiles() {
	d := &listDialog{title: "Recent Files", placeholder: "Filter recent files", width: 90}
	d.onQuery = func(d *listDialog, q string) {
		var paths, labels []string
		for _, p := range a.recent.Files {
			if !fileExists(p) {
				continue
			}
			paths = append(paths, p)
			labels = append(labels, a.relPath(p))
		}
		ms := search.Rank(q, labels, pickerLimit, func(i int) int { return 100 - min(i, 100) })
		items := make([]listItem, 0, len(ms))
		for _, m := range ms {
			it := listItem{label: labels[m.Index], positions: m.Positions, data: paths[m.Index]}
			if ds := a.findDoc(paths[m.Index]); ds != nil {
				it.hint = "open"
				if ds.doc.Dirty() {
					it.hint = "modified"
				}
			}
			items = append(items, it)
		}
		d.setItems(items)
		if len(items) == 0 {
			d.status = "No recent files"
		} else {
			d.status = ""
		}
	}
	d.onAccept = func(d *listDialog, it listItem) {
		if err := a.openFile(it.data.(string), 0, 0); err != nil {
			a.errorf("%v", err)
		}
	}
	d.refresh()
	// Pre-select the previous file so Enter switches back like Ctrl+E in GoLand.
	if len(d.items) > 1 {
		if t := a.activeTab(); t != nil && t.ds.doc.Path == d.items[0].data {
			d.sel = 1
		}
	}
	a.openDialog(d)
}

// --- prompts ---------------------------------------------------------------------

func (a *App) gotoLinePrompt() {
	v := a.activeView()
	if v == nil {
		return
	}
	c := v.Primary().Pos
	cur := fmt.Sprintf("%d:%d", c.Line+1, buffer.VisualCol(v.Doc.Line(c.Line), c.Col, v.Doc.TabWidth)+1)
	p := newPrompt("Go to Line:Column", fmt.Sprintf("Line [:column] (1–%d):", v.Doc.LineCount()), cur, func(s string) error {
		s = strings.TrimSpace(s)
		if s == "" {
			return errors.New("enter a line number")
		}
		parts := strings.SplitN(s, ":", 2)
		line, err := strconv.Atoi(strings.TrimSpace(parts[0]))
		if err != nil || line < 1 {
			return errors.New("invalid line number")
		}
		col := 1
		if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
			col, err = strconv.Atoi(strings.TrimSpace(parts[1]))
			if err != nil || col < 1 {
				return errors.New("invalid column")
			}
		}
		if line > v.Doc.LineCount() {
			line = v.Doc.LineCount()
		}
		a.pushNav()
		a.navFwd = a.navFwd[:0]
		a.gotoLineCol(v, line, col)
		v.CenterOn(v.Primary().Pos)
		a.focus = focusEditor
		return nil
	})
	p.input.selAll = true
	a.openDialog(p)
}

func (a *App) openFilePrompt() {
	initial := ""
	if t := a.activeTab(); t != nil && t.ds.doc.Path != "" {
		if rel := a.relDir(filepath.Dir(t.ds.doc.Path)); rel != "" {
			initial = rel + string(filepath.Separator)
		}
	}
	a.openDialog(newPrompt("Open File", "Path (relative to the project, absolute, or ~/…; :line[:col] allowed):", initial, func(s string) error {
		s = strings.TrimSpace(s)
		if s == "" {
			return errors.New("enter a path")
		}
		name, line, col := splitLineSuffix(s)
		if !fileExists(a.absPath(name)) && fileExists(a.absPath(s)) {
			name, line, col = s, 0, 0
		}
		return a.openFile(a.absPath(name), line, col)
	}))
}

// --- pickers ---------------------------------------------------------------------

func (a *App) themePicker() {
	orig := a.theme
	names := make([]string, len(a.themes))
	for i, t := range a.themes {
		names[i] = t.Name
	}
	d := &listDialog{title: "Change Theme", placeholder: "Theme name", width: 50}
	d.onQuery = func(d *listDialog, q string) {
		ms := search.Rank(q, names, 0, nil)
		items := make([]listItem, 0, len(ms))
		for _, m := range ms {
			t := a.themes[m.Index]
			it := listItem{label: t.Name, positions: m.Positions, data: t}
			if t == orig {
				it.hint = "current"
			}
			if t.Dark {
				it.detail = "dark"
			} else {
				it.detail = "light"
			}
			items = append(items, it)
		}
		d.setItems(items)
		for i, it := range items {
			if it.data.(*theme.Theme) == a.theme {
				d.sel = i
				d.ensureVisible()
			}
		}
	}
	d.onSelect = func(d *listDialog, it listItem) { a.setTheme(it.data.(*theme.Theme)) }
	d.onCancel = func(d *listDialog) { a.setTheme(orig) }
	d.onAccept = func(d *listDialog, it listItem) {
		th := it.data.(*theme.Theme)
		a.setTheme(th)
		a.cfg.Appearance.Theme = th.Name
		a.infof("Theme %s (set appearance.theme = %q in config.toml to keep it)", th.Name, th.Name)
	}
	d.refresh()
	a.openDialog(d)
}

func (a *App) languagePicker() {
	t := a.activeTab()
	if t == nil {
		return
	}
	names := append([]string{"Plain Text"}, syntax.Names()...)
	d := &listDialog{title: "Language Mode", placeholder: "Language", width: 50}
	d.onQuery = func(d *listDialog, q string) {
		ms := search.Rank(q, names, pickerLimit, nil)
		items := make([]listItem, 0, len(ms))
		for _, m := range ms {
			it := listItem{label: names[m.Index], positions: m.Positions, data: names[m.Index]}
			if names[m.Index] == t.ds.lang.ID || names[m.Index] == t.ds.lang.Name {
				it.hint = "current"
			}
			items = append(items, it)
		}
		d.setItems(items)
	}
	d.onAccept = func(d *listDialog, it listItem) {
		name := it.data.(string)
		lang := syntax.Plain
		if name != "Plain Text" {
			lang = syntax.ByName(name)
		}
		if lang == nil {
			a.errorf("Unknown language %s", name)
			return
		}
		a.setLanguage(t.ds, lang)
		a.scheduleHighlight()
		a.infof("Language: %s", lang.Name)
	}
	d.refresh()
	a.openDialog(d)
}

func (a *App) indentationPicker() {
	t := a.activeTab()
	if t == nil {
		return
	}
	type opt struct {
		tabs  bool
		width int
	}
	var items []listItem
	for _, w := range []int{2, 4, 8} {
		items = append(items, listItem{label: fmt.Sprintf("Spaces: %d", w), data: opt{false, w}})
	}
	for _, w := range []int{2, 4, 8} {
		items = append(items, listItem{label: fmt.Sprintf("Tabs (width %d)", w), data: opt{true, w}})
	}
	doc := t.ds.doc
	for i := range items {
		o := items[i].data.(opt)
		if o.tabs == doc.UseTabs && o.width == doc.TabWidth {
			items[i].hint = "current"
		}
	}
	d := &listDialog{title: "Indentation", width: 40, noInput: true}
	d.setItems(items)
	for i, it := range items {
		if it.hint != "" {
			d.sel = i
		}
	}
	d.onAccept = func(d *listDialog, it listItem) {
		o := it.data.(opt)
		doc.UseTabs = o.tabs
		doc.TabWidth = o.width
		a.infof("Indentation: %s", indentLabel(doc.UseTabs, doc.TabWidth))
	}
	a.openDialog(d)
}

func indentLabel(tabs bool, w int) string {
	if tabs {
		return fmt.Sprintf("Tabs (%d)", w)
	}
	return fmt.Sprintf("Spaces: %d", w)
}

// --- keyboard shortcuts -----------------------------------------------------------

func (a *App) shortcutsDialog() {
	type row struct {
		cmd, ctx, keys, title string
		conflict              bool
	}
	byCmd := map[string]*row{}
	var rows []*row
	for _, b := range a.keys.Bindings() {
		key := b.Context + "\x00" + b.Command
		r := byCmd[key]
		if r == nil {
			title := b.Command
			if c := a.cmds.get(b.Command); c != nil {
				title = c.Category + ": " + c.Title
			}
			r = &row{cmd: b.Command, ctx: b.Context, title: title}
			byCmd[key] = r
			rows = append(rows, r)
		}
		disp := b.Seq.Display(a.mac)
		if !a.extKeys && !b.Seq.Legacy() {
			disp += "†"
		}
		if r.keys != "" {
			r.keys += ", "
		}
		r.keys += disp
		if a.keys.IsConflicted(b.Context, b.Seq.String()) {
			r.conflict = true
		}
	}
	for _, c := range a.cmds.all() {
		if c.Hidden {
			continue
		}
		if byCmd[keymap.Global+"\x00"+c.ID] == nil && byCmd[keymap.Explorer+"\x00"+c.ID] == nil {
			rows = append(rows, &row{cmd: c.ID, title: c.Category + ": " + c.Title, keys: "—"})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].conflict != rows[j].conflict {
			return rows[i].conflict
		}
		return rows[i].title < rows[j].title
	})
	labels := make([]string, len(rows))
	for i, r := range rows {
		labels[i] = r.title + "  " + r.keys + "  " + r.cmd
	}
	d := &listDialog{title: "Keyboard Shortcuts", placeholder: "Search by action, key (e.g. ctrl+d) or command id", width: 100}
	d.onQuery = func(d *listDialog, q string) {
		ms := search.Rank(q, labels, 0, nil)
		if strings.TrimSpace(q) == "" {
			// Nothing typed: an alphabetical reference, grouped by area.
			ms = ms[:0]
			for i := range rows {
				ms = append(ms, search.Match{Index: i})
			}
		}
		items := make([]listItem, 0, len(ms))
		for _, m := range ms {
			r := rows[m.Index]
			var pos []int
			for _, p := range m.Positions {
				if p < len(r.title) {
					pos = append(pos, p)
				}
			}
			it := listItem{label: r.title, positions: pos, hint: r.keys, data: r.cmd}
			if r.ctx == keymap.Explorer {
				it.detail = "(explorer)"
			}
			if r.conflict {
				it.role = "error"
				it.detail = strings.TrimSpace(it.detail + " conflict")
			}
			items = append(items, it)
		}
		d.setItems(items)
		n := len(a.keys.Conflicts)
		d.status = fmt.Sprintf("%d actions · customize in %s", len(items), tildePath(filepath.Join(a.configDir, "keybindings.toml")))
		if n > 0 {
			d.status = fmt.Sprintf("%d conflict(s): %s — %s", n, a.keys.Conflicts[0].Keys, a.keys.Conflicts[0].Reason)
		} else if !a.extKeys {
			d.status = "† not delivered by this terminal (no extended key reporting); use the other keys"
			if adv := a.kbd.Advice(); adv != "" {
				d.status += " — " + adv
			}
		}
	}
	d.onAccept = func(d *listDialog, it listItem) {
		id := it.data.(string)
		if c := a.cmds.get(id); c != nil && !strings.HasPrefix(id, "explorer.") {
			c.run(a)
		}
	}
	d.refresh()
	a.openDialog(d)
}
