package app

import (
	"context"
	"fmt"
	"strings"

	"codevim/internal/complete"
	"codevim/internal/editor"
)

// Extract Variable, like GoLand's Ctrl+Alt+V: the selected expression (or
// one chosen from those around the caret) gets a variable declared before
// its statement, used in its place, and in place of identical occurrences
// further on when the user asks and it is safe. Go files are type-checked;
// other languages are read from their text.

func (a *App) extractVariable() {
	a.focusEditorForNav()
	t := a.activeTab()
	if t == nil {
		return
	}
	eng := a.refactorerFor(t.ds, "Extract Variable")
	if eng == nil {
		return
	}
	v := t.view
	if len(v.Cursors) > 1 {
		a.infof("Extract Variable works with one caret")
		return
	}
	ds := t.ds
	buf := v.Doc.Buffer()
	if v.Primary().HasSelection() {
		s, e := v.Primary().Range()
		a.extractVariableAt(eng, ds, v, buf.OffsetOf(s), buf.OffsetOf(e))
		return
	}

	// No selection: choose among the expressions around the caret.
	caret := v.Primary().Pos
	off := buf.OffsetOf(caret)
	req := a.goRequest(navTarget{ds: ds, view: v, off: off})
	version := ds.doc.Version()
	ctx, seq := a.navStart()
	a.navBusy(seq, "Reading the code…")
	a.goSafe(func(context.Context) {
		choices, err := eng.Expressions(ctx, req, off)
		a.post(func() {
			if !a.navDone(seq) {
				return
			}
			a.setStatus(statusInfo, "")
			switch {
			case err != nil:
				a.errorf("Cannot extract a variable: %v", err)
			case ds.doc.Version() != version:
			case len(choices) == 1:
				a.extractVariableAt(eng, ds, v, choices[0].Start, choices[0].End)
			default:
				a.chooseExpression(eng, ds, v, caret, choices)
			}
		})
	})
}

// chooseExpression lists the expressions around the caret, innermost
// first; the one selected in the list is selected in the editor too.
func (a *App) chooseExpression(eng refactorer, ds *docState, v *editor.View, caret editor.Pos, choices []complete.ExprChoice) {
	buf := v.Doc.Buffer()
	items := make([]listItem, len(choices))
	for i, c := range choices {
		items[i] = listItem{label: c.Text, data: c}
	}
	show := func(c complete.ExprChoice) {
		v.SetSelection(buf.PosOf(c.Start), buf.PosOf(c.End))
		v.ScrollToCursor()
	}
	d := &listDialog{title: "Extract Variable: choose the expression", width: 80, noInput: true,
		status: "↑ ↓ choose · Enter extracts · Esc cancels"}
	d.setItems(items)
	d.onSelect = func(d *listDialog, it listItem) { show(it.data.(complete.ExprChoice)) }
	d.onAccept = func(d *listDialog, it listItem) {
		c := it.data.(complete.ExprChoice)
		a.extractVariableAt(eng, ds, v, c.Start, c.End)
	}
	d.onCancel = func(d *listDialog) { v.SetCursor(caret) }
	show(choices[0])
	a.openDialog(d)
}

// extractVariableAt asks whether to replace every occurrence (when there
// are several), then for the name, then extracts.
func (a *App) extractVariableAt(eng refactorer, ds *docState, v *editor.View, start, end int) {
	req := a.goRequest(navTarget{ds: ds, view: v, off: start})
	version := ds.doc.Version()
	expr := strings.Join(strings.Fields(req.Src[start:end]), " ")
	if len(expr) > 40 {
		expr = expr[:37] + "…"
	}
	ctx, seq := a.navStart()
	a.navBusy(seq, "Reading the expression…")
	a.goSafe(func(context.Context) {
		plan, err := eng.ExtractVariable(ctx, req, start, end, "", false)
		a.post(func() {
			if !a.navDone(seq) {
				return
			}
			a.setStatus(statusInfo, "")
			if err != nil {
				a.errorf("Cannot extract a variable: %v", err)
				return
			}
			if ds.doc.Version() != version {
				return
			}
			ask := func(all bool) {
				p := newPrompt("Extract Variable", "Name for "+expr+":", plan.Name, func(name string) error {
					name = strings.TrimSpace(name)
					if err := a.checkName(ds, name, true); err != nil {
						return err
					}
					a.runExtractVariable(eng, ds, v, req, start, end, name, all, version)
					return nil
				})
				p.input.selAll = true
				a.openDialog(p)
			}
			if plan.Occurrences < 2 {
				ask(false)
				return
			}
			msg := fmt.Sprintf("%s occurs %d times here. Replace every occurrence with the variable?", expr, plan.Occurrences)
			a.openDialog(newConfirm("Extract Variable", msg,
				[]string{fmt.Sprintf("All %d Occurrences", plan.Occurrences), "This One Only", "Cancel"}, 0, func(choice int) {
					if choice < 2 {
						ask(choice == 0)
					}
				}))
		})
	})
}

func (a *App) runExtractVariable(eng refactorer, ds *docState, v *editor.View, req complete.GoRequest, start, end int, name string, all bool, version uint64) {
	ctx, seq := a.navStart()
	a.navBusy(seq, fmt.Sprintf("Extracting %s…", name))
	a.goSafe(func(context.Context) {
		plan, err := eng.ExtractVariable(ctx, req, start, end, name, all)
		a.post(func() {
			if !a.navDone(seq) {
				return
			}
			a.setStatus(statusInfo, "")
			apply := func() {
				a.applyEdits(ds, v, plan.Edits, plan.DeclAt)
				a.infof("Extracted %s · %s undoes it", name, a.keyHint("edit.undo"))
			}
			switch {
			case err != nil:
				a.errorf("Cannot extract a variable: %v", err)
			case ds.doc.Version() != version:
				a.errorf("Cannot extract a variable: the file changed; try again")
			case len(plan.Problems) > 0:
				const show = 6
				msg := fmt.Sprintf("Introducing %s would cause %s:\n", name, plural(len(plan.Problems), "problem", "problems"))
				for i, p := range plan.Problems {
					if i == show {
						msg += fmt.Sprintf("\n… and %d more", len(plan.Problems)-show)
						break
					}
					msg += "\n• " + p
				}
				a.openDialog(newConfirm("Extract Variable", msg, []string{"Extract Anyway", "Cancel"}, 1, func(choice int) {
					if choice == 0 && ds.doc.Version() == version {
						apply()
					}
				}))
			default:
				apply()
			}
		})
	})
}
