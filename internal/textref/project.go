package textref

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"codevim/internal/complete"
	"codevim/internal/syntax"
)

// Engine refactors code from its text. It has the methods of the Go
// engine's refactorings, with the same requests and plans, so the editor
// can use either. Make one for each request: it keeps the files it reads.
type Engine struct {
	Root    string
	Files   []string          // the project's files relative to Root; walked when nil
	Overlay map[string]string // unsaved text of open files, by absolute path
	Lang    string            // the request file's language ID, when the editor knows better than its name

	parsed map[string]*File
}

// New returns an engine for the project at root.
func New(root string, files []string, overlay map[string]string) *Engine {
	return &Engine{Root: root, Files: files, Overlay: overlay}
}

// ErrUnsupported is returned for languages without a profile.
var ErrUnsupported = errors.New("this language isn't supported")

// Unsupported returns the message for a language without text refactorings.
func Unsupported(what, lang string) string {
	if lang == "" || lang == "Plain Text" {
		return fmt.Sprintf("%s works in source files", what)
	}
	return fmt.Sprintf("%s doesn't support %s files", what, lang)
}

func (e *Engine) file(path, src, id string) (*File, error) {
	if e.parsed == nil {
		e.parsed = map[string]*File{}
	}
	if f := e.parsed[path]; f != nil && f.Src == src {
		return f, nil
	}
	f, err := Parse(path, src, id)
	if err != nil {
		return nil, err
	}
	e.parsed[path] = f
	return f, nil
}

// request reads the request's file.
func (e *Engine) request(req complete.GoRequest) (*File, error) {
	f, err := e.file(req.Filename, req.Src, e.Lang)
	if errors.Is(err, errNoProfile) {
		return nil, ErrUnsupported
	}
	return f, err
}

func (e *Engine) read(path string) (string, error) {
	if s, ok := e.Overlay[path]; ok {
		return s, nil
	}
	b, err := os.ReadFile(path)
	return string(b), err
}

var skipDirs = map[string]bool{"node_modules": true, "vendor": true, "target": true, "build": true, "dist": true,
	"out": true, "__pycache__": true, "venv": true, ".venv": true, "bin": true, "obj": true}

func (e *Engine) list(ctx context.Context) []string {
	if e.Files != nil {
		return e.Files
	}
	var out []string
	filepath.WalkDir(e.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			return filepath.SkipDir
		}
		if d.IsDir() {
			if p != e.Root && (strings.HasPrefix(d.Name(), ".") || skipDirs[d.Name()]) {
				return filepath.SkipDir
			}
			return nil
		}
		if rel, err := filepath.Rel(e.Root, p); err == nil {
			out = append(out, rel)
		}
		return nil
	})
	e.Files = out
	return out
}

// related returns the project's files of f's language (and those that can
// call it) that mention word, parsed; f first.
func (e *Engine) related(ctx context.Context, f *File, word string) []*File {
	out := []*File{f}
	if e.Root == "" {
		return out
	}
	for _, rel := range e.list(ctx) {
		if ctx.Err() != nil {
			break
		}
		path := rel
		if !filepath.IsAbs(path) {
			path = filepath.Join(e.Root, rel)
		}
		if path == f.Path {
			continue
		}
		lang := syntax.Detect(filepath.Base(path), "")
		id := lang.ID
		if id == "TypeScript" && strings.HasSuffix(path, ".tsx") {
			id = "TSX"
		}
		if !SameLanguage(id, f.P.ID) {
			continue
		}
		src, err := e.read(path)
		if err != nil || len(src) > 2<<20 || !strings.Contains(src, word) {
			continue
		}
		if g, err := e.file(path, src, id); err == nil {
			out = append(out, g)
		}
	}
	return out
}

// loc is a location of token i of f.
func (f *File) loc(i int, decl bool) complete.Location {
	t := f.toks[i]
	ls := f.lineStart(t.s)
	return complete.Location{Path: f.Path, Line: f.line(t.s), Col: t.s - ls, Len: t.e - t.s, Text: f.lineText(t.s), Decl: decl}
}

func sortLocs(locs []complete.Location) {
	sort.SliceStable(locs, func(i, j int) bool {
		a, b := locs[i], locs[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Col < b.Col
	})
}

// edits collects the text edits of a refactoring, by file.
type edits struct {
	files []*File
	m     map[*File][]complete.TextEdit
}

func (es *edits) add(f *File, start, end int, text string) {
	if es.m == nil {
		es.m = map[*File][]complete.TextEdit{}
	}
	if _, ok := es.m[f]; !ok {
		es.files = append(es.files, f)
	}
	es.m[f] = append(es.m[f], complete.TextEdit{Start: start, End: end, New: text})
}

// removes reports whether an edit removes or replaces off of f.
func (es *edits) removes(f *File, off int) bool {
	for _, ed := range es.m[f] {
		if ed.Start <= off && off < ed.End {
			return true
		}
	}
	return false
}

func (es *edits) sorted(f *File) []complete.TextEdit {
	eds := append([]complete.TextEdit(nil), es.m[f]...)
	sort.SliceStable(eds, func(i, j int) bool {
		if eds[i].Start != eds[j].Start {
			return eds[i].Start < eds[j].Start
		}
		return eds[i].End < eds[j].End
	})
	return eds
}

// plan is the edits as an EditPlan; overlapping edits are an error.
func (es *edits) plan() (complete.EditPlan, error) {
	p := complete.EditPlan{Edits: map[string][]complete.TextEdit{}, Bases: map[string]uint64{}}
	for _, f := range es.files {
		eds := es.sorted(f)
		for i := 1; i < len(eds); i++ {
			if eds[i].Start < eds[i-1].End {
				return p, fmt.Errorf("the changes overlap in %s", filepath.Base(f.Path))
			}
		}
		p.Edits[f.Path] = eds
		p.Bases[f.Path] = complete.TextHash(f.Src)
	}
	return p, nil
}

// newOffset maps off of f to the edited text.
func (es *edits) newOffset(f *File, off int) int {
	d := 0
	for _, ed := range es.sorted(f) {
		switch {
		case ed.End <= off && ed.Start < off || ed.End < off:
			d += len(ed.New) - (ed.End - ed.Start)
		case ed.Start == off && ed.End == off:
			d += len(ed.New)
		case ed.Start <= off && off < ed.End:
			return ed.Start + d
		}
	}
	return off + d
}

// CheckName says what is wrong with name as a name in the language, as a
// variable when variable is true.
func CheckName(lang, name string, variable bool) error {
	p := profiles[lang]
	if name == "" {
		return errors.New("enter a name")
	}
	if p == nil {
		return nil
	}
	return p.checkName(name, variable)
}

func (p *Profile) checkName(name string, variable bool) error {
	if name == "" {
		return errors.New("enter a name")
	}
	if p.Sigil != "" {
		if variable && !strings.HasPrefix(name, p.Sigil) {
			return fmt.Errorf("%s variables start with %s", p.Name, p.Sigil)
		}
		if !variable && strings.HasPrefix(name, p.Sigil) {
			return fmt.Errorf("%q is not a valid name", name)
		}
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if i == 0 && !p.identStart(c) || i > 0 && !p.identPart(c) && !(p.ID == "Ruby" && i == len(name)-1 && (c == '?' || c == '!')) {
			return fmt.Errorf("%q is not a valid name", name)
		}
		if i == 0 && c >= '0' && c <= '9' {
			return fmt.Errorf("%q is not a valid name", name)
		}
	}
	if p.reserved(strings.TrimPrefix(name, p.Sigil)) && name != "self" {
		return fmt.Errorf("%s is a keyword in %s", name, p.Name)
	}
	return nil
}

// short is text on one line, shortened.
func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		s = s[:n-1] + "…"
	}
	return s
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
