// Package editor implements documents, undo history, views with multiple
// cursors and every text editing operation. It has no terminal dependency.
package editor

import (
	"time"

	"codevim/internal/buffer"
)

// Pos is re-exported for convenience.
type Pos = buffer.Pos

// Change describes one replacement applied to a document.
type Change struct {
	Start   Pos    // where the change starts
	OldEnd  Pos    // end of the removed text, in pre-change coordinates
	NewEnd  Pos    // end of the inserted text, in post-change coordinates
	OldText string // removed text
	NewText string // inserted text
}

// LinesRemoved returns the number of line breaks removed by the change.
func (c Change) LinesRemoved() int { return c.OldEnd.Line - c.Start.Line }

// LinesAdded returns the number of line breaks inserted by the change.
func (c Change) LinesAdded() int { return c.NewEnd.Line - c.Start.Line }

// CommentStyle describes how a language writes comments.
type CommentStyle struct {
	Line       string // e.g. "//"; empty if the language has no line comments
	BlockStart string // e.g. "<!--"
	BlockEnd   string // e.g. "-->"
}

// Document is the shared, persistent part of an open file.
type Document struct {
	buf *buffer.Buffer

	Path       string // absolute path; "" for an untitled document
	Untitled   string // display name for untitled documents
	LineEnding string // "\n" or "\r\n"
	BOM        bool
	Encoding   string
	ModTime    time.Time
	DiskSize   int64

	Language string
	Comment  CommentStyle
	TabWidth int
	UseTabs  bool

	history   history
	version   uint64
	savedID   uint64
	listeners map[int]func(Change)
	nextLID   int
}

// NewDocument creates a document holding text (with "\n" separators).
func NewDocument(text string) *Document {
	return &Document{
		buf:        buffer.New(text),
		LineEnding: "\n",
		Encoding:   "UTF-8",
		TabWidth:   4,
		listeners:  map[int]func(Change){},
	}
}

// Buffer exposes the underlying buffer for read access.
func (d *Document) Buffer() *buffer.Buffer { return d.buf }

// Line returns line i.
func (d *Document) Line(i int) string { return d.buf.Line(i) }

// LineCount returns the number of lines.
func (d *Document) LineCount() int { return d.buf.LineCount() }

// Text returns the full text with "\n" separators.
func (d *Document) Text() string { return d.buf.Text() }

// Version increments on every change, including undo and redo.
func (d *Document) Version() uint64 { return d.version }

// Dirty reports whether the document differs from its saved state.
func (d *Document) Dirty() bool { return d.history.stateID() != d.savedID }

// MarkSaved records the current state as the saved state.
func (d *Document) MarkSaved() { d.savedID = d.history.stateID() }

// MarkDirty forces the modified state (e.g. after an external reload failure).
func (d *Document) MarkDirty() { d.savedID = ^uint64(0) }

// IndentUnit returns the text inserted for one indentation level.
func (d *Document) IndentUnit() string {
	if d.UseTabs {
		return "\t"
	}
	n := d.TabWidth
	if n < 1 {
		n = 4
	}
	return spaces(n)
}

func spaces(n int) string {
	const s = "                                                                "
	if n <= len(s) {
		return s[:n]
	}
	b := make([]byte, n)
	for i := range b {
		b[i] = ' '
	}
	return string(b)
}

// AddListener registers fn to be called after every change. It returns a
// function that removes the listener.
func (d *Document) AddListener(fn func(Change)) func() {
	id := d.nextLID
	d.nextLID++
	d.listeners[id] = fn
	return func() { delete(d.listeners, id) }
}

// Replace replaces [a, b) with text, records it in the history and notifies
// listeners. It returns the applied change.
func (d *Document) Replace(a, b Pos, text string) Change {
	if b.Less(a) {
		a, b = b, a
	}
	c := d.apply(a, b, text)
	if c.OldText == "" && c.NewText == "" {
		return c
	}
	d.history.record(c)
	return c
}

// Insert inserts text at p.
func (d *Document) Insert(p Pos, text string) Change { return d.Replace(p, p, text) }

// Delete removes [a, b).
func (d *Document) Delete(a, b Pos) Change { return d.Replace(a, b, "") }

func (d *Document) apply(a, b Pos, text string) Change {
	a, b = d.buf.Clamp(a), d.buf.Clamp(b)
	old, end := d.buf.Replace(a, b, text)
	c := Change{Start: a, OldEnd: b, NewEnd: end, OldText: old, NewText: text}
	if old == "" && text == "" {
		return c
	}
	d.version++
	for _, fn := range d.listeners {
		fn(c)
	}
	return c
}

// SetText replaces the whole content as a single undoable change.
func (d *Document) SetText(text string) {
	d.Begin(KindOther, nil)
	d.Replace(Pos{}, d.buf.End(), text)
	d.End(nil)
}

// Begin opens an undo group. Groups nest; only the outermost one counts.
// before is an opaque snapshot (usually cursors) restored on undo.
func (d *Document) Begin(kind EditKind, before any) { d.history.begin(kind, before) }

// End closes the undo group opened by Begin. after is restored on redo.
func (d *Document) End(after any) { d.history.end(after) }

// SealUndo prevents the next edit from merging into the previous group.
func (d *Document) SealUndo() { d.history.seal() }

// Undo reverts the last group. It returns the snapshot taken before the group.
func (d *Document) Undo() (any, bool) {
	g := d.history.popUndo()
	if g == nil {
		return nil, false
	}
	for i := len(g.changes) - 1; i >= 0; i-- {
		c := g.changes[i]
		d.apply(c.Start, c.NewEnd, c.OldText)
	}
	return g.before, true
}

// Redo re-applies the last undone group and returns its "after" snapshot.
func (d *Document) Redo() (any, bool) {
	g := d.history.popRedo()
	if g == nil {
		return nil, false
	}
	for _, c := range g.changes {
		d.apply(c.Start, c.OldEnd, c.NewText)
	}
	return g.after, true
}

// CanUndo reports whether there is something to undo.
func (d *Document) CanUndo() bool { return len(d.history.undo) > 0 }

// CanRedo reports whether there is something to redo.
func (d *Document) CanRedo() bool { return len(d.history.redo) > 0 }

// DisplayName returns the base name or the untitled label.
func (d *Document) DisplayName() string {
	if d.Path == "" {
		if d.Untitled != "" {
			return d.Untitled
		}
		return "untitled"
	}
	return baseName(d.Path)
}
