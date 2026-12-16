package app

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"codevim/internal/complete"
	"codevim/internal/editor"
)

// Inline, like GoLand's Ctrl+Alt+N: the local variable, constant, function
// or method at the caret is replaced by its value or body where it is used.
// On a use, the user chooses between every use (removing the declaration)
// and only that one. Go files are type-checked; other languages are read
// from their text.

func (a *App) inlineSymbol() {
	a.focusEditorForNav()
	t := a.activeTab()
	if t == nil {
		return
	}
	eng := a.refactorerFor(t.ds, "Inline")
	if eng == nil {
		return
	}
	v, ds := t.view, t.ds
	if len(v.Cursors) > 1 {
		a.infof("Inline works with one caret")
		return
	}
	off := v.Doc.Buffer().OffsetOf(v.Primary().Pos)
	req := a.goRequest(navTarget{ds: ds, view: v, off: off})
	version := ds.doc.Version()
	ctx, seq := a.navStart()
	a.navBusy(seq, "Reading the code…")
	a.goSafe(func(context.Context) {
		plan, err := eng.Inline(ctx, req, complete.InlinePreview)
		a.post(func() {
			if !a.navDone(seq) {
				return
			}
			a.setStatus(statusInfo, "")
			switch {
			case err != nil:
				a.errorf("Cannot inline: %v", err)
			case ds.doc.Version() == version:
				a.askInline(eng, ds, v, req, plan, version)
			}
		})
	})
}

// askInline asks what to inline: every use, or the one at the caret.
func (a *App) askInline(eng refactorer, ds *docState, v *editor.View, req complete.GoRequest, plan complete.InlinePlan, version uint64) {
	one, many := "usage", "usages"
	if plan.Kind == "function" || plan.Kind == "method" {
		one, many = "call", "calls"
	}
	uses := plural(plan.Uses, one, many)
	title := "Inline " + strings.ToUpper(plan.Kind[:1]) + plan.Kind[1:]
	what := plan.Kind + " " + plan.Name
	var msg string
	all := "Inline All and Remove"
	if plan.Keeps == "" {
		msg = fmt.Sprintf("Inline %s into its %s and remove it?", what, uses)
	} else {
		msg = fmt.Sprintf("Inline %s into %s? It stays declared: %s.", what, uses, plan.Keeps)
		all = "Inline All"
	}
	if !plan.AtUse || plan.Uses < 2 {
		buttons := []string{"Inline", "Cancel"}
		a.openDialog(newConfirm(title, msg, buttons, 0, func(choice int) {
			if choice == 0 {
				a.runInline(eng, ds, v, req, plan, complete.InlineAll, version)
			}
		}))
		return
	}
	buttons := []string{all, "This " + strings.ToUpper(one[:1]) + one[1:] + " Only", "Cancel"}
	a.openDialog(newConfirm(title, msg, buttons, 0, func(choice int) {
		switch choice {
		case 0:
			a.runInline(eng, ds, v, req, plan, complete.InlineAll, version)
		case 1:
			a.runInline(eng, ds, v, req, plan, complete.InlineThis, version)
		}
	}))
}

func (a *App) runInline(eng refactorer, ds *docState, v *editor.View, req complete.GoRequest, preview complete.InlinePlan, scope complete.InlineScope, version uint64) {
	ctx, seq := a.navStart()
	a.navBusy(seq, fmt.Sprintf("Inlining %s…", preview.Name))
	a.goSafe(func(context.Context) {
		plan, err := eng.Inline(ctx, req, scope)
		a.post(func() {
			if !a.navDone(seq) {
				return
			}
			a.setStatus(statusInfo, "")
			switch {
			case err != nil:
				a.errorf("Cannot inline: %v", err)
			case ds.doc.Version() != version:
				a.errorf("Cannot inline: the file changed; try again")
			case len(plan.Problems) > 0:
				const show = 6
				msg := fmt.Sprintf("Inlining %s would cause %s:\n", plan.Name, plural(len(plan.Problems), "problem", "problems"))
				for i, p := range plan.Problems {
					if i == show {
						msg += fmt.Sprintf("\n… and %d more", len(plan.Problems)-show)
						break
					}
					msg += "\n• " + p
				}
				a.openDialog(newConfirm("Inline", msg, []string{"Inline Anyway", "Cancel"}, 1, func(choice int) {
					if choice == 0 && ds.doc.Version() == version {
						a.applyInline(ds, v, plan)
					}
				}))
			default:
				a.applyInline(ds, v, plan)
			}
		})
	})
}

func (a *App) applyInline(ds *docState, v *editor.View, plan complete.InlinePlan) {
	files, err := a.applyFileEdits("inlining of "+plan.Name, plan.Edits, plan.Bases, func(d *docState) {
		if d == ds && plan.CaretPath == ds.doc.Path {
			caret := ds.doc.Buffer().PosOf(plan.CaretAt)
			v.SetCursor(caret)
		}
	})
	if err != nil {
		a.errorf("Cannot inline: %v", err)
		return
	}
	v.CenterOn(v.Primary().Pos)
	in := ""
	if files > 1 {
		in = " in " + plural(files, "file", "files")
	}
	a.infof("Inlined %s%s · %s undoes it", plan.Name, in, a.keyHint("edit.undo"))
}

// applyFileEdits makes edits (byte offsets of the text whose hash is in
// bases) to files: open documents as one undo step each, the others on
// disk; a Ctrl+Z in one of the documents undoes it all. It changes nothing
// when any file changed since. caret, if set, runs inside each document's
// undo step, to place its caret.
func (a *App) applyFileEdits(desc string, edits map[string][]complete.TextEdit, bases map[string]uint64, caret func(*docState)) (int, error) {
	var paths []string
	for p := range edits {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	type diskEdit struct {
		path          string
		before, after []byte
		mode          os.FileMode
	}
	var disk []diskEdit
	var docs []*docState
	for _, p := range paths {
		if ds := a.findDoc(p); ds != nil {
			if complete.TextHash(ds.doc.Text()) != bases[p] {
				return 0, fmt.Errorf("%s changed; try again", a.relPath(p))
			}
			docs = append(docs, ds)
			continue
		}
		fi, err := os.Stat(p)
		if err != nil {
			return 0, err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return 0, err
		}
		text := string(b)
		if complete.TextHash(text) != bases[p] {
			return 0, fmt.Errorf("%s changed; try again", a.relPath(p))
		}
		eds := edits[p]
		for i := len(eds) - 1; i >= 0; i-- {
			e := eds[i]
			text = text[:e.Start] + e.New + text[e.End:]
		}
		disk = append(disk, diskEdit{path: p, before: b, after: []byte(text), mode: fi.Mode()})
	}

	ref := &refactoring{desc: desc}
	for _, ds := range docs {
		var before any
		for _, t := range a.tabsOf(ds) {
			before = append([]editor.Cursor(nil), t.view.Cursors...)
			break
		}
		buf := ds.doc.Buffer()
		ds.doc.SealUndo()
		ds.doc.Begin(editor.KindOther, before)
		eds := edits[ds.doc.Path]
		for i := len(eds) - 1; i >= 0; i-- {
			e := eds[i]
			ds.doc.Replace(buf.PosOf(e.Start), buf.PosOf(e.End), e.New)
		}
		if caret != nil {
			caret(ds)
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
		return len(paths), fmt.Errorf("could not write %s", strings.Join(failed, "; "))
	}
	return len(paths), nil
}
