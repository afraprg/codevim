package app

import (
	"context"
	"fmt"
	"strings"

	"codevim/internal/complete"
	"codevim/internal/editor"
)

// Extract Method, like GoLand's Ctrl+Alt+M: the selected statements or
// expression become a new function (a method when they use the receiver),
// declared after the enclosing one, and the selection becomes a call to it.
// The engine works out the parameters and results (Go's type checker for
// Go, the code's text for other languages); problems are shown before
// anything changes. Without a selection
// the caret's line is extracted.

func (a *App) extractMethod() {
	a.focusEditorForNav()
	t := a.activeTab()
	if t == nil {
		return
	}
	eng := a.refactorerFor(t.ds, "Extract Method")
	if eng == nil {
		return
	}
	v := t.view
	if len(v.Cursors) > 1 {
		a.infof("Extract Method works with one caret")
		return
	}
	s, e := v.Primary().Range()
	if !v.Primary().HasSelection() {
		s = editor.Pos{Line: s.Line}
		e = editor.Pos{Line: s.Line, Col: len(v.Doc.Line(s.Line))}
	}
	buf := v.Doc.Buffer()
	start, end := buf.OffsetOf(s), buf.OffsetOf(e)
	ds := t.ds
	req := a.goRequest(navTarget{ds: ds, view: v, off: start})
	version := ds.doc.Version()

	ctx, seq := a.navStart()
	a.navBusy(seq, "Reading the selection…")
	a.goSafe(func(context.Context) {
		plan, err := eng.Extract(ctx, req, start, end, "")
		a.post(func() {
			if !a.navDone(seq) {
				return
			}
			a.setStatus(statusInfo, "")
			if err != nil {
				a.errorf("Cannot extract: %v", err)
				return
			}
			p := newPrompt("Extract Method", plan.Signature, "extracted", func(name string) error {
				name = strings.TrimSpace(name)
				if err := a.checkName(ds, name, false); err != nil {
					return err
				}
				a.runExtract(eng, ds, v, req, start, end, name, version)
				return nil
			})
			p.input.selAll = true
			a.openDialog(p)
		})
	})
}

// runExtract plans the extraction with its name and applies it, asking
// first when the type checker finds problems.
func (a *App) runExtract(eng refactorer, ds *docState, v *editor.View, req complete.GoRequest, start, end int, name string, version uint64) {
	ctx, seq := a.navStart()
	a.navBusy(seq, fmt.Sprintf("Extracting %s…", name))
	a.goSafe(func(context.Context) {
		plan, err := eng.Extract(ctx, req, start, end, name)
		a.post(func() {
			if !a.navDone(seq) {
				return
			}
			a.setStatus(statusInfo, "")
			switch {
			case err != nil:
				a.errorf("Cannot extract: %v", err)
			case ds.doc.Version() != version:
				a.errorf("Cannot extract: the file changed; try again")
			case len(plan.Problems) > 0:
				const show = 6
				msg := "The extracted code would not compile as it is:\n"
				for i, p := range plan.Problems {
					if i == show {
						msg += fmt.Sprintf("\n… and %d more", len(plan.Problems)-show)
						break
					}
					msg += "\n• " + p
				}
				a.openDialog(newConfirm("Extract Method", msg, []string{"Extract Anyway", "Cancel"}, 1, func(choice int) {
					if choice == 0 && ds.doc.Version() == version {
						a.applyExtract(ds, v, plan, name)
					}
				}))
			default:
				a.applyExtract(ds, v, plan, name)
			}
		})
	})
}

// applyExtract makes the plan's edits as one undo step and puts the caret
// on the call.
func (a *App) applyExtract(ds *docState, v *editor.View, plan complete.ExtractPlan, name string) {
	a.applyEdits(ds, v, plan.Edits, plan.CallAt)
	a.infof("Extracted %s · %s undoes it", name, a.keyHint("edit.undo"))
}

// applyEdits makes edits (offsets in the document's text, in order) as one
// undo step and puts the caret at caretAt, an offset in the edited text.
func (a *App) applyEdits(ds *docState, v *editor.View, edits []complete.TextEdit, caretAt int) {
	doc := ds.doc
	buf := doc.Buffer()
	doc.SealUndo()
	doc.Begin(editor.KindOther, append([]editor.Cursor(nil), v.Cursors...))
	for i := len(edits) - 1; i >= 0; i-- {
		ed := edits[i]
		doc.Replace(buf.PosOf(ed.Start), buf.PosOf(ed.End), ed.New)
	}
	caret := buf.PosOf(caretAt)
	v.SetCursor(caret)
	doc.End(append([]editor.Cursor(nil), v.Cursors...))
	doc.SealUndo()
	v.CenterOn(caret)
}
