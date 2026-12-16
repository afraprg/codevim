package app

import (
	"strings"

	"github.com/gdamore/tcell/v2"

	"codevim/internal/buffer"
	"codevim/internal/keymap"
)

// keyEvent is a normalized key press.
type keyEvent struct {
	ev    *tcell.EventKey
	chord keymap.Chord
	r     rune
	text  bool
}

func (k keyEvent) is(s string) bool { return !k.text && k.chord.String() == s }

// dialog is a modal popup.
type dialog interface {
	draw(a *App)
	key(a *App, k keyEvent)
	mouse(a *App, ev *tcell.EventMouse)
	paste(a *App, text string)
}

func (a *App) openDialog(d dialog) {
	a.pendingSeq = nil
	a.dialog = d
}

func (a *App) closeDialog() { a.dialog = nil }

// --- text field ----------------------------------------------------------------

// textField is a single-line input.
type textField struct {
	text   string
	cur    int // byte offset
	scroll int // first visible column
	selAll bool
}

func (f *textField) set(s string) {
	f.text = strings.ReplaceAll(s, "\n", " ")
	f.cur = len(f.text)
	f.selAll = false
}

func (f *textField) insert(s string) {
	s = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(s)
	if f.selAll {
		f.text, f.cur, f.selAll = "", 0, false
	}
	f.text = f.text[:f.cur] + s + f.text[f.cur:]
	f.cur += len(s)
}

// key handles editing keys. It returns handled and whether the text changed.
func (f *textField) key(a *App, k keyEvent) (handled, changed bool) {
	if k.text {
		f.insert(string(k.r))
		return true, true
	}
	wasAll := f.selAll
	f.selAll = false
	switch k.chord.String() {
	case "left":
		if wasAll {
			f.cur = 0
		} else {
			f.cur = buffer.PrevBoundary(f.text, f.cur)
		}
	case "right":
		f.cur = buffer.NextBoundary(f.text, f.cur)
	case "ctrl+left", "alt+left", "alt+b":
		f.cur = buffer.WordLeft(f.text, f.cur)
	case "ctrl+right", "alt+right", "alt+f":
		f.cur = buffer.WordRight(f.text, f.cur)
	case "home", "cmd+left":
		f.cur = 0
	case "end", "cmd+right", "ctrl+e":
		f.cur = len(f.text)
	case "backspace", "shift+backspace":
		if wasAll {
			f.text, f.cur = "", 0
			return true, true
		}
		if f.cur > 0 {
			p := buffer.PrevBoundary(f.text, f.cur)
			f.text = f.text[:p] + f.text[f.cur:]
			f.cur = p
			return true, true
		}
	case "delete":
		if wasAll {
			f.text, f.cur = "", 0
			return true, true
		}
		if f.cur < len(f.text) {
			n := buffer.NextBoundary(f.text, f.cur)
			f.text = f.text[:f.cur] + f.text[n:]
			return true, true
		}
	case "ctrl+backspace", "alt+backspace", "ctrl+w":
		p := buffer.WordLeft(f.text, f.cur)
		f.text = f.text[:p] + f.text[f.cur:]
		f.cur = p
		return true, true
	case "ctrl+u":
		f.text = f.text[f.cur:]
		f.cur = 0
		return true, true
	case "ctrl+k":
		f.text = f.text[:f.cur]
		return true, true
	case "ctrl+a", "cmd+a":
		f.selAll = f.text != ""
		f.cur = len(f.text)
	case "ctrl+v", "cmd+v", "shift+insert":
		text, _ := a.clip.Paste()
		f.insert(text)
		return true, true
	case "ctrl+c", "cmd+c", "ctrl+insert":
		a.clip.Copy(f.text, false)
	default:
		f.selAll = wasAll
		return false, false
	}
	return true, false
}

// draw renders the field and places the cursor when focused.
func (f *textField) draw(a *App, x, y, w int, st tcell.Style, focused bool, placeholder string) {
	a.fill(rect{x, y, w, 1}, st)
	if w <= 0 {
		return
	}
	if f.text == "" && placeholder != "" {
		a.drawText(x, y, w, placeholder, st.Dim(true))
	}
	curCol := textWidth(f.text[:f.cur])
	if curCol < f.scroll {
		f.scroll = curCol
	}
	if curCol-f.scroll >= w {
		f.scroll = curCol - w + 1
	}
	// Draw visible part.
	col := 0
	tst := st
	if f.selAll {
		tst = a.st.layer(st, "editor.selection")
	}
	buffer.ForEachGrapheme(f.text, 0, 0, 1, func(g buffer.Grapheme) bool {
		if g.Col < f.scroll {
			return true
		}
		col = g.Col - f.scroll
		if col+g.Width > w {
			return false
		}
		r := []rune(g.Text)
		if r[0] < 0x20 {
			r = []rune{'?'}
		}
		a.screen.SetContent(x+col, y, r[0], r[1:], tst)
		return true
	})
	if focused {
		a.screen.ShowCursor(x+curCol-f.scroll, y)
		a.screen.SetCursorStyle(tcell.CursorStyleSteadyBar)
	}
}

// --- list dialog ---------------------------------------------------------------

type listItem struct {
	label     string
	positions []int  // highlighted byte offsets in label
	detail    string // dimmed text after the label
	hint      string // right-aligned (e.g. key binding)
	data      any
	role      string // optional style role for the label
}

type toggle struct {
	label string
	key   string // chord that toggles it, e.g. "alt+c"
	on    *bool
}

// listDialog is a filterable list: command palette, file search, pickers,
// project search results.
type listDialog struct {
	title       string
	input       textField
	placeholder string
	items       []listItem
	sel         int
	scroll      int
	status      string
	width       int
	toggles     []toggle
	noInput     bool

	onQuery  func(d *listDialog, q string)
	onAccept func(d *listDialog, it listItem)
	onSelect func(d *listDialog, it listItem)
	onCancel func(d *listDialog)
	onKey    func(d *listDialog, k keyEvent) bool

	// geometry
	box       rect
	listY     int
	listH     int
	toggleHit []rect
}

func (d *listDialog) query() string { return d.input.text }

func (d *listDialog) setItems(items []listItem) {
	d.items = items
	if d.sel >= len(items) {
		d.sel = len(items) - 1
	}
	if d.sel < 0 {
		d.sel = 0
	}
	d.ensureVisible()
}

func (d *listDialog) refresh() {
	if d.onQuery != nil {
		d.sel = 0
		d.scroll = 0
		d.onQuery(d, d.input.text)
	}
}

func (d *listDialog) ensureVisible() {
	if d.listH <= 0 {
		d.listH = 10
	}
	if d.sel < d.scroll {
		d.scroll = d.sel
	}
	if d.sel >= d.scroll+d.listH {
		d.scroll = d.sel - d.listH + 1
	}
	if d.scroll < 0 {
		d.scroll = 0
	}
}

func (d *listDialog) move(delta int) {
	if len(d.items) == 0 {
		return
	}
	d.sel += delta
	if d.sel < 0 {
		d.sel = 0
	}
	if d.sel >= len(d.items) {
		d.sel = len(d.items) - 1
	}
	d.ensureVisible()
	if d.onSelect != nil {
		d.onSelect(d, d.items[d.sel])
	}
}

func (d *listDialog) key(a *App, k keyEvent) {
	if d.onKey != nil && d.onKey(d, k) {
		return
	}
	for _, t := range d.toggles {
		if k.is(t.key) {
			*t.on = !*t.on
			d.refresh()
			return
		}
	}
	switch {
	case k.is("esc"):
		a.closeDialog()
		if d.onCancel != nil {
			d.onCancel(d)
		}
		return
	case k.is("enter"):
		if len(d.items) > 0 && d.onAccept != nil {
			it := d.items[d.sel]
			a.closeDialog()
			d.onAccept(d, it)
		}
		return
	case k.is("up"), k.is("ctrl+p") && d.noInput:
		d.move(-1)
		return
	case k.is("down"), k.is("tab"):
		d.move(1)
		return
	case k.is("shift+tab"):
		d.move(-1)
		return
	case k.is("pgup"):
		d.move(-d.listH)
		return
	case k.is("pgdn"):
		d.move(d.listH)
		return
	case k.is("ctrl+home"):
		d.move(-len(d.items))
		return
	case k.is("ctrl+end"):
		d.move(len(d.items))
		return
	}
	if d.noInput {
		return
	}
	if _, changed := d.input.key(a, k); changed {
		d.refresh()
	}
}

func (d *listDialog) paste(a *App, text string) {
	if d.noInput {
		return
	}
	d.input.insert(text)
	d.refresh()
}

func (d *listDialog) draw(a *App) {
	w, h := a.screen.Size()
	dw := d.width
	if dw == 0 {
		dw = 80
	}
	if dw > w-4 {
		dw = w - 4
	}
	if dw < 20 {
		dw = w
	}
	maxList := h*2/3 - 4
	if maxList < 3 {
		maxList = 3
	}
	listH := len(d.items)
	if listH > maxList {
		listH = maxList
	}
	if listH < 1 {
		listH = 1
	}
	extra := 1 // input row
	if d.noInput {
		extra = 0
	}
	dh := listH + extra + 3 // border*2 + status line
	top := h / 8
	if top+dh > h {
		top = h - dh
	}
	if top < 0 {
		top = 0
	}
	x := (w - dw) / 2
	d.box = rect{x, top, dw, dh}
	bg := a.st.get("dialog")
	a.shadow(d.box)
	a.box(d.box, d.title, a.st.get("dialog.border"), a.st.get("dialog.title"), bg)
	inner := rect{x + 1, top + 1, dw - 2, dh - 2}
	y := inner.y
	if !d.noInput {
		// Toggles on the right of the input.
		tw := 0
		var labels []string
		for _, t := range d.toggles {
			l := " " + t.label + " "
			labels = append(labels, l)
			tw += textWidth(l) + 1
		}
		fieldW := inner.w - tw - 2
		a.drawText(inner.x, y, 2, "› ", a.st.get("dialog.key"))
		d.input.draw(a, inner.x+2, y, fieldW, a.st.get("dialog.input"), true, d.placeholder)
		tx := inner.x + 2 + fieldW + 1
		d.toggleHit = d.toggleHit[:0]
		for i, t := range d.toggles {
			st := a.st.get("dialog.dim")
			if *t.on {
				st = a.st.get("dialog.selected")
			}
			n := a.drawText(tx, y, inner.x+inner.w-tx, labels[i], st)
			d.toggleHit = append(d.toggleHit, rect{tx, y, n, 1})
			tx += n + 1
		}
		y++
	}
	d.listY, d.listH = y, listH
	d.ensureVisible()
	match := a.st.get("dialog.match")
	for i := 0; i < listH; i++ {
		idx := d.scroll + i
		if idx >= len(d.items) {
			break
		}
		it := d.items[idx]
		st := bg
		if it.role != "" {
			st = a.st.layer(bg, it.role)
		}
		if idx == d.sel {
			st = a.st.get("dialog.selected")
			a.fill(rect{inner.x, y + i, inner.w, 1}, st)
			a.screen.SetContent(inner.x, y+i, accentBar, nil, a.accent(st))
		}
		hintW := 0
		if it.hint != "" {
			hintW = textWidth(it.hint) + 2
		}
		avail := inner.w - 1 - hintW
		lx := inner.x + 1
		label := truncate(it.label, avail)
		// Draw label with highlighted match positions.
		pos := map[int]bool{}
		for _, p := range it.positions {
			pos[p] = true
		}
		col := 0
		for bi, r := range label {
			if col >= avail {
				break
			}
			cst := st
			if pos[bi] && label == it.label {
				cst = st.Foreground(fgOf(match)).Bold(true)
			}
			a.screen.SetContent(lx+col, y+i, r, nil, cst)
			col += textWidth(string(r))
		}
		if it.detail != "" && col+2 < avail {
			dst := a.st.layer(st, "dialog.dim")
			if idx == d.sel {
				dst = st.Dim(true)
			}
			a.drawText(lx+col+2, y+i, avail-col-2, truncate(it.detail, avail-col-2), dst)
		}
		if it.hint != "" {
			hst := a.st.layer(st, "dialog.key")
			if idx == d.sel {
				hst = st
			}
			a.drawText(inner.x+inner.w-hintW+1, y+i, hintW-1, it.hint, hst)
		}
	}
	a.scrollThumb(d.box.x+d.box.w-1, y, listH, len(d.items), listH, d.scroll, a.st.get("dialog.border"))
	if len(d.items) == 0 {
		msg := "No matches"
		if d.status != "" {
			msg = ""
		}
		a.drawText(inner.x+1, y, inner.w-1, msg, a.st.get("dialog.dim"))
	}
	// Status line.
	sy := inner.y + inner.h - 1
	status := d.status
	if status == "" && len(d.items) > 0 {
		status = itoa(d.sel+1) + "/" + itoa(len(d.items))
	}
	// A long status keeps its start; it never runs out of the box.
	status = truncate(status, inner.w-2)
	a.drawText(inner.x+inner.w-textWidth(status)-1, sy, inner.w, status, a.st.get("dialog.dim"))
}

func fgOf(st tcell.Style) tcell.Color {
	fg, _, _ := st.Decompose()
	return fg
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func (d *listDialog) mouse(a *App, ev *tcell.EventMouse) {
	x, y := ev.Position()
	btn := ev.Buttons()
	switch {
	case btn&tcell.WheelUp != 0:
		d.move(-3)
		return
	case btn&tcell.WheelDown != 0:
		d.move(3)
		return
	case btn&tcell.Button1 == 0:
		return
	}
	if !d.box.contains(x, y) {
		a.closeDialog()
		if d.onCancel != nil {
			d.onCancel(d)
		}
		return
	}
	for i, r := range d.toggleHit {
		if r.contains(x, y) {
			*d.toggles[i].on = !*d.toggles[i].on
			d.refresh()
			return
		}
	}
	if y >= d.listY && y < d.listY+d.listH {
		idx := d.scroll + y - d.listY
		if idx < len(d.items) {
			d.sel = idx
			it := d.items[idx]
			a.closeDialog()
			if d.onAccept != nil {
				d.onAccept(d, it)
			}
		}
	}
}

// --- prompt ----------------------------------------------------------------------

type promptDialog struct {
	title    string
	label    string
	input    textField
	err      string
	onSubmit func(string) error
	box      rect
}

func newPrompt(title, label, initial string, onSubmit func(string) error) *promptDialog {
	p := &promptDialog{title: title, label: label, onSubmit: onSubmit}
	p.input.set(initial)
	// Select the base name (without extension) for quick renames.
	return p
}

func (p *promptDialog) key(a *App, k keyEvent) {
	switch {
	case k.is("esc"):
		a.closeDialog()
		return
	case k.is("enter"):
		if err := p.onSubmit(p.input.text); err != nil {
			p.err = err.Error()
			return
		}
		if a.dialog == p {
			a.closeDialog()
		}
		return
	}
	if _, changed := p.input.key(a, k); changed {
		p.err = ""
	}
}

func (p *promptDialog) paste(a *App, text string) { p.input.insert(text) }

func (p *promptDialog) draw(a *App) {
	w, h := a.screen.Size()
	dw := 64
	if dw > w-4 {
		dw = w - 4
	}
	dh := 5
	if p.err != "" {
		dh = 6
	}
	x, y := (w-dw)/2, h/4
	p.box = rect{x, y, dw, dh}
	bg := a.st.get("dialog")
	a.shadow(p.box)
	a.box(p.box, p.title, a.st.get("dialog.border"), a.st.get("dialog.title"), bg)
	a.drawText(x+2, y+1, dw-4, p.label, bg)
	p.input.draw(a, x+2, y+2, dw-4, a.st.get("dialog.input"), true, "")
	if p.err != "" {
		a.drawText(x+2, y+3, dw-4, truncate(p.err, dw-4), a.st.get("statusbar.error"))
	}
	a.drawText(x+2, y+dh-2, dw-4, "Enter to confirm · Esc to cancel", a.st.get("dialog.dim"))
}

func (p *promptDialog) mouse(a *App, ev *tcell.EventMouse) {
	x, y := ev.Position()
	if ev.Buttons()&tcell.Button1 != 0 && !p.box.contains(x, y) {
		a.closeDialog()
	}
}

// --- confirm ---------------------------------------------------------------------

type confirmDialog struct {
	title    string
	msg      string
	buttons  []string
	sel      int
	onChoice func(int)
	hits     []rect
	box      rect
}

// newConfirm creates a choice dialog. The last button is the cancel choice.
func newConfirm(title, msg string, buttons []string, def int, onChoice func(int)) *confirmDialog {
	return &confirmDialog{title: title, msg: msg, buttons: buttons, sel: def, onChoice: onChoice}
}

func (c *confirmDialog) choose(a *App, i int) {
	a.closeDialog()
	if c.onChoice != nil {
		c.onChoice(i)
	}
}

func (c *confirmDialog) key(a *App, k keyEvent) {
	switch {
	case k.is("esc"):
		c.choose(a, len(c.buttons)-1)
	case k.is("enter"), k.text && k.r == ' ':
		c.choose(a, c.sel)
	case k.is("left"), k.is("shift+tab"):
		c.sel = (c.sel + len(c.buttons) - 1) % len(c.buttons)
	case k.is("right"), k.is("tab"):
		c.sel = (c.sel + 1) % len(c.buttons)
	case k.text:
		for i, b := range c.buttons {
			if strings.EqualFold(string([]rune(b)[0]), string(k.r)) {
				c.choose(a, i)
				return
			}
		}
	}
}

func (c *confirmDialog) paste(*App, string) {}

// dangerous reports whether a button throws something away; it is drawn in
// the danger colour when it has the focus.
func dangerous(label string) bool {
	switch strings.ToLower(label) {
	case "delete", "delete anyway", "discard", "don't save", "overwrite", "replace", "reload":
		return true
	}
	return false
}

func (c *confirmDialog) draw(a *App) {
	w, h := a.screen.Size()
	// Buttons are solid chips, right-aligned, primary action first.
	buttonsW := 0
	for _, b := range c.buttons {
		buttonsW += textWidth(b) + 4 + 1
	}
	buttonsW--
	textW := 56
	lines := wrapText(c.msg, textW)
	// Size the box to its content rather than a fixed width.
	content := max(buttonsW, textWidth(c.title)+4)
	for _, l := range lines {
		content = max(content, textWidth(l))
	}
	dw := max(content+4, 36)
	if dw > w-2 {
		dw = w - 2
	}
	dh := len(lines) + 4
	x, y := (w-dw)/2, h/3
	if y+dh > h {
		y = max(0, h-dh)
	}
	c.box = rect{x, y, dw, dh}
	bg := a.st.get("dialog")
	a.shadow(c.box)
	a.box(c.box, c.title, a.st.get("dialog.border"), a.st.get("dialog.title"), bg)
	for i, l := range lines {
		a.drawText(x+2, y+1+i, dw-4, l, bg)
	}
	by := y + dh - 2
	bx := x + dw - 2 - buttonsW
	if bx < x+2 {
		bx = x + 2
	}
	c.hits = c.hits[:0]
	for i, b := range c.buttons {
		st := a.st.get("dialog.button")
		if i == c.sel {
			st = a.st.get("dialog.buttonFocus")
			if dangerous(b) {
				st = a.st.get("dialog.buttonDanger")
			}
		}
		n := a.drawText(bx, by, x+dw-bx-1, "  "+b+"  ", st)
		// Underline the hotkey letter.
		if n > 2 {
			a.screen.SetContent(bx+2, by, []rune(b)[0], nil, st.Underline(true))
		}
		c.hits = append(c.hits, rect{bx, by, n, 1})
		bx += n + 1
	}
}

func (c *confirmDialog) mouse(a *App, ev *tcell.EventMouse) {
	if ev.Buttons()&tcell.Button1 == 0 {
		return
	}
	x, y := ev.Position()
	for i, r := range c.hits {
		if r.contains(x, y) {
			c.choose(a, i)
			return
		}
	}
}

// wrapText splits s into lines of at most w cells at spaces.
func wrapText(s string, w int) []string {
	var out []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			if line != "" && textWidth(line)+1+textWidth(word) > w {
				out = append(out, line)
				line = word
				continue
			}
			if line != "" {
				line += " "
			}
			line += word
		}
		out = append(out, line)
	}
	return out
}
