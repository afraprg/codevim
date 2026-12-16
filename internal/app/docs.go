package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"codevim/internal/complete"
	"codevim/internal/editor"
	"codevim/internal/syntax"
)

// docState is an open document plus its highlighter.
type docState struct {
	doc      *editor.Document
	hl       *syntax.Highlighter
	lang     *syntax.Language
	refs     int
	hlDirty  bool
	lastEdit time.Time
	deleted  bool // the file is gone from disk; the buffer stays until closed or saved

	words    *complete.WordSet // identifiers, for suggestions in other files
	wordsVer uint64
}

func (a *App) findDoc(path string) *docState {
	for _, ds := range a.docs {
		if ds.doc.Path != "" && ds.doc.Path == path {
			return ds
		}
	}
	return nil
}

func (a *App) dirtyDocs() []*docState {
	var out []*docState
	for _, ds := range a.docs {
		if ds.doc.Dirty() {
			out = append(out, ds)
		}
	}
	return out
}

// newDocState wires a document into the app.
func (a *App) newDocState(d *editor.Document) *docState {
	first := d.Line(0)
	lang := syntax.Detect(d.Path, first)
	if d.Path == "" {
		lang = syntax.Plain
	}
	ds := &docState{doc: d}
	a.setLanguage(ds, lang)
	d.TabWidth = a.cfg.Editor.TabWidth
	d.UseTabs = !a.cfg.Editor.InsertSpaces
	if lang.ID == "Go" || lang.ID == "Makefile" {
		d.UseTabs = true // gofmt and make require tabs
	}
	if a.cfg.Editor.DetectIndentation {
		if tabs, width, ok := d.DetectIndent(); ok {
			d.UseTabs = tabs
			if !tabs && width >= 2 && width <= 8 {
				d.TabWidth = width
			}
		}
	}
	d.AddListener(func(c editor.Change) {
		if ds.hl != nil {
			ds.hl.Edit(c.Start.Line, c.LinesRemoved(), c.LinesAdded(), d.Line)
			ds.hlDirty = true
			ds.lastEdit = time.Now()
			a.scheduleHighlightAfter(syntax.DebounceFor(d.Buffer().Size()))
		}
	})
	a.docs = append(a.docs, ds)
	ds.hlDirty = true
	a.scheduleHighlight()
	return ds
}

func (a *App) setLanguage(ds *docState, lang *syntax.Language) {
	ds.lang = lang
	ds.doc.Language = lang.ID
	ds.doc.Comment = editor.CommentStyle{Line: lang.Comment.Line, BlockStart: lang.Comment.BlockStart, BlockEnd: lang.Comment.BlockEnd}
	if ds.hl != nil {
		ds.hl.Stop()
	}
	ds.hl = syntax.New(lang)
	ds.hl.MaxBytes = a.cfg.Editor.MaxHighlightBytes
	ds.hlDirty = true
}

func (a *App) scheduleHighlight() { a.scheduleHighlightAfter(syntax.Debounce) }

// scheduleHighlightAfter runs flushHighlights after delay, unless a run is
// already scheduled.
func (a *App) scheduleHighlightAfter(delay time.Duration) {
	if a.hlTimerPending {
		return
	}
	a.hlTimerPending = true
	time.AfterFunc(delay, func() {
		a.post(a.flushHighlights)
	})
}

// flushHighlights starts background tokenization for documents that changed:
// small documents are re-lexed completely, large ones incrementally (with a
// complete pass once the user pauses, see idleHighlight).
func (a *App) flushHighlights() {
	a.hlTimerPending = false
	for _, ds := range a.docs {
		if !ds.hlDirty {
			continue
		}
		ds.hlDirty = false
		size := ds.doc.Buffer().Size()
		if !ds.hl.Enabled(size) {
			ds.hl.Clear()
			continue
		}
		full := size <= syntax.FullLexBytes || !ds.hl.HasCache()
		a.startHighlight(ds, full)
		if !full {
			a.scheduleIdleHighlight()
		}
	}
}

func (a *App) startHighlight(ds *docState, full bool) {
	ds.hl.Start(ds.doc.Text(), ds.doc.Version(), full, func(lines [][]syntax.Span, v uint64, full bool) {
		a.post(func() {
			if ds.doc.Version() == v {
				ds.hl.Apply(lines, v, full)
			}
		})
	})
}

func (a *App) scheduleIdleHighlight() {
	if a.idleTimerPending {
		return
	}
	a.idleTimerPending = true
	time.AfterFunc(syntax.IdleDelay, func() { a.post(a.idleHighlight) })
}

// idleHighlight re-lexes completely the documents that were only updated
// incrementally, once they have not changed for IdleDelay.
func (a *App) idleHighlight() {
	a.idleTimerPending = false
	again := false
	for _, ds := range a.docs {
		if ds.hl.Exact() || !ds.hl.HasCache() || !ds.hl.Enabled(ds.doc.Buffer().Size()) {
			continue
		}
		if idle := syntax.IdleDelayFor(ds.doc.Buffer().Size()); time.Since(ds.lastEdit) < idle || ds.hlDirty {
			again = true
			continue
		}
		a.startHighlight(ds, true)
	}
	if again {
		a.scheduleIdleHighlight()
	}
}

// openFile opens path in the active pane (or focuses it if already open).
// line and col are 1-based; 0 means "keep / start".
func (a *App) openFile(path string, line, col int) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if info, err := os.Stat(abs); err == nil && info.IsDir() {
		return fmt.Errorf("%s is a directory", path)
	}
	p := a.activePane
	if p == nil {
		p = a.firstPane()
		a.activePane = p
	}
	// Already open in this pane?
	for i, t := range p.tabs {
		if t.ds.doc.Path == abs {
			p.active = i
			a.focus = focusEditor
			a.gotoLineCol(t.view, line, col)
			a.touchRecent(abs)
			return nil
		}
	}
	ds := a.findDoc(abs)
	if ds == nil {
		d, err := editor.OpenFile(abs)
		if errors.Is(err, editor.ErrBinary) {
			return fmt.Errorf("%s looks like a binary file", filepath.Base(abs))
		}
		if err != nil {
			return err
		}
		ds = a.newDocState(d)
		a.warmGo(ds)
	}
	v := a.newView(ds)
	p.insertTab(&tab{view: v, ds: ds})
	a.focus = focusEditor
	a.gotoLineCol(v, line, col)
	a.touchRecent(abs)
	return nil
}

func (a *App) touchRecent(abs string) {
	a.recent.Add(abs)
}

func (a *App) newView(ds *docState) *editor.View {
	v := editor.NewView(ds.doc, a.opts)
	ds.refs++
	return v
}

func (a *App) gotoLineCol(v *editor.View, line, col int) {
	if line <= 0 {
		return
	}
	c := col - 1
	if c < 0 {
		c = 0
	}
	v.GoTo(line-1, c)
}

// newUntitled opens an empty document.
func (a *App) newUntitled() {
	a.untitledN++
	d := editor.NewDocument("")
	d.Untitled = fmt.Sprintf("untitled-%d", a.untitledN)
	ds := a.newDocState(d)
	v := a.newView(ds)
	a.activePane.insertTab(&tab{view: v, ds: ds})
	a.focus = focusEditor
}

// saveDoc saves a document, asking for a name if it is untitled. then is
// called after a successful save.
func (a *App) saveDoc(ds *docState, then func()) bool {
	if ds.doc.Path == "" {
		a.saveAs(ds, then)
		return false
	}
	a.beforeSave(ds)
	if err := ds.doc.Save(); err != nil {
		a.errorf("Save failed: %v", err)
		return false
	}
	a.noteSavedForSuggest(ds.doc.Path)
	a.infof("Saved %s", a.relPath(ds.doc.Path))
	if ds.deleted {
		ds.deleted = false
		a.afterFileSystemChange(true) // the file is back in the tree
	} else {
		a.afterFileSystemChange(false)
	}
	if then != nil {
		then()
	}
	return true
}

// beforeSave applies trim-trailing-whitespace / final-newline settings.
func (a *App) beforeSave(ds *docState) {
	d := ds.doc
	if !a.cfg.Editor.TrimTrailingSpace && !a.cfg.Editor.FinalNewline {
		return
	}
	d.Begin(editor.KindOther, nil)
	if a.cfg.Editor.TrimTrailingSpace {
		for i := 0; i < d.LineCount(); i++ {
			l := d.Line(i)
			t := strings.TrimRight(l, " \t")
			if len(t) != len(l) {
				d.Delete(editor.Pos{Line: i, Col: len(t)}, editor.Pos{Line: i, Col: len(l)})
			}
		}
	}
	if a.cfg.Editor.FinalNewline {
		n := d.LineCount()
		if d.Line(n-1) != "" {
			d.Insert(editor.Pos{Line: n - 1, Col: len(d.Line(n - 1))}, "\n")
		}
	}
	d.End(nil)
}

func (a *App) saveAs(ds *docState, then func()) {
	initial := ""
	if ds.doc.Path != "" {
		initial = a.relPath(ds.doc.Path)
	}
	a.openDialog(newPrompt("Save As", "File name (relative to the project):", initial, func(name string) error {
		if strings.TrimSpace(name) == "" {
			return errors.New("enter a file name")
		}
		p := a.absPath(name)
		if other := a.findDoc(p); other != nil && other != ds {
			return errors.New("that file is open in another tab")
		}
		if err := ds.doc.SaveAs(p); err != nil {
			return err
		}
		lang := syntax.Detect(p, ds.doc.Line(0))
		if lang.ID != ds.lang.ID {
			a.setLanguage(ds, lang)
			a.scheduleHighlight()
		}
		a.infof("Saved %s", a.relPath(p))
		a.touchRecent(p)
		a.afterFileSystemChange(true)
		if then != nil {
			then()
		}
		return nil
	}))
}

// saveAll saves every modified document with a path. Untitled documents are
// skipped (reported). It returns true when everything was saved.
func (a *App) saveAll() bool {
	ok := true
	n := 0
	for _, ds := range a.docs {
		if !ds.doc.Dirty() {
			continue
		}
		if ds.doc.Path == "" {
			ok = false
			continue
		}
		a.beforeSave(ds)
		if err := ds.doc.Save(); err != nil {
			a.errorf("Save failed: %s: %v", ds.doc.DisplayName(), err)
			return false
		}
		n++
	}
	if !ok {
		a.setStatus(statusWarn, "Untitled files were not saved")
	} else if n > 0 {
		a.infof("Saved %d file(s)", n)
	}
	a.afterFileSystemChange(false)
	return ok
}

// releaseView detaches a closed view and drops the document when unused.
func (a *App) releaseView(t *tab) {
	t.view.Close()
	t.ds.refs--
	if t.ds.refs > 0 {
		return
	}
	t.ds.hl.Stop()
	for i, ds := range a.docs {
		if ds == t.ds {
			a.docs = append(a.docs[:i], a.docs[i+1:]...)
			break
		}
	}
}

// checkExternalChanges reloads clean documents changed on disk and asks
// about modified ones.
func (a *App) checkExternalChanges() {
	for _, ds := range a.docs {
		if !ds.doc.ChangedOnDisk() {
			continue
		}
		if _, err := os.Stat(ds.doc.Path); err != nil {
			continue // deleted: keep the buffer
		}
		if !ds.doc.Dirty() {
			if err := ds.doc.Reload(); err == nil {
				a.infof("Reloaded %s (changed on disk)", ds.doc.DisplayName())
			}
			continue
		}
		ds := ds
		a.openDialog(newConfirm("File changed on disk",
			fmt.Sprintf("%s was modified by another program and has unsaved changes here.", ds.doc.DisplayName()),
			[]string{"Reload", "Keep Mine"}, 1, func(choice int) {
				if choice == 0 {
					if err := ds.doc.Reload(); err != nil {
						a.errorf("Reload failed: %v", err)
					}
				} else {
					// Remember the disk state so we don't ask again.
					if info, err := os.Stat(ds.doc.Path); err == nil {
						ds.doc.ModTime = info.ModTime()
						ds.doc.DiskSize = info.Size()
					}
				}
			}))
		return
	}
}

func (a *App) relPath(p string) string {
	if p == "" {
		return ""
	}
	if r, err := filepath.Rel(a.root, p); err == nil && !strings.HasPrefix(r, "..") {
		return r
	}
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + p[len(home):]
	}
	return p
}

func (a *App) absPath(p string) string {
	p = strings.TrimSpace(p)
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			p = filepath.Join(home, p[2:])
		}
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(a.root, p)
	}
	return filepath.Clean(p)
}
