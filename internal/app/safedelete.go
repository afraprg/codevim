package app

import (
	"context"
	"fmt"
	"strings"

	"codevim/internal/complete"
	"codevim/internal/editor"
)

// Safe Delete, like GoLand's Alt+Delete: the declaration of the function,
// method, type, field, variable, constant or parameter at the caret is
// deleted once nothing uses it; when something does, the usages can be
// viewed first. Go files are type-checked; in other languages the usages
// are the name's matches in code (not strings or comments), and the dialog
// says so.

func (a *App) safeDelete() {
	a.focusEditorForNav()
	t := a.activeTab()
	if t == nil {
		return
	}
	eng := a.refactorerFor(t.ds, "Safe Delete")
	if eng == nil {
		return
	}
	v, ds := t.view, t.ds
	if len(v.Cursors) > 1 {
		a.infof("Safe Delete works with one caret")
		return
	}
	off := v.Doc.Buffer().OffsetOf(v.Primary().Pos)
	req := a.goRequest(navTarget{ds: ds, view: v, off: off})
	version := ds.doc.Version()
	ctx, seq := a.navStart()
	a.navBusy(seq, "Looking for usages…")
	a.goSafe(func(context.Context) {
		plan, err := eng.SafeDelete(ctx, req)
		a.post(func() {
			if !a.navDone(seq) {
				return
			}
			a.setStatus(statusInfo, "")
			switch {
			case err != nil:
				a.errorf("Cannot delete: %v", err)
			case ds.doc.Version() == version:
				a.askSafeDelete(ds, v, plan, version)
			}
		})
	})
}

func (a *App) askSafeDelete(ds *docState, v *editor.View, plan complete.DeletePlan, version uint64) {
	what := plan.Kind + " " + plan.Name
	with := ""
	var methods, other []string
	for _, x := range plan.Also {
		if m, ok := strings.CutPrefix(x, "method "); ok {
			methods = append(methods, m)
		} else {
			other = append(other, x)
		}
	}
	switch len(methods) {
	case 0:
	case 1:
		other = append([]string{"its method " + methods[0]}, other...)
	default:
		other = append([]string{"its methods " + andList(methods)}, other...)
	}
	if len(other) > 0 {
		with = " with " + andList(other)
	}
	problems := func(msg string, max int) string {
		for i, p := range plan.Problems {
			if i == max {
				msg += fmt.Sprintf("\n… and %d more", len(plan.Problems)-max)
				break
			}
			msg += "\n• " + p
		}
		return msg
	}
	apply := func(choice int) {
		if choice == 0 && ds.doc.Version() == version {
			a.applySafeDelete(ds, v, what, plan)
		}
	}
	title := "Safe Delete"
	switch {
	case len(plan.Usages) > 0:
		them := "them"
		if len(plan.Usages) == 1 {
			them = "it"
		}
		// The type check's errors would only repeat the usages.
		places := plural(len(plan.Usages), "place", "places")
		if plan.Approx {
			places += " (found by name, so some may be other things called " + plan.Name + ")"
		}
		msg := fmt.Sprintf("%s is used in %s. Deleting it%s would leave %s without a declaration.",
			upperFirst(what), places, with, them)
		a.openDialog(newConfirm(title, msg, []string{"View Usages", "Delete Anyway", "Cancel"}, 0, func(choice int) {
			switch choice {
			case 0:
				title := "Usages of " + plan.Name
				if plan.Approx {
					title += " (text matches)"
				}
				a.locationsDialog(title, plan.Name, plan.Usages, "usage")
			case 1:
				apply(0)
			}
		}))
	case len(plan.Problems) > 0:
		msg := problems(fmt.Sprintf("Nothing uses %s, but deleting it%s would cause %s:\n", what, with,
			plural(len(plan.Problems), "problem", "problems")), 6)
		a.openDialog(newConfirm(title, msg, []string{"Delete Anyway", "Cancel"}, 1, apply))
	default:
		msg := fmt.Sprintf("Nothing uses %s. Delete it%s?", what, with)
		a.openDialog(newConfirm(title, msg, []string{"Delete", "Cancel"}, 0, apply))
	}
}

func (a *App) applySafeDelete(ds *docState, v *editor.View, what string, plan complete.DeletePlan) {
	files, err := a.applyFileEdits("deletion of "+plan.Name, plan.Edits, plan.Bases, func(d *docState) {
		if d == ds && plan.CaretPath == ds.doc.Path {
			v.SetCursor(ds.doc.Buffer().PosOf(plan.CaretAt))
		}
	})
	if err != nil {
		a.errorf("Cannot delete: %v", err)
		return
	}
	v.CenterOn(v.Primary().Pos)
	in := ""
	if files > 1 {
		in = " in " + plural(files, "file", "files")
	}
	a.infof("Deleted %s%s · %s undoes it", what, in, a.keyHint("edit.undo"))
}

// andList joins words as "a, b and c".
func andList(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
