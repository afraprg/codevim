package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/complete"
	"codevim/internal/editor"
)

// Change Signature, like GoLand's Ctrl+F6: a dialog to rename the function
// or method at the caret and add, remove, reorder, rename or retype its
// parameters and change its results; every call is updated. Go files are
// type-checked; other languages are read from their text (and, when they
// have no types, the dialog has no type column).

func (a *App) changeSignature() {
	a.focusEditorForNav()
	t := a.activeTab()
	if t == nil {
		return
	}
	eng := a.refactorerFor(t.ds, "Change Signature")
	if eng == nil {
		return
	}
	v, ds := t.view, t.ds
	if len(v.Cursors) > 1 {
		a.infof("Change Signature works with one caret")
		return
	}
	off := v.Doc.Buffer().OffsetOf(v.Primary().Pos)
	req := a.goRequest(navTarget{ds: ds, view: v, off: off})
	version := ds.doc.Version()
	ctx, seq := a.navStart()
	a.navBusy(seq, "Reading the signature…")
	a.goSafe(func(context.Context) {
		info, err := eng.FuncSignature(ctx, req)
		a.post(func() {
			if !a.navDone(seq) {
				return
			}
			a.setStatus(statusInfo, "")
			switch {
			case err != nil:
				a.errorf("Cannot change the signature: %v", err)
			case ds.doc.Version() == version:
				d := newSigDialog(info)
				d.onSubmit = func(ch complete.SigChange) { a.runChangeSignature(eng, ds, v, req, d, ch, version) }
				a.openDialog(d)
			}
		})
	})
}

func (a *App) runChangeSignature(eng refactorer, ds *docState, v *editor.View, req complete.GoRequest, d *sigDialog, ch complete.SigChange, version uint64) {
	ctx, seq := a.navStart()
	a.navBusy(seq, "Changing the signature…")
	a.goSafe(func(context.Context) {
		plan, err := eng.ChangeSignature(ctx, req, ch)
		a.post(func() {
			if !a.navDone(seq) {
				return
			}
			a.setStatus(statusInfo, "")
			back := func(msg string) {
				d.err = msg
				a.openDialog(d)
			}
			switch {
			case err != nil:
				back(err.Error())
			case ds.doc.Version() != version:
				a.errorf("Cannot change the signature: the file changed; try again")
			case len(plan.Problems) > 0:
				const show = 6
				msg := fmt.Sprintf("The change would cause %s:\n", plural(len(plan.Problems), "problem", "problems"))
				for i, p := range plan.Problems {
					if i == show {
						msg += fmt.Sprintf("\n… and %d more", len(plan.Problems)-show)
						break
					}
					msg += "\n• " + p
				}
				a.openDialog(newConfirm("Change Signature", msg, []string{"Refactor Anyway", "Back", "Cancel"}, 1, func(choice int) {
					switch {
					case choice == 0 && ds.doc.Version() == version:
						a.applySignature(ds, v, d.info.Name, plan)
					case choice == 1:
						back("")
					}
				}))
			default:
				a.applySignature(ds, v, d.info.Name, plan)
			}
		})
	})
}

func (a *App) applySignature(ds *docState, v *editor.View, name string, plan complete.EditPlan) {
	files, err := a.applyFileEdits("signature change of "+name, plan.Edits, plan.Bases, func(d *docState) {
		if d == ds && plan.CaretPath == ds.doc.Path {
			v.SetCursor(ds.doc.Buffer().PosOf(plan.CaretAt))
		}
	})
	if err != nil {
		a.errorf("Cannot change the signature: %v", err)
		return
	}
	v.CenterOn(v.Primary().Pos)
	a.infof("Changed the signature of %s in %s · %s undoes it", name, plural(files, "file", "files"), a.keyHint("edit.undo"))
}

// --- the dialog --------------------------------------------------------------

type sigRow struct {
	name, typ, def textField
	from           int // the parameter's index before the change; -1 for a new one
}

type sigDialog struct {
	info     complete.SigInfo
	name     textField
	rows     []*sigRow
	results  textField
	focus    int // 0 name, 1 the parameters, 2 results
	row, col int // in the parameters: col 0 name, 1 type, 2 default value
	err      string
	onSubmit func(complete.SigChange)
	box      rect
	hits     []sigHit
}

type sigHit struct {
	r             rect
	focus, row, c int
}

func newSigDialog(info complete.SigInfo) *sigDialog {
	d := &sigDialog{info: info}
	d.name.set(info.Name)
	for _, p := range info.Params {
		r := &sigRow{from: p.From}
		r.name.set(p.Name)
		r.typ.set(p.Type)
		d.rows = append(d.rows, r)
	}
	d.results.set(info.Results)
	return d
}

func (d *sigDialog) change() complete.SigChange {
	ch := complete.SigChange{Name: d.name.text, Results: d.results.text}
	for _, r := range d.rows {
		ch.Params = append(ch.Params, complete.SigParam{Name: r.name.text, Type: r.typ.text, From: r.from, Default: r.def.text})
	}
	return ch
}

// field is the focused text field.
func (d *sigDialog) field() *textField {
	switch d.focus {
	case 0:
		return &d.name
	case 2:
		return &d.results
	}
	if d.row >= len(d.rows) {
		return nil
	}
	r := d.rows[d.row]
	switch d.col {
	case 1:
		return &r.typ
	case 2:
		return &r.def
	}
	return &r.name
}

// stops lists the focusable places in Tab order.
func (d *sigDialog) stops() [][3]int {
	out := [][3]int{{0, 0, 0}}
	for i, r := range d.rows {
		out = append(out, [3]int{1, i, 0})
		if !d.info.Untyped {
			out = append(out, [3]int{1, i, 1})
		}
		if r.from < 0 {
			out = append(out, [3]int{1, i, 2})
		}
	}
	if d.info.Untyped {
		return out
	}
	return append(out, [3]int{2, 0, 0})
}

func (d *sigDialog) tab(step int) {
	st := d.stops()
	cur := 0
	for i, s := range st {
		if s[0] == d.focus && (d.focus != 1 || s[1] == d.row && s[2] == d.col) {
			cur = i
		}
	}
	s := st[(cur+step+len(st))%len(st)]
	d.focus, d.row, d.col = s[0], s[1], s[2]
}

func (d *sigDialog) vertical(step int) {
	switch {
	case d.focus == 0 && step > 0:
		if len(d.rows) > 0 {
			d.focus, d.row, d.col = 1, 0, 0
		} else if !d.info.Untyped {
			d.focus = 2
		}
	case d.focus == 2 && step < 0:
		if len(d.rows) > 0 {
			d.focus, d.row = 1, len(d.rows)-1
		} else {
			d.focus = 0
		}
	case d.focus == 1:
		d.row += step
		switch {
		case d.row < 0:
			d.focus, d.row = 0, 0
		case d.row >= len(d.rows):
			d.row = len(d.rows) - 1
			if !d.info.Untyped {
				d.focus = 2
			}
		}
		if d.focus == 1 && d.col == 2 && d.rows[d.row].from >= 0 {
			d.col = 1
			if d.info.Untyped {
				d.col = 0
			}
		}
	}
}

func (d *sigDialog) key(a *App, k keyEvent) {
	switch {
	case k.is("esc"):
		a.closeDialog()
		return
	case k.is("enter"):
		a.closeDialog()
		d.err = ""
		d.onSubmit(d.change())
		return
	case k.is("tab"):
		d.tab(1)
		return
	case k.is("shift+tab"):
		d.tab(-1)
		return
	case k.is("up"):
		d.vertical(-1)
		return
	case k.is("down"):
		d.vertical(1)
		return
	case k.is("alt+up"), k.is("ctrl+shift+up"):
		if d.focus == 1 && d.row > 0 {
			d.rows[d.row-1], d.rows[d.row] = d.rows[d.row], d.rows[d.row-1]
			d.row--
		}
		return
	case k.is("alt+down"), k.is("ctrl+shift+down"):
		if d.focus == 1 && d.row+1 < len(d.rows) {
			d.rows[d.row+1], d.rows[d.row] = d.rows[d.row], d.rows[d.row+1]
			d.row++
		}
		return
	case k.is("ctrl+n"), k.is("alt+insert"), k.is("insert"):
		at := len(d.rows)
		if d.focus == 1 {
			at = d.row + 1
		}
		r := &sigRow{from: -1}
		d.rows = append(d.rows[:at], append([]*sigRow{r}, d.rows[at:]...)...)
		d.focus, d.row, d.col = 1, at, 0
		d.err = ""
		return
	case k.is("alt+delete"), k.is("ctrl+delete"), k.is("ctrl+d"):
		if d.focus == 1 && d.row < len(d.rows) {
			d.rows = append(d.rows[:d.row], d.rows[d.row+1:]...)
			if len(d.rows) == 0 {
				d.focus = 0
			} else if d.row >= len(d.rows) {
				d.row = len(d.rows) - 1
			}
			if d.focus == 1 && d.col == 2 && d.rows[d.row].from >= 0 {
				d.col = 1
			}
			d.err = ""
		}
		return
	}
	if f := d.field(); f != nil {
		if _, changed := f.key(a, k); changed {
			d.err = ""
		}
	}
}

func (d *sigDialog) paste(a *App, text string) {
	if f := d.field(); f != nil {
		f.insert(text)
	}
}

func (d *sigDialog) mouse(a *App, ev *tcell.EventMouse) {
	if ev.Buttons()&tcell.Button1 == 0 {
		return
	}
	x, y := ev.Position()
	for _, h := range d.hits {
		if h.r.contains(x, y) {
			d.focus, d.row, d.col = h.focus, h.row, h.c
			return
		}
	}
}

func (d *sigDialog) draw(a *App) {
	w, h := a.screen.Size()
	dw := min(88, w-4)
	inner := dw - 4
	rowsH := max(1, len(d.rows))
	typed := !d.info.Untyped
	dh := 11 + rowsH
	if !typed {
		dh -= 2
	}
	if d.err != "" {
		dh++
	}
	x, y := (w-dw)/2, max(0, (h-dh)/3)
	d.box = rect{x, y, dw, dh}
	bg := a.st.get("dialog")
	dim := a.st.get("dialog.dim")
	input := a.st.get("dialog.input")
	a.shadow(d.box)
	title := "Change Signature"
	if d.info.Kind == "method" {
		title += " of a Method"
	}
	a.box(d.box, title, a.st.get("dialog.border"), a.st.get("dialog.title"), bg)
	d.hits = d.hits[:0]
	field := func(f *textField, fx, fy, fw int, focused bool, ph string, hit sigHit) {
		st := input
		if focused {
			st = a.st.get("dialog.selected")
		}
		f.draw(a, fx, fy, fw, st, focused, ph)
		hit.r = rect{fx, fy, fw, 1}
		d.hits = append(d.hits, hit)
	}

	cy := y + 1
	labelW := 9
	a.drawText(x+2, cy, labelW, "Name", bg)
	field(&d.name, x+2+labelW, cy, inner-labelW, d.focus == 0, "", sigHit{focus: 0})
	cy += 2

	// The parameters.
	nameW := max(10, inner*3/10)
	typeW := max(10, inner*4/10)
	if !typed {
		nameW, typeW = max(10, inner/2), -1
	}
	defX := x + 2 + 2 + nameW + 1 + typeW + 1
	defW := x + 2 + inner - defX
	cx := x + 2
	a.drawText(cx, cy, inner, "Parameters", a.st.get("dialog.title"))
	cy++
	a.drawText(cx+2, cy, nameW, "Name", dim)
	if typed {
		a.drawText(cx+2+nameW+1, cy, typeW, "Type", dim)
	}
	a.drawText(defX, cy, defW, "Default value", dim)
	cy++
	if len(d.rows) == 0 {
		a.drawText(cx+2, cy, inner-2, "No parameters · Ctrl+N adds one", dim)
		cy++
	}
	for i, r := range d.rows {
		sel := d.focus == 1 && d.row == i
		if sel {
			a.drawText(cx, cy, 1, "▎", a.st.get("dialog.key"))
		}
		field(&r.name, cx+2, cy, nameW, sel && d.col == 0, "name", sigHit{focus: 1, row: i, c: 0})
		if typed {
			field(&r.typ, cx+2+nameW+1, cy, typeW, sel && d.col == 1, "type", sigHit{focus: 1, row: i, c: 1})
		}
		if r.from < 0 {
			field(&r.def, defX, cy, defW, sel && d.col == 2, "for the calls", sigHit{focus: 1, row: i, c: 2})
		} else {
			a.drawText(defX, cy, defW, "—", dim)
		}
		cy++
	}
	cy++
	if typed {
		a.drawText(x+2, cy, labelW, "Results", bg)
		field(&d.results, x+2+labelW, cy, inner-labelW, d.focus == 2, "none", sigHit{focus: 2})
		cy += 2
	}

	// What it will be.
	ch := d.change()
	sig := complete.SigText(d.info.Recv, ch.Name, ch.Params, strings.TrimSpace(ch.Results))
	if d.info.Format != nil {
		sig = d.info.Format(ch.Name, ch.Params, strings.TrimSpace(ch.Results))
	}
	a.drawText(x+2, cy, inner, truncate(sig, inner), a.st.get("dialog.key"))
	cy++
	if d.err != "" {
		a.drawText(x+2, cy, inner, truncate(d.err, inner), a.st.get("statusbar.error"))
		cy++
	}
	calls := plural(d.info.Calls, "call", "calls")
	a.drawText(x+2, cy, inner, truncate(fmt.Sprintf("%s to update · Alt+↑↓ move · Ctrl+N add · Ctrl+D remove · Enter refactor", calls), inner), dim)
}
