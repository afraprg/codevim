package editor

import (
	"strings"
	"time"
)

// EditKind classifies an undo group so consecutive similar edits can merge.
type EditKind int

const (
	KindOther     EditKind = iota // never merges
	KindType                      // typing characters
	KindBackspace                 // deleting backwards one step at a time
	KindDelete                    // deleting forwards one step at a time
)

// mergeWindow is how long consecutive typing keeps merging into one group.
const mergeWindow = time.Second

// maxUndoGroups bounds memory used by the history.
const maxUndoGroups = 10000

type group struct {
	id      uint64
	kind    EditKind
	changes []Change
	before  any
	after   any
	when    time.Time
	sealed  bool
}

type history struct {
	undo   []*group
	redo   []*group
	open   *group
	depth  int
	nextID uint64
	now    func() time.Time // for tests
}

func (h *history) clock() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}

func (h *history) stateID() uint64 {
	if len(h.undo) == 0 {
		return 0
	}
	return h.undo[len(h.undo)-1].id
}

func (h *history) begin(kind EditKind, before any) {
	h.depth++
	if h.depth > 1 {
		return
	}
	h.open = &group{kind: kind, before: before}
}

func (h *history) record(c Change) {
	if h.open == nil {
		// Implicit single-change group.
		h.begin(KindOther, nil)
		h.open.changes = append(h.open.changes, c)
		h.end(nil)
		return
	}
	h.open.changes = append(h.open.changes, c)
}

func (h *history) end(after any) {
	if h.depth == 0 {
		return
	}
	h.depth--
	if h.depth > 0 {
		return
	}
	g := h.open
	h.open = nil
	if len(g.changes) == 0 {
		return
	}
	g.after = after
	g.when = h.clock()
	h.redo = nil
	if top := h.top(); top != nil && h.canMerge(top, g) {
		top.changes = append(top.changes, g.changes...)
		top.after = g.after
		top.when = g.when
		return
	}
	h.nextID++
	g.id = h.nextID
	h.undo = append(h.undo, g)
	if len(h.undo) > maxUndoGroups {
		copy(h.undo, h.undo[len(h.undo)-maxUndoGroups:])
		h.undo = h.undo[:maxUndoGroups]
	}
}

func (h *history) top() *group {
	if len(h.undo) == 0 {
		return nil
	}
	return h.undo[len(h.undo)-1]
}

func (h *history) canMerge(top, g *group) bool {
	if top.sealed || g.kind == KindOther || top.kind != g.kind {
		return false
	}
	if g.when.Sub(top.when) > mergeWindow {
		return false
	}
	if g.kind == KindType {
		last := top.changes[len(top.changes)-1].NewText
		next := g.changes[0].NewText
		if strings.Contains(next, "\n") {
			return false
		}
		// Start a new group at a word boundary: whitespace typed after a
		// non-whitespace character.
		if isBlank(next) && !isBlank(last) {
			return false
		}
	}
	return true
}

func isBlank(s string) bool { return strings.TrimSpace(s) == "" }

func (h *history) seal() {
	if t := h.top(); t != nil {
		t.sealed = true
	}
}

func (h *history) popUndo() *group {
	if h.open != nil || len(h.undo) == 0 {
		return nil
	}
	g := h.undo[len(h.undo)-1]
	h.undo = h.undo[:len(h.undo)-1]
	g.sealed = true
	h.redo = append(h.redo, g)
	return g
}

func (h *history) popRedo() *group {
	if h.open != nil || len(h.redo) == 0 {
		return nil
	}
	g := h.redo[len(h.redo)-1]
	h.redo = h.redo[:len(h.redo)-1]
	h.undo = append(h.undo, g)
	return g
}
