package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"codevim/internal/complete"
	"codevim/internal/editor"
	"codevim/internal/search"
)

// Rename refactoring, like GoLand's Shift+F6.
//
// In Go files the type checker finds every occurrence of the name in the
// module and checks the result before anything changes: new compile errors
// and references that would come to mean something else are shown, and the
// rename happens only if the user goes ahead. Other languages rename
// whole-word matches in files of the same language, after the user has
// reviewed them and can exclude any.
//
// Open documents are edited in their buffers (and left unsaved, like any
// edit); other files are rewritten on disk. Undo in any edited document
// undoes the whole rename, in every file.

// refactoring is the last rename, for undo and redo across files.
type refactoring struct {
	desc   string
	docs   []refDoc
	files  []refFile
	undone bool
}

type refDoc struct {
	ds      *docState
	version uint64 // the document's version right after the rename, or its undo
}

type refFile struct {
	path          string
	before, after []byte
}

// renameSymbol asks for a new name for the name at the caret. Without a
// name there it renames the file, as Shift+F6 does in the explorer.
func (a *App) renameSymbol() {
	a.focusEditorForNav()
	tg, ok := a.navTarget()
	if !ok {
		if t := a.activeTab(); t != nil && t.ds.doc.Path != "" {
			a.runCommand("file.rename")
			return
		}
		a.infof("No name at the caret to rename")
		return
	}
	isGo := a.useGoEngine(tg.ds)
	p := newPrompt("Rename", fmt.Sprintf("Rename %s to:", tg.word), tg.word, func(name string) error {
		name = strings.TrimSpace(name)
		if name == tg.word {
			return nil
		}
		if err := validIdent(name); err != nil {
			return err
		}
		if isGo {
			a.renameGo(tg, name)
		} else {
			a.renameText(tg, name)
		}
		return nil
	})
	p.input.selAll = true
	a.openDialog(p)
}

func validIdent(name string) error {
	if name == "" {
		return errors.New("enter a name")
	}
	for i, r := range name {
		if !complete.IsIdentRune(r) && r != '$' || i == 0 && unicode.IsDigit(r) {
			return fmt.Errorf("%q is not a valid name", name)
		}
	}
	return nil
}

func (a *App) renameGo(tg navTarget, name string) {
	ctx, seq := a.navStart()
	a.navBusy(seq, fmt.Sprintf("Renaming %s to %s…", tg.word, name))
	req := a.goRequest(tg)
	eng := a.goEng()
	a.goSafe(func(context.Context) {
		plan, err := eng.Rename(ctx, req, name)
		a.post(func() {
			if !a.navDone(seq) {
				return
			}
			a.setStatus(statusInfo, "")
			if err != nil {
				a.errorf("Cannot rename: %v", err)
				return
			}
			old := plan.Symbol.Name
			if len(plan.Problems) == 0 {
				a.applyRename(old, name, plan.Edits)
				return
			}
			const show = 6
			msg := fmt.Sprintf("Renaming %s to %s would cause %s:\n", old, name, plural(len(plan.Problems), "problem", "problems"))
			for i, p := range plan.Problems {
				if i == show {
					msg += fmt.Sprintf("\n… and %d more", len(plan.Problems)-show)
					break
				}
				msg += "\n• " + p
			}
			a.openDialog(newConfirm("Rename Conflicts", msg, []string{"Rename Anyway", "Cancel"}, 1, func(choice int) {
				if choice == 0 {
					a.applyRename(old, name, plan.Edits)
				}
			}))
		})
	})
}

// renameText finds whole-word matches of the name in files of the same
// language and lets the user review them.
func (a *App) renameText(tg navTarget, name string) {
	ctx, seq := a.navStart()
	a.navBusy(seq, fmt.Sprintf("Finding %s…", tg.word))
	q := search.Query{Pattern: tg.word, WholeWord: true, CaseSensitive: true,
		Exclude: a.cfg.Search.Exclude, RespectGitignore: a.cfg.Files.RespectGitignore}
	a.textSearch(ctx, tg, q, func(locs []complete.Location) {
		if !a.navDone(seq) {
			return
		}
		a.setStatus(statusInfo, "")
		// The open document as it is in the editor, which the search (of
		// the files on disk) may not match.
		var kept []complete.Location
		for _, l := range locs {
			if l.Path != tg.ds.doc.Path {
				kept = append(kept, l)
			}
		}
		for i := 0; i < tg.ds.doc.LineCount(); i++ {
			line := tg.ds.doc.Line(i)
			for _, c := range wordMatches(line, tg.word) {
				kept = append(kept, complete.Location{Path: tg.ds.doc.Path, Line: i, Col: c, Len: len(tg.word), Text: line})
			}
		}
		sortLocations(kept)
		if len(kept) == 0 {
			a.infof("No occurrences of %s found", tg.word)
			return
		}
		a.renamePreview(tg.word, name, kept)
	})
}

// wordMatches returns the byte columns where word occurs as a whole word.
func wordMatches(line, word string) []int {
	var out []int
	for i := 0; ; {
		j := strings.Index(line[i:], word)
		if j < 0 {
			return out
		}
		s, e := i+j, i+j+len(word)
		before, _ := utf8.DecodeLastRuneInString(line[:s])
		after, _ := utf8.DecodeRuneInString(line[e:])
		if (s == 0 || !complete.IsIdentRune(before)) && (e == len(line) || !complete.IsIdentRune(after)) {
			out = append(out, s)
		}
		i = e
	}
}

type renameItem struct {
	loc complete.Location
	on  bool
}

// renamePreview lists the matches with a check box each; Space excludes
// or includes one, Enter renames the included ones.
func (a *App) renamePreview(old, name string, locs []complete.Location) {
	items := make([]*renameItem, len(locs))
	for i, l := range locs {
		items[i] = &renameItem{loc: l, on: true}
	}
	d := &listDialog{title: fmt.Sprintf("Rename %s to %s · text matches", old, name), width: 110, noInput: true}
	render := func() {
		list := make([]listItem, 0, len(items))
		on, files := 0, map[string]bool{}
		for _, it := range items {
			raw := strings.ReplaceAll(it.loc.Text, "\t", " ")
			text := strings.TrimLeft(raw, " ")
			trim := len(raw) - len(text)
			box := "[x] "
			if !it.on {
				box = "[ ] "
			} else {
				on++
				files[it.loc.Path] = true
			}
			var pos []int
			for i := it.loc.Col - trim; i < it.loc.Col-trim+it.loc.Len && i < len(text); i++ {
				if i >= 0 && it.on {
					pos = append(pos, len(box)+i)
				}
			}
			list = append(list, listItem{label: box + text, positions: pos,
				hint: fmt.Sprintf("%s:%d:%d", a.relPath(it.loc.Path), it.loc.Line+1, it.loc.Col+1), data: it})
		}
		sel := d.sel
		d.setItems(list)
		d.sel = min(sel, max(0, len(list)-1))
		d.ensureVisible()
		d.status = fmt.Sprintf("%d of %d in %s · Space excludes · Enter renames · Esc cancels",
			on, len(items), plural(len(files), "file", "files"))
	}
	d.onKey = func(d *listDialog, k keyEvent) bool {
		if k.is("space") || k.text && k.r == ' ' {
			if len(d.items) > 0 {
				it := d.items[d.sel].data.(*renameItem)
				it.on = !it.on
				render()
				d.move(1)
			}
			return true
		}
		return false
	}
	d.onAccept = func(d *listDialog, _ listItem) {
		var chosen []complete.Location
		for _, it := range items {
			if it.on {
				chosen = append(chosen, it.loc)
			}
		}
		if len(chosen) == 0 {
			a.infof("Nothing renamed")
			return
		}
		a.applyRename(old, name, chosen)
	}
	render()
	a.openDialog(d)
}

// applyRename replaces old with name at every location.
func (a *App) applyRename(old, name string, locs []complete.Location) {
	byFile := map[string][]complete.Location{}
	var paths []string
	for _, l := range locs {
		if byFile[l.Path] == nil {
			paths = append(paths, l.Path)
		}
		byFile[l.Path] = append(byFile[l.Path], l)
	}
	sort.Strings(paths)

	// Check everything first, so that a rename is never half done.
	type diskEdit struct {
		path          string
		before, after []byte
		mode          os.FileMode
	}
	var disk []diskEdit
	var docs []*docState
	for _, p := range paths {
		ls := byFile[p]
		sort.Slice(ls, func(i, j int) bool {
			return ls[i].Line > ls[j].Line || ls[i].Line == ls[j].Line && ls[i].Col > ls[j].Col
		})
		if ds := a.findDoc(p); ds != nil {
			for _, l := range ls {
				if l.Line >= ds.doc.LineCount() || !strings.HasPrefix(ds.doc.Line(l.Line)[min(l.Col, len(ds.doc.Line(l.Line))):], old) {
					a.errorf("Cannot rename: %s changed; try again", a.relPath(p))
					return
				}
			}
			docs = append(docs, ds)
			continue
		}
		fi, err := os.Stat(p)
		if err != nil {
			a.errorf("Cannot rename: %v", err)
			return
		}
		b, err := os.ReadFile(p)
		if err != nil {
			a.errorf("Cannot rename: %v", err)
			return
		}
		text := string(b)
		starts := []int{0}
		for i := 0; i < len(text); i++ {
			if text[i] == '\n' {
				starts = append(starts, i+1)
			}
		}
		out := text
		for _, l := range ls { // from the end, so offsets stay valid
			if l.Line >= len(starts) {
				a.errorf("Cannot rename: %s changed; try again", a.relPath(p))
				return
			}
			o := starts[l.Line] + l.Col
			if o+len(old) > len(out) || out[o:o+len(old)] != old {
				a.errorf("Cannot rename: %s changed; try again", a.relPath(p))
				return
			}
			out = out[:o] + name + out[o+len(old):]
		}
		disk = append(disk, diskEdit{path: p, before: b, after: []byte(out), mode: fi.Mode()})
	}

	ref := &refactoring{desc: fmt.Sprintf("rename of %s to %s", old, name)}
	for _, ds := range docs {
		ls := byFile[ds.doc.Path]
		var before any
		for _, t := range a.tabsOf(ds) {
			before = append([]editor.Cursor(nil), t.view.Cursors...)
			break
		}
		ds.doc.SealUndo()
		ds.doc.Begin(editor.KindOther, before)
		for _, l := range ls {
			ds.doc.Replace(editor.Pos{Line: l.Line, Col: l.Col}, editor.Pos{Line: l.Line, Col: l.Col + len(old)}, name)
		}
		var after any
		for _, t := range a.tabsOf(ds) {
			after = append([]editor.Cursor(nil), t.view.Cursors...)
			break
		}
		ds.doc.End(after)
		ds.doc.SealUndo()
		ref.docs = append(ref.docs, refDoc{ds: ds, version: ds.doc.Version()})
	}
	var failed []string
	for _, e := range disk {
		if err := editor.WriteFileAtomic(e.path, e.after); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", a.relPath(e.path), err))
			continue
		}
		os.Chmod(e.path, e.mode.Perm())
		ref.files = append(ref.files, refFile{path: e.path, before: e.before, after: e.after})
		a.noteSavedForSuggest(e.path)
	}
	a.lastRefactor = ref
	if len(disk) > 0 {
		a.afterFileSystemChange(false)
	}
	if len(failed) > 0 {
		a.errorf("Renamed %s to %s, but could not write %s", old, name, strings.Join(failed, "; "))
		return
	}
	a.infof("Renamed %s to %s: %s in %s · %s undoes it", old, name, plural(len(locs), "occurrence", "occurrences"),
		plural(len(paths), "file", "files"), a.keyHint("edit.undo"))
}

// tabsOf returns the tabs that show ds, the active one first.
func (a *App) tabsOf(ds *docState) []*tab {
	var out []*tab
	if t := a.activeTab(); t != nil && t.ds == ds {
		out = append(out, t)
	}
	for _, p := range a.allPanes() {
		for _, t := range p.tabs {
			if t.ds == ds && (len(out) == 0 || out[0] != t) {
				out = append(out, t)
			}
		}
	}
	return out
}

// undoRefactoring undoes (or redoes) the last rename in every file when ds
// is one of its documents and its last change is the rename. It reports
// whether it did.
func (a *App) undoRefactoring(ds *docState, undo bool) bool {
	r := a.lastRefactor
	if r == nil || r.undone != !undo {
		return false
	}
	mine := false
	for _, d := range r.docs {
		if d.ds == ds && d.ds.doc.Version() == d.version {
			mine = true
		}
	}
	if !mine {
		return false
	}
	var skipped []string
	for i := range r.docs {
		d := &r.docs[i]
		if d.ds.doc.Version() != d.version {
			skipped = append(skipped, a.relPath(d.ds.doc.Path))
			continue
		}
		var snap any
		var ok bool
		if undo {
			snap, ok = d.ds.doc.Undo()
		} else {
			snap, ok = d.ds.doc.Redo()
		}
		if !ok {
			continue
		}
		if cs, isCursors := snap.([]editor.Cursor); isCursors {
			for _, t := range a.tabsOf(d.ds) {
				t.view.SetCursors(cs)
			}
		}
		for _, t := range a.tabsOf(d.ds) {
			t.view.ScrollToCursor()
		}
		d.version = d.ds.doc.Version()
	}
	for _, f := range r.files {
		from, to := f.after, f.before
		if !undo {
			from, to = f.before, f.after
		}
		cur, err := os.ReadFile(f.path)
		if err != nil || string(cur) != string(from) {
			skipped = append(skipped, a.relPath(f.path))
			continue
		}
		if err := editor.WriteFileAtomic(f.path, to); err != nil {
			skipped = append(skipped, a.relPath(f.path))
			continue
		}
		a.noteSavedForSuggest(f.path)
	}
	if len(r.files) > 0 {
		a.afterFileSystemChange(false)
	}
	r.undone = undo
	verb := "Undid"
	if !undo {
		verb = "Redid"
	}
	if len(skipped) > 0 {
		a.errorf("%s the %s, except in %s, which changed since", verb, r.desc, strings.Join(skipped, ", "))
		return true
	}
	a.infof("%s the %s", verb, r.desc)
	return true
}
