package complete

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/scanner"
	"go/token"
	"go/types"
	"hash/fnv"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// InlineScope says which uses Inline replaces.
type InlineScope int

const (
	// InlinePreview only describes what inlining every use would do.
	InlinePreview InlineScope = iota
	// InlineAll replaces every use, and removes the declaration when
	// nothing else refers to it.
	InlineAll
	// InlineThis replaces only the use at the caret.
	InlineThis
)

// EditPlan is what a refactoring changes in the module's files.
type EditPlan struct {
	Edits     map[string][]TextEdit // by file, in order, on the text hashed in Bases
	Bases     map[string]uint64     // TextHash of each edited file's text
	CaretPath string                // where the caret goes afterwards
	CaretAt   int                   // an offset in CaretPath's edited text
	Problems  []string              // what it would break; none when it is safe
}

// InlinePlan is what inlining a name changes.
type InlinePlan struct {
	Kind  string // variable, constant, function or method
	Name  string
	Uses  int    // the uses InlineAll replaces
	AtUse bool   // the caret is on a use, so InlineThis can replace just it
	Keeps string // why InlineAll keeps the declaration; "" when it is removed
	EditPlan
}

// TextHash identifies a file's text, so that edits are applied only to the
// text they were made for.
func TextHash(s string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(s))
	return h.Sum64()
}

// Inline replaces uses of the local variable, constant, function or method
// named at req.Offset with its value or body, like GoLand's Inline. Calls
// become the function's body, with arguments substituted for parameters
// where that keeps their meaning and evaluated into variables first where
// it doesn't; the body's names are renamed when they would clash, and
// package names are qualified and imported where the call is. The result
// is type-checked, and new errors, or names that would come to mean
// something else, are reported in Problems.
func (e *GoEngine) Inline(ctx context.Context, req GoRequest, scope InlineScope) (InlinePlan, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	defer e.endRequest()
	u, err := e.usages(ctx, req, nil)
	if errors.Is(err, ErrNoSymbol) {
		return InlinePlan{}, errors.New("nothing to inline at the caret")
	}
	if err != nil {
		return InlinePlan{}, err
	}
	obj := u.obj
	plan := InlinePlan{Name: obj.Name()}
	switch o := obj.(type) {
	case *types.Var:
		switch {
		case o.IsField():
			return plan, fmt.Errorf("%s is a field; only variables, constants, functions and methods can be inlined", o.Name())
		case o.Pkg() == nil || o.Parent() == o.Pkg().Scope():
			return plan, fmt.Errorf("%s is a package variable; only local variables can be inlined", o.Name())
		}
		plan.Kind = "variable"
	case *types.Const:
		plan.Kind = "constant"
	case *types.Func:
		plan.Kind = "function"
		if sig, ok := o.Type().(*types.Signature); ok && sig.Recv() != nil {
			plan.Kind = "method"
			if types.IsInterface(sig.Recv().Type()) {
				return plan, fmt.Errorf("%s is an interface method, which has no body", o.Name())
			}
		}
	default:
		return plan, fmt.Errorf("%s is a %s; only variables, constants, functions and methods can be inlined", obj.Name(), kindName(obj))
	}
	rb, err := e.loadRefactor(ctx, req, u)
	if err != nil {
		return plan, err
	}
	in, declSite, caretSite, uses := rb.in, rb.declSite, rb.caretSite, rb.uses
	plan.AtUse = caretSite != nil
	in.caretSite = caretSite
	if scope == InlineThis && caretSite == nil {
		return plan, errors.New("put the caret on a use to inline only it")
	}
	targets := uses
	if scope == InlineThis {
		targets = []*site{caretSite}
	}

	var inlineAt func(*site) error
	var removeDecl func() error
	switch plan.Kind {
	case "variable", "constant":
		vd, err := in.valueDecl(declSite, obj)
		if err != nil {
			return plan, err
		}
		for _, s := range uses {
			if plan.Kind == "variable" && changedUse(s.sf.c.info, s.path) {
				return plan, fmt.Errorf("%s changes at line %d; only variables that keep their first value can be inlined", obj.Name(), s.sf.line(s.id.Pos()))
			}
		}
		inlineAt = func(s *site) error { return in.inlineValue(vd, s) }
		removeDecl = func() error { return in.removeValue(vd) }
		if plan.Kind == "variable" {
			in.valueWarnings(vd, targets, scope == InlineThis && len(uses) > 1)
		}
	default:
		ce, err := in.callee(declSite, obj.(*types.Func))
		if err != nil {
			return plan, err
		}
		inlineAt = func(s *site) error { return in.inlineCall(ce, s, targets) }
		removeDecl = func() error { return in.removeFunc(ce) }
	}

	var kept []string
	done := 0
	for _, s := range targets {
		if err := inlineAt(s); err != nil {
			if scope == InlineThis || s == caretSite {
				return plan, err
			}
			kept = append(kept, fmt.Sprintf("line %d of %s: %v", s.sf.line(s.id.Pos()), filepath.Base(s.sf.path), err))
			continue
		}
		done++
	}
	plan.Uses = done
	if done == 0 {
		if len(kept) > 0 {
			return plan, fmt.Errorf("%s cannot be inlined at %s", obj.Name(), kept[0])
		}
		if plan.Kind == "variable" || plan.Kind == "constant" {
			return plan, fmt.Errorf("%s is never used", obj.Name())
		}
		return plan, fmt.Errorf("%s is never called", obj.Name())
	}
	if scope != InlineThis {
		switch {
		case len(kept) == 1:
			plan.Keeps = "it cannot be inlined at " + kept[0]
		case len(kept) > 1:
			plan.Keeps = fmt.Sprintf("it cannot be inlined in %d places, such as %s", len(kept), kept[0])
		default:
			if err := removeDecl(); err != nil {
				plan.Keeps = err.Error()
			}
		}
	}
	if scope == InlinePreview {
		return plan, nil
	}

	if err := e.verifyRefactor(ctx, rb, &plan.EditPlan); err != nil {
		return plan, err
	}
	plan.CaretPath = req.Filename
	plan.CaretAt = in.newOffset(req.Filename, req.Offset)
	if caretSite != nil && in.caret != nil {
		plan.CaretAt = in.caret.newStart
	} else if in.declEdit != nil && in.declEdit.sf.path == req.Filename {
		plan.CaretAt = in.declEdit.newStart
	}
	in.complete(&plan.EditPlan)
	return plan, nil
}

// refactorBase is a name's declaration and uses, in packages checked
// together, ready to edit.
type refactorBase struct {
	in                  *inliner
	declSite, caretSite *site
	uses                []*site
	before              []checkErr
	dirs                []string
	root                string
	base                map[string]string
}

// loadRefactor type-checks the packages with u's declaration and uses
// together, and finds them there.
func (e *GoEngine) loadRefactor(ctx context.Context, req GoRequest, u found) (*refactorBase, error) {
	obj := u.obj
	decl := u.sym.Decl
	root, _ := moduleOf(filepath.Dir(req.Filename))
	if decl.Path == "" || root == "" {
		return nil, fmt.Errorf("%s has no source in this module", obj.Name())
	}
	if r, err := filepath.Rel(root, decl.Path); err != nil || strings.HasPrefix(r, "..") {
		return nil, fmt.Errorf("%s is declared outside this module", obj.Name())
	}
	dirs := u.dirs
	if d := filepath.Dir(decl.Path); !containsString(dirs, d) {
		dirs = append(dirs, d)
	}
	base := map[string]string{req.Filename: req.Src}
	for p, s := range req.Overlay {
		base[p] = s
	}
	before, checks := e.checkDirs(ctx, dirs, base, root)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	in := &inliner{e: e, keys: &keyer{e: e, owners: map[*types.Package]map[*types.Var]string{}},
		texts: map[string]string{}, files: map[string]*srcFile{}, edits: map[string][]*iedit{},
		adds: map[string]map[string]string{}, taken: map[ast.Node]map[string]bool{}}
	for p, s := range base {
		in.texts[p] = s
	}
	in.index(checks)
	rb := &refactorBase{in: in, before: before, dirs: dirs, root: root, base: base}
	for _, l := range u.locs {
		s := in.locate(l)
		if s == nil {
			continue
		}
		if l.Decl {
			if rb.declSite == nil {
				rb.declSite = s
			}
			continue
		}
		rb.uses = append(rb.uses, s)
		if l.Path == req.Filename && s.at <= req.Offset && req.Offset <= s.at+len(s.id.Name) {
			rb.caretSite = s
		}
	}
	if rb.declSite == nil {
		return nil, fmt.Errorf("the declaration of %s could not be read", obj.Name())
	}
	return rb, nil
}

// verifyRefactor makes the edited text and type-checks it, adding
// conversions to constants that need them, and puts what it would break in
// plan.Problems.
func (e *GoEngine) verifyRefactor(ctx context.Context, rb *refactorBase, plan *EditPlan) error {
	in := rb.in
	if err := in.finish(); err != nil {
		return err
	}
	after := map[string]string{}
	for p, s := range rb.base {
		after[p] = s
	}
	for p, s := range in.out {
		after[p] = s
	}
	afterErrs, checked := e.checkDirs(ctx, rb.dirs, after, rb.root)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if in.fixConversions(checked) {
		if err := in.finish(); err != nil {
			return err
		}
		for p, s := range in.out {
			after[p] = s
		}
		afterErrs, checked = e.checkDirs(ctx, rb.dirs, after, rb.root)
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	plan.Problems = append(newErrors(rb.before, afterErrs, func(s string) string { return s }), in.checkRefs(checked)...)
	plan.Problems = append(plan.Problems, in.warn...)
	return nil
}

// complete formats the edited files and fills in plan's edits.
func (in *inliner) complete(plan *EditPlan) {
	in.gofmt(plan)
	plan.Edits = map[string][]TextEdit{}
	plan.Bases = map[string]uint64{}
	for p, eds := range in.final {
		plan.Edits[p] = eds
		plan.Bases[p] = TextHash(in.texts[p])
	}
}

// inliner holds one Inline request's files and edits.
type inliner struct {
	e     *GoEngine
	keys  *keyer
	texts map[string]string   // the files' text, as checked
	files map[string]*srcFile // by path
	edits map[string][]*iedit
	adds  map[string]map[string]string // imports to add: file → path → name
	warn  []string

	caretSite *site                        // the use at the caret, if it is one
	caret     *iedit                       // its edit
	taken     map[ast.Node]map[string]bool // names inlining declared, by function
	declEdit  *iedit                       // the removal of the declaration

	out   map[string]string     // the edited files' text, after finish
	final map[string][]TextEdit // the edits, after finish
}

type srcFile struct {
	path    string
	c       *checked
	f       *ast.File
	tf      *token.File
	imports map[string]string // import path → name in the file ("." for a dot import)
}

func (s *srcFile) off(p token.Pos) int  { return s.tf.Offset(p) }
func (s *srcFile) line(p token.Pos) int { return s.tf.Line(p) }

// site is an occurrence of the inlined name.
type site struct {
	sf   *srcFile
	id   *ast.Ident
	path []ast.Node // from the file to id
	at   int
}

// iedit replaces start..end of a file with generated text.
type iedit struct {
	sf         *srcFile
	start, end int
	p          *piece
	newStart   int // where the text starts in the edited file, after finish
}

func (in *inliner) index(checks []*checked) {
	for _, c := range checks {
		for _, f := range c.files {
			tf := c.fset.File(f.FileStart)
			if tf == nil {
				continue
			}
			sf := &srcFile{path: tf.Name(), c: c, f: f, tf: tf, imports: map[string]string{}}
			for _, spec := range f.Imports {
				o := c.info.Implicits[spec]
				if spec.Name != nil {
					o = c.info.Defs[spec.Name]
				}
				pn, ok := o.(*types.PkgName)
				switch {
				case spec.Name != nil && spec.Name.Name == ".":
					if path, err := strconv.Unquote(spec.Path.Value); err == nil {
						sf.imports[path] = "."
					}
				case ok && pn.Name() != "_":
					sf.imports[pn.Imported().Path()] = pn.Name()
				}
			}
			in.files[sf.path] = sf
			if _, ok := in.texts[sf.path]; !ok {
				if b, err := os.ReadFile(sf.path); err == nil {
					in.texts[sf.path] = string(b)
				}
			}
		}
	}
}

func (in *inliner) locate(l Location) *site {
	sf := in.files[l.Path]
	text, ok := in.texts[l.Path]
	if sf == nil || !ok {
		return nil
	}
	starts := lineOffsets(text)
	if l.Line >= len(starts) {
		return nil
	}
	o := starts[l.Line] + l.Col
	path := pathTo(sf.f, sf.off, o, o+l.Len)
	if len(path) == 0 {
		return nil
	}
	id, ok := path[len(path)-1].(*ast.Ident)
	if !ok || sf.off(id.Pos()) != o {
		return nil
	}
	return &site{sf: sf, id: id, path: path, at: o}
}

func (in *inliner) add(sf *srcFile, start, end int, p *piece) *iedit {
	ed := &iedit{sf: sf, start: start, end: end, p: p}
	in.edits[sf.path] = append(in.edits[sf.path], ed)
	return ed
}

// ---- Generated text ----

// piece is generated text, with the names in it whose meaning must not
// change and the constants that may need a conversion.
type piece struct {
	s     string
	refs  []refAt
	convs []convAt
	pkgs  map[string]bool // import paths it refers to
}

type refAt struct {
	at   int
	name string
	key  string
}

// convAt is a constant put where its type comes from the context; if the
// context would give it another type than want, it gets a conversion.
type convAt struct {
	start, end int
	want       types.Type
	to         *srcFile
}

func text(s string) *piece { return &piece{s: s} }

func (p *piece) write(s string) { p.s += s }

func (p *piece) mark(path string) {
	if p.pkgs == nil {
		p.pkgs = map[string]bool{}
	}
	p.pkgs[path] = true
}

func (p *piece) add(q *piece) {
	off := len(p.s)
	p.s += q.s
	for _, r := range q.refs {
		r.at += off
		p.refs = append(p.refs, r)
	}
	for _, c := range q.convs {
		c.start += off
		c.end += off
		p.convs = append(p.convs, c)
	}
	for k := range q.pkgs {
		p.mark(k)
	}
}

// wrap puts pre before start and post after end.
func (p *piece) wrap(start, end int, pre, post string) {
	p.s = p.s[:start] + pre + p.s[start:end] + post + p.s[end:]
	shiftStart := func(x int) int {
		switch {
		case x < start:
			return x
		case x < end:
			return x + len(pre)
		}
		return x + len(pre) + len(post)
	}
	shiftEnd := func(x int) int {
		switch {
		case x <= start:
			return x
		case x <= end:
			return x + len(pre)
		}
		return x + len(pre) + len(post)
	}
	for i := range p.refs {
		p.refs[i].at = shiftStart(p.refs[i].at)
	}
	for i := range p.convs {
		p.convs[i].start, p.convs[i].end = shiftStart(p.convs[i].start), shiftEnd(p.convs[i].end)
	}
}

func parenthesize(p *piece) *piece {
	p.wrap(0, len(p.s), "(", ")")
	return p
}

// qual returns how the file to refers to the package at path: "" in that
// package itself, else its import name and a dot, adding the import when
// the file lacks it.
func (in *inliner) qual(to *srcFile, path, name string, p *piece) string {
	if path == to.c.pkg.Path() {
		return ""
	}
	if n, ok := to.imports[path]; ok {
		if n == "." {
			return ""
		}
		p.mark(path)
		return n + "."
	}
	if in.adds[to.path] == nil {
		in.adds[to.path] = map[string]string{}
	}
	if n, ok := in.adds[to.path][path]; ok {
		p.mark(path)
		return n + "."
	}
	in.adds[to.path][path] = name
	p.mark(path)
	return name + "."
}

// typeText writes t as the file to spells it.
func (in *inliner) typeText(t types.Type, to *srcFile, p *piece) string {
	return types.TypeString(t, func(pk *types.Package) string {
		return strings.TrimSuffix(in.qual(to, pk.Path(), pk.Name(), p), ".")
	})
}

// convert wraps p in a conversion to t.
func (in *inliner) convert(p *piece, t types.Type, to *srcFile) {
	ts := in.typeText(t, to, p)
	if strings.HasPrefix(ts, "*") || strings.HasPrefix(ts, "<-") || strings.HasPrefix(ts, "func") || strings.HasPrefix(ts, "chan") {
		ts = "(" + ts + ")"
	}
	p.wrap(0, len(p.s), ts+"(", ")")
}

// transplant copies from's text s..e, written at the file to: identifiers
// local returns text for are replaced by it, package names are qualified
// as to needs, lines are re-indented from indFrom to indTo (except inside
// raw strings), and the others are noted to keep their meaning.
func (in *inliner) transplant(from *srcFile, s, e int, nodes []ast.Node, to *srcFile,
	local func(*ast.Ident, types.Object) (*piece, bool), indFrom, indTo string) (*piece, error) {
	src := in.texts[from.path]
	var ids []*ast.Ident
	sels := map[*ast.Ident]*ast.SelectorExpr{} // X → selector, for package names
	isSel := map[*ast.Ident]bool{}
	var raws [][2]int
	for _, n := range nodes {
		ast.Inspect(n, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if o := from.off(x.Pos()); o >= s && o < e {
					ids = append(ids, x)
				}
			case *ast.SelectorExpr:
				if id, ok := x.X.(*ast.Ident); ok {
					sels[id] = x
				}
				isSel[x.Sel] = true
			case *ast.BasicLit:
				if x.Kind == token.STRING && strings.HasPrefix(x.Value, "`") && strings.Contains(x.Value, "\n") {
					raws = append(raws, [2]int{from.off(x.Pos()), from.off(x.End())})
				}
			}
			return true
		})
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].Pos() < ids[j].Pos() })
	inRaw := func(o int) bool {
		for _, r := range raws {
			if o > r[0] && o < r[1] {
				return true
			}
		}
		return false
	}

	p := &piece{}
	cur := s
	// lines re-indents the text up to end.
	lines := func(end int) {
		for cur < end {
			nl := strings.IndexByte(src[cur:end], '\n')
			if nl < 0 {
				p.write(src[cur:end])
				cur = end
				return
			}
			p.write(src[cur : cur+nl+1])
			cur += nl + 1
			if inRaw(cur) || cur >= e {
				continue
			}
			rest := src[cur:e]
			if eol := strings.IndexByte(rest, '\n'); strings.TrimSpace(rest[:max(eol, 0)]) == "" && eol >= 0 {
				// A blank line: no indentation.
				for cur < e && src[cur] != '\n' {
					cur++
				}
				continue
			}
			if strings.HasPrefix(rest, indFrom) {
				cur += len(indFrom)
			}
			p.write(indTo)
		}
	}
	for _, id := range ids {
		o := from.off(id.Pos())
		if o < cur {
			continue
		}
		lines(o)
		cur = o + len(id.Name)
		obj := from.c.info.Uses[id]
		if obj == nil {
			obj = from.c.info.Defs[id]
		}
		if local != nil {
			if q, ok := local(id, obj); ok {
				p.add(q)
				continue
			}
		}
		if pn, ok := obj.(*types.PkgName); ok {
			if sel := sels[id]; sel != nil {
				p.write(in.qual(to, pn.Imported().Path(), pn.Imported().Name(), p))
				cur = from.off(sel.Sel.Pos())
				continue
			}
		}
		if obj != nil && obj.Pkg() != nil && obj.Pkg().Path() == from.c.pkg.Path() && from.c.pkg.Path() != to.c.pkg.Path() {
			if !obj.Exported() {
				return nil, fmt.Errorf("it uses %s, which package %s doesn't export", obj.Name(), from.c.pkg.Name())
			}
			if obj.Parent() == from.c.pkg.Scope() && !isSel[id] {
				p.write(in.qual(to, from.c.pkg.Path(), from.c.pkg.Name(), p))
			}
		}
		declaredInside := false
		if obj != nil && obj.Pos().IsValid() && from.tf.Base() <= int(obj.Pos()) && int(obj.Pos()) <= from.tf.Base()+from.tf.Size() {
			o := from.off(obj.Pos())
			declaredInside = o >= s && o < e
		}
		if obj != nil && !declaredInside {
			if k := in.keys.key(obj, from.c); k != "" {
				p.refs = append(p.refs, refAt{at: len(p.s), name: id.Name, key: k})
			}
		}
		p.write(id.Name)
	}
	lines(e)
	return p, nil
}

// ---- Variables and constants ----

type valueDecl struct {
	obj      types.Object
	sf       *srcFile
	id       *ast.Ident
	init     ast.Expr
	typ      ast.Expr // the declared type, if any
	stmt     ast.Node // the AssignStmt, or the ValueSpec
	gen      *ast.GenDecl
	index    int // of the name in stmt
	fn       *ast.FuncDecl
	constant bool // init is a constant whose type the variable fixes
}

func (in *inliner) valueDecl(s *site, obj types.Object) (*valueDecl, error) {
	info := s.sf.c.info
	if o := info.Defs[s.id]; o != nil {
		obj = o // as this check sees it
	}
	vd := &valueDecl{obj: obj, sf: s.sf, id: s.id}
	for _, n := range s.path {
		if f, ok := n.(*ast.FuncDecl); ok {
			vd.fn = f
		}
		if g, ok := n.(*ast.GenDecl); ok {
			vd.gen = g
		}
	}
	parent := s.path[len(s.path)-2]
	switch p := parent.(type) {
	case *ast.AssignStmt:
		if p.Tok != token.DEFINE {
			return nil, fmt.Errorf("%s has no single value to inline", obj.Name())
		}
		for i, l := range p.Lhs {
			if l == s.id {
				vd.index = i
			}
		}
		if len(p.Lhs) != len(p.Rhs) {
			return nil, fmt.Errorf("%s's value comes from a call with several results", obj.Name())
		}
		vd.init, vd.stmt = p.Rhs[vd.index], p
	case *ast.ValueSpec:
		for i, n := range p.Names {
			if n == s.id {
				vd.index = i
			}
		}
		switch {
		case len(p.Values) == 0 && vd.gen != nil && vd.gen.Tok == token.CONST:
			return nil, fmt.Errorf("%s's value is implied by the constant above it", obj.Name())
		case len(p.Values) == 0:
			return nil, fmt.Errorf("%s has no initial value", obj.Name())
		case len(p.Values) != len(p.Names):
			return nil, fmt.Errorf("%s's value comes from a call with several results", obj.Name())
		}
		vd.init, vd.typ, vd.stmt = p.Values[vd.index], p.Type, p
	case *ast.Field:
		return nil, fmt.Errorf("%s is a parameter or result; only variables with a value can be inlined", obj.Name())
	default:
		return nil, fmt.Errorf("%s has no single value to inline", obj.Name())
	}
	iota := false
	ast.Inspect(vd.init, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == "iota" {
			if c, ok := info.Uses[id].(*types.Const); ok && c.Pkg() == nil {
				iota = true
			}
		}
		return true
	})
	if iota {
		return nil, fmt.Errorf("%s is defined with iota", obj.Name())
	}
	if tv := info.Types[vd.init]; tv.Value != nil && (vd.gen == nil || vd.gen.Tok == token.VAR) {
		vd.constant = true // a variable fixes the constant's type
	}
	return vd, nil
}

// inlineValue replaces the use s with the value.
func (in *inliner) inlineValue(vd *valueDecl, s *site) error {
	from := vd.sf
	p, err := in.transplant(from, from.off(vd.init.Pos()), from.off(vd.init.End()), []ast.Node{vd.init}, s.sf, nil, "", "")
	if err != nil {
		return err
	}
	info := from.c.info
	tv := info.Types[vd.init]
	x := vd.init
	switch {
	case vd.typ != nil && tv.Type != nil && !types.Identical(tv.Type, vd.obj.Type()):
		in.convert(p, vd.obj.Type(), s.sf)
		x = &ast.CallExpr{}
	case vd.constant:
		p.convs = append(p.convs, convAt{start: 0, end: len(p.s), want: vd.obj.Type(), to: s.sf})
	}
	if needParens(x, s.path) {
		parenthesize(p)
	}
	ed := in.add(s.sf, s.at, s.at+len(s.id.Name), p)
	if s == in.caretSite {
		in.caret = ed
	}
	return nil
}

// removeValue deletes the declaration.
func (in *inliner) removeValue(vd *valueDecl) error {
	sf := vd.sf
	src := in.texts[sf.path]
	var start, end int
	repl := ""
	switch st := vd.stmt.(type) {
	case *ast.AssignStmt:
		if len(st.Lhs) == 1 {
			start, end = sf.off(st.Pos()), sf.off(st.End())
			break
		}
		var lhs, rhs []string
		def := false
		for i := range st.Lhs {
			if i == vd.index {
				continue
			}
			lhs = append(lhs, src[sf.off(st.Lhs[i].Pos()):sf.off(st.Lhs[i].End())])
			rhs = append(rhs, src[sf.off(st.Rhs[i].Pos()):sf.off(st.Rhs[i].End())])
			if id, ok := st.Lhs[i].(*ast.Ident); ok && id.Name != "_" && sf.c.info.Defs[id] != nil {
				def = true
			}
		}
		op := " = "
		if def {
			op = " := "
		}
		start, end = sf.off(st.Pos()), sf.off(st.End())
		repl = strings.Join(lhs, ", ") + op + strings.Join(rhs, ", ")
	case *ast.ValueSpec:
		if len(st.Names) > 1 {
			var names, vals []string
			for i := range st.Names {
				if i == vd.index {
					continue
				}
				names = append(names, st.Names[i].Name)
				vals = append(vals, src[sf.off(st.Values[i].Pos()):sf.off(st.Values[i].End())])
			}
			repl = strings.Join(names, ", ")
			if st.Type != nil {
				repl += " " + src[sf.off(st.Type.Pos()):sf.off(st.Type.End())]
			}
			repl += " = " + strings.Join(vals, ", ")
			start, end = sf.off(st.Pos()), sf.off(st.End())
			break
		}
		if vd.gen != nil && len(vd.gen.Specs) == 1 {
			start, end = docStart(src, sf.off(vd.gen.Pos())), sf.off(vd.gen.End())
		} else {
			start, end = docStart(src, sf.off(st.Pos())), sf.off(st.End())
		}
		if le := strings.IndexByte(src[end:], '\n'); le >= 0 && strings.HasPrefix(strings.TrimSpace(src[end:end+le]), "//") {
			end += le // a comment after it
		}
	}
	if repl == "" {
		start, end = wholeLines(src, start, end, vd.fn == nil)
	}
	in.declEdit = in.add(sf, start, end, text(repl))
	return nil
}

// valueWarnings notes when inlining a variable changes when or how often
// its value is computed.
func (in *inliner) valueWarnings(vd *valueDecl, uses []*site, kept bool) {
	info := vd.sf.c.info
	name := vd.obj.Name()
	if !pureExpr(info, vd.init) {
		if n := len(uses) + btoi(kept); n > 1 {
			in.warn = append(in.warn, fmt.Sprintf("%s's value has calls, which would run %d times instead of once", name, n))
		} else if len(uses) == 1 {
			use := uses[0]
			next := nextStmt(vd)
			ok := next != nil && next.Pos() <= use.id.Pos() && use.id.Pos() < next.End()
			if ok {
				for _, n := range use.path {
					switch n.(type) {
					case *ast.ForStmt, *ast.RangeStmt, *ast.FuncLit:
						if n.Pos() >= next.Pos() {
							ok = false
						}
					}
				}
			}
			if !ok {
				in.warn = append(in.warn, fmt.Sprintf("%s's value has calls, which would run at line %d instead of line %d",
					name, use.sf.line(use.id.Pos()), vd.sf.line(vd.init.Pos())))
			}
		}
	}
	// Variables the value reads that change before a use.
	vars := map[types.Object]bool{}
	ast.Inspect(vd.init, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if v, ok := info.Uses[id].(*types.Var); ok && !v.IsField() {
				vars[v] = true
			}
		}
		return true
	})
	if len(vars) == 0 || vd.fn == nil || len(uses) == 0 {
		return
	}
	last := uses[len(uses)-1].id.Pos()
	from := vd.stmt.End()
	var at token.Pos
	ast.Inspect(vd.fn.Body, func(n ast.Node) bool {
		if n == nil || at.IsValid() {
			return false
		}
		if n.End() < from || n.Pos() > last {
			return n.Pos() <= last && n.End() >= from
		}
		if n.Pos() >= from && modifies(info, n, vars) {
			at = n.Pos()
		}
		return true
	})
	if at.IsValid() {
		in.warn = append(in.warn, fmt.Sprintf("line %d changes a variable %s's value reads, before %s is used", vd.sf.line(at), name, name))
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nextStmt(vd *valueDecl) ast.Stmt {
	st, ok := vd.stmt.(ast.Stmt)
	if !ok {
		if vd.gen == nil {
			return nil
		}
		st = nil
	}
	var found ast.Stmt
	ast.Inspect(vd.fn.Body, func(n ast.Node) bool {
		var list []ast.Stmt
		switch b := n.(type) {
		case *ast.BlockStmt:
			list = b.List
		case *ast.CaseClause:
			list = b.Body
		case *ast.CommClause:
			list = b.Body
		}
		for i, s := range list {
			match := s == st
			if ds, ok := s.(*ast.DeclStmt); ok && ds.Decl == vd.gen {
				match = true
			}
			if match && i+1 < len(list) {
				found = list[i+1]
			}
		}
		return found == nil
	})
	return found
}

// changedUse reports whether the use at the end of path assigns the
// variable, part of it, or its address.
func changedUse(info *types.Info, path []ast.Node) bool {
	i := len(path) - 1
	child := path[i]
	for ; i > 0; i-- {
		switch x := path[i-1].(type) {
		case *ast.ParenExpr:
		case *ast.SelectorExpr:
			if x.X != child {
				return false
			}
			if sel := info.Selections[x]; sel != nil && sel.Kind() == types.MethodVal {
				if sig, ok := sel.Obj().Type().(*types.Signature); ok && sig.Recv() != nil && isPointer(sig.Recv().Type()) && !isPointer(info.Types[x.X].Type) {
					return true
				}
				return false
			}
			if isPointer(info.Types[x.X].Type) {
				return false
			}
		case *ast.IndexExpr:
			if x.X != child || !isArray(info.Types[x.X].Type) {
				return false
			}
		case *ast.SliceExpr:
			return x.X == child && isArray(info.Types[x.X].Type)
		case *ast.AssignStmt:
			for _, l := range x.Lhs {
				if l == child {
					return true
				}
			}
			return false
		case *ast.IncDecStmt:
			return true
		case *ast.UnaryExpr:
			return x.Op == token.AND
		case *ast.RangeStmt:
			return x.Key == child || x.Value == child
		default:
			return false
		}
		child = path[i-1]
	}
	return false
}

// ---- Functions and methods ----

type callee struct {
	sf       *srcFile
	decl     *ast.FuncDecl
	fn       *types.Func
	sig      *types.Signature
	params   []*types.Var // the receiver first, for a method
	uses     map[*types.Var][]*ast.Ident
	assigned map[*types.Var]bool
	inLit    map[*types.Var]bool // used in a function literal or loop
	locals   []types.Object      // declared in the body, in order
	stmts    []ast.Stmt          // before the final return
	results  []ast.Expr          // the final return's
	pure     bool                // no calls anywhere in the body
	indent   string              // of the body's statements
}

func (in *inliner) callee(s *site, fn *types.Func) (*callee, error) {
	var fd *ast.FuncDecl
	for _, n := range s.path {
		if f, ok := n.(*ast.FuncDecl); ok && f.Name == s.id {
			fd = f
		}
	}
	if fd == nil {
		return nil, fmt.Errorf("the declaration of %s could not be read", fn.Name())
	}
	if fd.Body == nil {
		return nil, fmt.Errorf("%s has no body", fn.Name())
	}
	// The function as this check sees it.
	if f, ok := s.sf.c.info.Defs[fd.Name].(*types.Func); ok {
		fn = f
	}
	sig := fn.Type().(*types.Signature)
	if sig.TypeParams().Len() > 0 || sig.RecvTypeParams().Len() > 0 {
		return nil, fmt.Errorf("%s is generic; generic functions cannot be inlined yet", fn.Name())
	}
	for i := 0; i < sig.Results().Len(); i++ {
		if n := sig.Results().At(i).Name(); n != "" && n != "_" {
			return nil, fmt.Errorf("%s has named results", fn.Name())
		}
	}
	info := s.sf.c.info
	ce := &callee{sf: s.sf, decl: fd, fn: fn, sig: sig, uses: map[*types.Var][]*ast.Ident{},
		assigned: map[*types.Var]bool{}, inLit: map[*types.Var]bool{}}
	if sig.Recv() != nil {
		ce.params = append(ce.params, sig.Recv())
	}
	for i := 0; i < sig.Params().Len(); i++ {
		ce.params = append(ce.params, sig.Params().At(i))
	}
	isParam := map[types.Object]bool{}
	for _, p := range ce.params {
		isParam[p] = true
	}

	// What the body does.
	var bad error
	list := fd.Body.List
	var walk func(n ast.Node, path []ast.Node, lit, loop bool)
	walk = func(n ast.Node, path []ast.Node, lit, loop bool) {
		if n == nil || bad != nil {
			return
		}
		path = append(path, n)
		switch x := n.(type) {
		case *ast.FuncLit:
			lit = true
		case *ast.ForStmt, *ast.RangeStmt:
			loop = true
		case *ast.DeferStmt:
			if !lit {
				bad = fmt.Errorf("%s has a defer statement, which would run when the caller returns", fn.Name())
			}
		case *ast.LabeledStmt:
			bad = fmt.Errorf("%s has labels", fn.Name())
		case *ast.ReturnStmt:
			if !lit && (len(list) == 0 || ast.Node(list[len(list)-1]) != n) {
				bad = fmt.Errorf("%s returns from more than one place", fn.Name())
			}
		case *ast.CallExpr:
			if id, ok := ast.Unparen(x.Fun).(*ast.Ident); ok && id.Name == "recover" {
				if b, ok := info.Uses[id].(*types.Builtin); ok && b != nil {
					bad = fmt.Errorf("%s calls recover", fn.Name())
				}
			}
		case *ast.Ident:
			o := info.Uses[x]
			if o == types.Object(fn) {
				bad = fmt.Errorf("%s calls itself", fn.Name())
			}
			if v, ok := o.(*types.Var); ok && isParam[v] {
				ce.uses[v] = append(ce.uses[v], x)
				if changedUse(info, path) {
					ce.assigned[v] = true
				}
				if lit || loop {
					ce.inLit[v] = true
				}
			}
			if d := info.Defs[x]; d != nil && !isParam[d] {
				ce.locals = append(ce.locals, d)
			}
		}
		ast.Inspect(n, func(c ast.Node) bool {
			if c == n {
				return true
			}
			walk(c, path, lit, loop)
			return false
		})
	}
	walk(fd.Body, nil, false, false)
	if bad != nil {
		return nil, bad
	}
	if n := len(list); n > 0 {
		if r, ok := list[n-1].(*ast.ReturnStmt); ok {
			ce.stmts, ce.results = list[:n-1], r.Results
		} else {
			ce.stmts = list
		}
	}
	if sig.Results().Len() > 0 && ce.results == nil {
		return nil, fmt.Errorf("%s doesn't end with a return statement", fn.Name())
	}
	ce.pure = len(ce.stmts) == 0
	for _, r := range ce.results {
		if !pureExpr(info, r) {
			ce.pure = false
		}
	}
	if len(list) > 0 {
		src := in.texts[s.sf.path]
		at := s.sf.off(list[0].Pos())
		ls := strings.LastIndexByte(src[:at], '\n') + 1
		if strings.TrimSpace(src[ls:at]) == "" {
			ce.indent = src[ls:at]
		}
	}
	return ce, nil
}

// arg is a value passed for a parameter.
type arg struct {
	p     *piece
	x     ast.Expr // nil for a variadic list
	typ   types.Type
	pure  bool
	cheap bool // a name or constant: as good to repeat as to store
	untyp bool // an untyped constant
}

// inlineCall replaces the call at s with the function's body.
func (in *inliner) inlineCall(ce *callee, s *site, all []*site) error {
	sf := s.sf
	info := sf.c.info
	src := in.texts[sf.path]
	name := ce.fn.Name()

	// The call.
	k := len(s.path) - 1
	var fun ast.Node = s.id
	if sel, ok := s.path[k-1].(*ast.SelectorExpr); ok && sel.Sel == s.id {
		fun, k = sel, k-1
	}
	for k > 0 {
		if _, ok := s.path[k-1].(*ast.ParenExpr); !ok {
			break
		}
		k--
		fun = s.path[k]
	}
	call, ok := s.path[k-1].(*ast.CallExpr)
	if !ok || call.Fun != fun {
		return fmt.Errorf("%s is used as a value there", name)
	}
	callPath := s.path[:k]
	for _, o := range all {
		if o != s && o.sf == sf {
			if oc := callOf(o); oc != nil && oc != call && oc.Pos() <= call.Pos() && call.End() <= oc.End() {
				return fmt.Errorf("the call is inside the arguments of another call to %s", name)
			}
		}
	}
	switch callPath[len(callPath)-2].(type) {
	case *ast.GoStmt:
		return errors.New("the call is a go statement")
	case *ast.DeferStmt:
		return errors.New("the call is a defer statement")
	}

	// The arguments, the receiver first.
	argText := func(x ast.Expr) (*piece, error) {
		return in.transplant(sf, sf.off(x.Pos()), sf.off(x.End()), []ast.Node{x}, sf, nil, "", "")
	}
	var args []arg
	callArgs := call.Args
	if ce.sig.Recv() != nil {
		var recv arg
		se, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		selection := info.Selections[se]
		switch {
		case se != nil && selection != nil && selection.Kind() == types.MethodVal:
			p, err := argText(se.X)
			if err != nil {
				return err
			}
			t := info.Types[se.X].Type
			idx := selection.Index()
			for _, i := range idx[:len(idx)-1] {
				st, ok := derefType(t).Underlying().(*types.Struct)
				if !ok {
					return errors.New("the method is promoted in a way that cannot be followed")
				}
				f := st.Field(i)
				if !f.Exported() && f.Pkg().Path() != sf.c.pkg.Path() {
					return fmt.Errorf("the method is promoted through %s, which package %s doesn't export", f.Name(), f.Pkg().Name())
				}
				p.write("." + f.Name())
				t = f.Type()
			}
			want := ce.sig.Recv().Type()
			switch {
			case types.Identical(t, want):
			case isPointer(want) && types.Identical(want.(*types.Pointer).Elem(), t):
				p.wrap(0, 0, "&", "")
				t = want
			case isPointer(t) && types.Identical(t.(*types.Pointer).Elem(), want):
				p.wrap(0, 0, "*", "")
				t = want
			}
			recv = arg{p: p, x: se.X, typ: t, pure: pureExpr(info, se.X), cheap: cheapExpr(info, se.X) && len(idx) == 1}
			if len(idx) > 1 || p.s != src[sf.off(se.X.Pos()):sf.off(se.X.End())] {
				recv.x = nil // no longer the expression it was
			}
		case se != nil && selection != nil && selection.Kind() == types.MethodExpr:
			if len(callArgs) == 0 {
				return errors.New("the call has no receiver")
			}
			p, err := argText(callArgs[0])
			if err != nil {
				return err
			}
			recv = arg{p: p, x: callArgs[0], typ: info.Types[callArgs[0]].Type, pure: pureExpr(info, callArgs[0]), cheap: cheapExpr(info, callArgs[0])}
			callArgs = callArgs[1:]
		default:
			return fmt.Errorf("%s is used as a value there", name)
		}
		args = append(args, recv)
	}
	np := ce.sig.Params().Len()
	if len(callArgs) == 1 && np > 1 {
		if _, multi := info.Types[callArgs[0]].Type.(*types.Tuple); multi {
			return errors.New("its arguments come from a call with several results")
		}
	}
	for i, x := range callArgs {
		if ce.sig.Variadic() && !call.Ellipsis.IsValid() && i >= np-1 {
			break
		}
		p, err := argText(x)
		if err != nil {
			return err
		}
		tv := info.Types[x]
		args = append(args, arg{p: p, x: x, typ: tv.Type, pure: pureExpr(info, x), cheap: cheapExpr(info, x), untyp: untypedConst(info, x)})
	}
	if ce.sig.Variadic() && !call.Ellipsis.IsValid() {
		vt := ce.sig.Params().At(np - 1).Type()
		extra := callArgs[min(np-1, len(callArgs)):]
		a := arg{typ: vt, pure: true}
		if len(extra) == 0 {
			a.p, a.cheap = text("nil"), true
		} else {
			a.p = &piece{}
			a.p.write(in.typeText(vt, sf, a.p) + "{")
			for i, x := range extra {
				q, err := argText(x)
				if err != nil {
					return err
				}
				if i > 0 {
					a.p.write(", ")
				}
				a.p.add(q)
				if !pureExpr(info, x) {
					a.pure = false
				}
			}
			a.p.write("}")
			a.pure = false // a new slice each time
		}
		args = append(args, a)
	}
	if len(args) != len(ce.params) {
		return errors.New("the call's arguments could not be matched to the parameters")
	}

	// Names the inlined code must not declare.
	avoid := map[string]bool{}
	for sc := sf.c.pkg.Scope().Innermost(call.Pos()); sc != nil && sc != types.Universe; sc = sc.Parent() {
		for _, n := range sc.Names() {
			avoid[n] = true
		}
	}
	var encl ast.Node
	for _, n := range callPath {
		if _, ok := n.(*ast.FuncDecl); ok {
			encl = n
		}
	}
	if encl != nil {
		for id, o := range info.Defs {
			if o != nil && encl.Pos() <= id.Pos() && id.Pos() < encl.End() {
				avoid[id.Name] = true
			}
		}
	}
	for _, x := range call.Args {
		ast.Inspect(x, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				avoid[id.Name] = true
			}
			return true
		})
	}
	if in.taken[encl] == nil {
		in.taken[encl] = map[string]bool{}
	}
	for n := range in.taken[encl] {
		avoid[n] = true
	}
	fresh := func(n string) string {
		if n == "_" {
			return n
		}
		c := n
		for i := 2; avoid[c]; i++ {
			c = n + strconv.Itoa(i)
		}
		avoid[c] = true
		in.taken[encl][c] = true
		return c
	}

	// Each parameter is either replaced by its argument or declared.
	cinfo := ce.sf.c.info
	subst := map[types.Object]*arg{}
	names := map[types.Object]string{}
	var preludes []*piece
	for i, v := range ce.params {
		a := &args[i]
		uses := len(ce.uses[v])
		if v.Name() == "" || v.Name() == "_" {
			uses = 0
		}
		otherPure := true
		for j := range args {
			if j != i && !args[j].pure {
				otherPure = false
			}
		}
		safeOnce := uses == 1 && !ce.inLit[v] && ce.pure && otherPure && len(ce.stmts) == 0 && !shortCircuited(ce, ce.uses[v][0])
		switch {
		case ce.assigned[v] || ce.inLit[v] && !(a.cheap && a.pure && a.untyp):
			names[v] = fresh(v.Name())
			preludes = append(preludes, in.declare(names[v], a, v.Type(), sf))
		case uses == 0:
			if !a.pure {
				q := text("_ = ")
				q.add(a.p)
				preludes = append(preludes, q)
			}
		case a.pure && (a.cheap || uses == 1), !a.pure && safeOnce:
			subst[v] = a
		default:
			names[v] = fresh(v.Name())
			preludes = append(preludes, in.declare(names[v], a, v.Type(), sf))
		}
	}
	for _, o := range ce.locals {
		if _, done := names[o]; !done {
			names[o] = fresh(o.Name())
		}
	}
	local := func(id *ast.Ident, o types.Object) (*piece, bool) {
		if o == nil {
			return nil, false
		}
		if a := subst[o]; a != nil {
			q := &piece{}
			q.add(a.p)
			if a.untyp {
				q.convs = append(q.convs, convAt{start: 0, end: len(q.s), want: o.Type(), to: sf})
			} else if a.typ != nil && !types.Identical(a.typ, o.Type()) {
				in.convert(q, o.Type(), sf)
				return q, true
			}
			x := a.x
			if x == nil {
				x = &ast.UnaryExpr{}
			}
			cp := pathTo(ce.sf.f, ce.sf.off, ce.sf.off(id.Pos()), ce.sf.off(id.End()))
			if needParens(x, cp) {
				parenthesize(q)
			}
			return q, true
		}
		if n, ok := names[o]; ok {
			return text(n), true
		}
		return nil, false
	}

	// The statement the call is in, and its indentation.
	parent := callPath[len(callPath)-2]
	es, isStmt := parent.(*ast.ExprStmt)
	t := &varTarget{chk: sf.c, off: sf.off, src: src, path: callPath, expr: call, what: "the call"}
	if isStmt {
		t.path = callPath[:len(callPath)-1]
	}
	var stmt ast.Stmt
	var ind string
	atLineStart := true
	needStmt := isStmt || len(preludes) > 0 || len(ce.stmts) > 0
	if needStmt {
		if isStmt {
			if err := placeStmt(t, es); err != nil {
				return err
			}
		} else if err := t.place(); err != nil {
			return err
		}
		stmt = t.stmt
		at := sf.off(stmt.Pos())
		ls := strings.LastIndexByte(src[:at], '\n') + 1
		ind = src[ls:at]
		if strings.TrimSpace(ind) != "" {
			ind, atLineStart = leadingSpace(src[ls:at]), false
		}
	}
	body := &piece{}
	if len(ce.stmts) > 0 {
		cs, cf := ce.sf, ce.stmts
		q, err := in.transplant(cs, cs.off(cf[0].Pos()), cs.off(cf[len(cf)-1].End()), stmtNodes(cf), sf, local, ce.indent, ind)
		if err != nil {
			return err
		}
		body = q
	}
	var res []*piece
	for i, r := range ce.results {
		q, err := in.transplant(ce.sf, ce.sf.off(r.Pos()), ce.sf.off(r.End()), []ast.Node{r}, sf, local, ce.indent, ind)
		if err != nil {
			return err
		}
		x := r
		if len(ce.results) == ce.sig.Results().Len() {
			want := ce.sig.Results().At(i).Type()
			rt := cinfo.Types[r]
			switch {
			case untypedConst(cinfo, r):
				q.convs = append(q.convs, convAt{start: 0, end: len(q.s), want: want, to: sf})
			case rt.Type != nil && !rt.IsNil() && !types.Identical(rt.Type, want):
				in.convert(q, want, sf)
				x = &ast.CallExpr{}
			case rt.IsNil():
				in.convert(q, want, sf)
				x = &ast.CallExpr{}
			}
		}
		res = append(res, &piece{})
		res[i].add(q)
		if len(ce.results) == 1 && !isStmt && needParens(x, callPath) {
			parenthesize(res[i])
		}
	}
	if ce.sig.Results().Len() > 1 && len(ce.results) > 1 && !isStmt {
		ok := false
		switch p := parent.(type) {
		case *ast.AssignStmt:
			ok = len(p.Rhs) == 1
		case *ast.ReturnStmt:
			ok = len(p.Results) == 1
		case *ast.ValueSpec:
			ok = len(p.Values) == 1
		}
		if !ok {
			return fmt.Errorf("%s's results are passed straight to another call", name)
		}
	}

	// The statements before, in order.
	joined := &piece{}
	sep := "\n" + ind
	if !atLineStart {
		sep = "; "
	}
	addStmt := func(q *piece) {
		if q == nil || strings.TrimSpace(q.s) == "" {
			return
		}
		if joined.s != "" {
			joined.write(sep)
		}
		joined.add(q)
	}
	for _, q := range preludes {
		addStmt(q)
	}
	addStmt(body)

	if isStmt {
		// The call is a statement: it becomes the statements.
		usedResult := false
		for _, r := range ce.results {
			if !pureExpr(cinfo, r) {
				usedResult = true // its calls must still run
			}
		}
		if len(res) > 0 && usedResult {
			last := &piece{}
			r := ce.results
			if len(r) == 1 && isCallOrRecv(r[0]) {
				last.add(res[0])
			} else {
				n := ce.sig.Results().Len()
				last.write(strings.TrimSuffix(strings.Repeat("_, ", n), ", ") + " = ")
				for i, q := range res {
					if i > 0 {
						last.write(", ")
					}
					last.add(q)
				}
			}
			addStmt(last)
		}
		start, end := sf.off(es.Pos()), sf.off(es.End())
		if joined.s == "" {
			start, end = wholeLines(src, start, end, false)
		}
		if ed := in.add(sf, start, end, joined); s == in.caretSite {
			in.caret = ed
		}
		return nil
	}
	if joined.s != "" {
		joined.write(sep)
		in.add(sf, sf.off(stmt.Pos()), sf.off(stmt.Pos()), joined)
		inlined := map[*ast.CallExpr]bool{}
		for _, o := range all {
			if o.sf == sf {
				if c := callOf(o); c != nil {
					inlined[c] = true
				}
			}
		}
		in.orderWarning(sf, stmt, call, inlined)
	}
	out := &piece{}
	for i, q := range res {
		if i > 0 {
			out.write(", ")
		}
		out.add(q)
	}
	if ed := in.add(sf, sf.off(call.Pos()), sf.off(call.End()), out); s == in.caretSite {
		in.caret = ed
	}
	return nil
}

// declare writes `name := value`, or `var name T = value` when the value
// alone would have another type.
func (in *inliner) declare(name string, a *arg, t types.Type, to *srcFile) *piece {
	q := &piece{}
	if a.untyp || a.typ == nil || !types.Identical(a.typ, t) || a.x == nil && a.p.s == "nil" {
		if a.untyp && a.x != nil && types.Identical(defaultLitType(a.x), t) {
			q.write(name + " := ")
		} else {
			q.write("var " + name + " " + in.typeText(t, to, q) + " = ")
		}
	} else {
		q.write(name + " := ")
	}
	q.add(a.p)
	return q
}

// orderWarning notes calls in stmt that ran before the inlined call and
// now run after the statements put before stmt.
func (in *inliner) orderWarning(sf *srcFile, stmt ast.Stmt, call *ast.CallExpr, inlined map[*ast.CallExpr]bool) {
	info := sf.c.info
	var earlier bool
	ast.Inspect(stmt, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok || earlier {
			return !earlier
		}
		if c.End() <= call.Pos() && !inlined[c] && !info.Types[c.Fun].IsType() && !pureExpr(info, c) {
			earlier = true
		}
		return true
	})
	if earlier {
		in.warn = append(in.warn, fmt.Sprintf("%s:%d: the inlined statements would run before the calls that come earlier on the line",
			filepath.Base(sf.path), sf.line(stmt.Pos())))
	}
}

// removeFunc deletes the function's declaration and its comment.
func (in *inliner) removeFunc(ce *callee) error {
	sf := ce.sf
	src := in.texts[sf.path]
	start, end := docStart(src, sf.off(ce.decl.Pos())), sf.off(ce.decl.End())
	start, end = wholeLines(src, start, end, true)
	in.declEdit = in.add(sf, start, end, text(""))
	return nil
}

// placeStmt checks that the statement es can be replaced by statements.
func placeStmt(t *varTarget, es *ast.ExprStmt) error {
	for i := len(t.path) - 2; i >= 0; i-- {
		var list []ast.Stmt
		switch c := t.path[i].(type) {
		case *ast.BlockStmt:
			list = c.List
		case *ast.CaseClause:
			list = c.Body
		case *ast.CommClause:
			list = c.Body
		default:
			continue
		}
		if containsStmt(list, es) {
			t.stmt, t.list = es, list
			return nil
		}
		break
	}
	return errors.New("the call is not a statement of its own block")
}

func callOf(s *site) *ast.CallExpr {
	k := len(s.path) - 1
	var fun ast.Node = s.id
	if k > 0 {
		if sel, ok := s.path[k-1].(*ast.SelectorExpr); ok && sel.Sel == s.id {
			fun, k = sel, k-1
		}
	}
	for k > 0 {
		if _, ok := s.path[k-1].(*ast.ParenExpr); !ok {
			break
		}
		k--
		fun = s.path[k]
	}
	if k > 0 {
		if c, ok := s.path[k-1].(*ast.CallExpr); ok && c.Fun == fun {
			return c
		}
	}
	return nil
}

func shortCircuited(ce *callee, id *ast.Ident) bool {
	path := pathTo(ce.decl, ce.sf.off, ce.sf.off(id.Pos()), ce.sf.off(id.End()))
	for i := 1; i < len(path); i++ {
		if b, ok := path[i-1].(*ast.BinaryExpr); ok && (b.Op == token.LAND || b.Op == token.LOR) && b.Y == path[i] {
			return true
		}
	}
	return false
}

func stmtNodes(list []ast.Stmt) []ast.Node {
	out := make([]ast.Node, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}

func isCallOrRecv(x ast.Expr) bool {
	switch v := ast.Unparen(x).(type) {
	case *ast.CallExpr:
		return true
	case *ast.UnaryExpr:
		return v.Op == token.ARROW
	}
	return false
}

func derefType(t types.Type) types.Type {
	if p, ok := t.Underlying().(*types.Pointer); ok {
		return p.Elem()
	}
	return t
}

// ---- Expressions ----

// pureExpr reports whether evaluating x twice, or later, gives the same
// result: it has no calls but conversions and a few builtins, no receives,
// and makes no new slices or maps.
func pureExpr(info *types.Info, x ast.Expr) bool {
	pure := true
	ast.Inspect(x, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.CallExpr:
			if info.Types[v.Fun].IsType() {
				break
			}
			if id, ok := ast.Unparen(v.Fun).(*ast.Ident); ok {
				if _, b := info.Uses[id].(*types.Builtin); b {
					switch id.Name {
					case "len", "cap", "min", "max", "real", "imag", "complex":
						return pure
					}
				}
			}
			pure = false
		case *ast.UnaryExpr:
			if v.Op == token.ARROW {
				pure = false
			}
			if v.Op == token.AND {
				if _, lit := ast.Unparen(v.X).(*ast.CompositeLit); lit {
					pure = false
				}
			}
		case *ast.FuncLit:
			pure = false
		case *ast.CompositeLit:
			if t := info.Types[v].Type; t != nil {
				switch t.Underlying().(type) {
				case *types.Slice, *types.Map:
					pure = false
				}
			}
		}
		return pure
	})
	return pure
}

// cheapExpr reports whether x is a name, a constant, or a field or element
// of one.
func cheapExpr(info *types.Info, x ast.Expr) bool {
	if tv, ok := info.Types[x]; ok && (tv.Value != nil || tv.IsNil()) {
		return true
	}
	switch v := ast.Unparen(x).(type) {
	case *ast.Ident, *ast.BasicLit:
		return true
	case *ast.SelectorExpr:
		return cheapExpr(info, v.X)
	case *ast.IndexExpr:
		return cheapExpr(info, v.X) && cheapExpr(info, v.Index)
	case *ast.UnaryExpr:
		return v.Op == token.AND && cheapExpr(info, v.X)
	}
	return false
}

// untypedConst reports whether x is an untyped constant, whose type comes
// from where it is used.
func untypedConst(info *types.Info, x ast.Expr) bool {
	switch v := ast.Unparen(x).(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		c, ok := info.Uses[v].(*types.Const)
		if !ok {
			return false
		}
		b, ok := c.Type().(*types.Basic)
		return ok && b.Info()&types.IsUntyped != 0
	case *ast.UnaryExpr:
		return untypedConst(info, v.X)
	case *ast.BinaryExpr:
		return untypedConst(info, v.X) && untypedConst(info, v.Y)
	}
	return false
}

// defaultLitType is the type an untyped constant gets by default.
func defaultLitType(x ast.Expr) types.Type {
	switch v := ast.Unparen(x).(type) {
	case *ast.BasicLit:
		switch v.Kind {
		case token.INT:
			return types.Typ[types.Int]
		case token.FLOAT:
			return types.Typ[types.Float64]
		case token.IMAG:
			return types.Typ[types.Complex128]
		case token.CHAR:
			return types.Typ[types.Rune]
		case token.STRING:
			return types.Typ[types.String]
		}
	case *ast.UnaryExpr:
		return defaultLitType(v.X)
	}
	return nil
}

// needParens reports whether x needs parentheses where the last node of
// path is.
func needParens(x ast.Expr, path []ast.Node) bool {
	if len(path) < 2 {
		return false
	}
	child, parent := path[len(path)-1], path[len(path)-2]
	switch v := x.(type) {
	case *ast.BinaryExpr:
		switch p := parent.(type) {
		case *ast.SelectorExpr, *ast.IndexExpr, *ast.IndexListExpr, *ast.SliceExpr, *ast.TypeAssertExpr, *ast.StarExpr, *ast.UnaryExpr:
			return true
		case *ast.CallExpr:
			return p.Fun == child
		case *ast.BinaryExpr:
			if v.Op.Precedence() < p.Op.Precedence() {
				return true
			}
			return v.Op.Precedence() == p.Op.Precedence() && p.Y == child
		}
	case *ast.UnaryExpr, *ast.StarExpr:
		switch p := parent.(type) {
		case *ast.SelectorExpr, *ast.IndexExpr, *ast.IndexListExpr, *ast.SliceExpr, *ast.TypeAssertExpr, *ast.UnaryExpr, *ast.StarExpr:
			return true
		case *ast.CallExpr:
			return p.Fun == child
		}
	case *ast.CompositeLit:
		if _, named := v.Type.(*ast.Ident); !named {
			if _, sel := v.Type.(*ast.SelectorExpr); !sel {
				return false
			}
		}
		// T{...} in an if, for or switch header reads as the block.
		for i := len(path) - 2; i >= 0; i-- {
			switch s := path[i].(type) {
			case *ast.IfStmt:
				return s.Body != path[i+1]
			case *ast.ForStmt:
				return s.Body != path[i+1]
			case *ast.SwitchStmt:
				return s.Body != path[i+1]
			case *ast.RangeStmt:
				return s.Body != path[i+1]
			case *ast.BlockStmt, *ast.FuncLit:
				return false
			}
		}
	}
	return false
}

// wholeLines widens start..end to whole lines when nothing else is on them,
// and, with blank, takes a blank line next to them too.
func wholeLines(src string, start, end int, blank bool) (int, int) {
	ls := strings.LastIndexByte(src[:start], '\n') + 1
	le := strings.IndexByte(src[end:], '\n')
	if le < 0 {
		le = len(src)
	} else {
		le += end
	}
	if strings.TrimSpace(src[ls:start]) != "" || strings.TrimSpace(src[end:le]) != "" {
		return start, end
	}
	start, end = ls, min(le+1, len(src))
	if blank {
		if nl := strings.IndexByte(src[end:], '\n'); nl >= 0 && strings.TrimSpace(src[end:end+nl]) == "" {
			end += nl + 1
		} else if start > 0 {
			pl := strings.LastIndexByte(src[:start-1], '\n') + 1
			if strings.TrimSpace(src[pl:start-1]) == "" {
				start = pl
			}
		}
	}
	return start, end
}

// docStart moves start, a declaration's, to the comment lines right above
// it (the files are parsed without comments).
func docStart(src string, start int) int {
	ls := strings.LastIndexByte(src[:start], '\n') + 1
	if strings.TrimSpace(src[ls:start]) != "" {
		return start
	}
	for ls > 0 {
		pl := strings.LastIndexByte(src[:ls-1], '\n') + 1
		if !strings.HasPrefix(strings.TrimSpace(src[pl:ls-1]), "//") {
			break
		}
		ls = pl
	}
	if ls < start && strings.HasPrefix(strings.TrimSpace(src[ls:start]), "//") {
		return ls
	}
	return start
}

// gofmt formats the edited files that were formatted before, so that the
// inlined code reads as if written there, and moves the caret with them.
func (in *inliner) gofmt(plan *EditPlan) {
	for path, out := range in.out {
		orig := in.texts[path]
		if f, err := format.Source([]byte(orig)); err != nil || string(f) != orig {
			continue
		}
		f, err := format.Source([]byte(out))
		if err != nil || string(f) == out {
			continue
		}
		formatted := string(f)
		if path == plan.CaretPath {
			plan.CaretAt = sameSpot(out, formatted, plan.CaretAt)
		}
		// One edit from the first difference to the last.
		a, b := 0, 0
		for a < len(orig) && a < len(formatted) && orig[a] == formatted[a] {
			a++
		}
		for b < len(orig)-a && b < len(formatted)-a && orig[len(orig)-1-b] == formatted[len(formatted)-1-b] {
			b++
		}
		in.final[path] = []TextEdit{{Start: a, End: len(orig) - b, New: formatted[a : len(formatted)-b]}}
		in.out[path] = formatted
	}
}

// sameSpot finds off of a in b, which differs from a only in spaces.
func sameSpot(a, b string, off int) int {
	n := 0
	for i := 0; i < off && i < len(a); i++ {
		if !isSpace(a[i]) {
			n++
		}
	}
	j := 0
	for ; j < len(b) && n > 0; j++ {
		if !isSpace(b[j]) {
			n--
		}
	}
	for j < len(b) && isSpace(b[j]) && off < len(a) && !isSpace(a[off]) {
		j++
	}
	return j
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ---- Finishing ----

// finish turns the edits into each file's edited text: it adds the imports
// the new text needs and removes those it no longer uses.
func (in *inliner) finish() error {
	in.out, in.final = map[string]string{}, map[string][]TextEdit{}
	for path, eds := range in.edits {
		sf := in.files[path]
		src := in.texts[path]
		all := append([]*iedit(nil), eds...)
		sort.SliceStable(all, func(i, j int) bool {
			if all[i].start != all[j].start {
				return all[i].start < all[j].start
			}
			return all[i].end-all[i].start < all[j].end-all[j].start
		})
		// Imports no longer used.
		used := map[string]bool{}
		for _, ed := range all {
			for p := range ed.p.pkgs {
				used[p] = true
			}
		}
		var extra []*iedit
		removed := map[*ast.GenDecl]int{}
		var gone [][2]int
		for _, spec := range sf.f.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil || spec.Name != nil && (spec.Name.Name == "_" || spec.Name.Name == ".") || used[path] {
				continue
			}
			o := sf.c.info.Implicits[spec]
			if spec.Name != nil {
				o = sf.c.info.Defs[spec.Name]
			}
			if o == nil {
				continue
			}
			n, inside := 0, true
			for id, u := range sf.c.info.Uses {
				if u != o {
					continue
				}
				n++
				at := sf.off(id.Pos())
				covered := false
				for _, ed := range all {
					if ed.start <= at && at < ed.end {
						covered = true
					}
				}
				if !covered {
					inside = false
				}
			}
			if n == 0 || !inside {
				continue
			}
			gd := genDeclOf(sf.f, spec)
			if gd == nil {
				continue
			}
			removed[gd]++
			gone = append(gone, [2]int{sf.off(spec.Pos()), sf.off(spec.End())})
		}
		for gd, n := range removed {
			if n == len(gd.Specs) {
				s, e := wholeLines(src, sf.off(gd.Pos()), sf.off(gd.End()), false)
				extra = append(extra, &iedit{sf: sf, start: s, end: e, p: text("")})
				continue
			}
			for _, g := range gone {
				if sf.off(gd.Pos()) <= g[0] && g[1] <= sf.off(gd.End()) {
					s, e := wholeLines(src, g[0], g[1], false)
					extra = append(extra, &iedit{sf: sf, start: s, end: e, p: text("")})
				}
			}
		}
		// Imports to add.
		if adds := in.adds[path]; len(adds) > 0 {
			var paths []string
			for p := range adds {
				if _, ok := sf.imports[p]; !ok {
					paths = append(paths, p)
				}
			}
			sort.Strings(paths)
			if len(paths) > 0 {
				spec := func(p string) string {
					n := adds[p]
					if n == importBase(p) {
						return strconv.Quote(p)
					}
					return n + " " + strconv.Quote(p)
				}
				var anchor *ast.GenDecl
				for _, d := range sf.f.Decls {
					if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.IMPORT && removed[gd] < len(gd.Specs) {
						anchor = gd
					}
				}
				switch {
				case anchor != nil && anchor.Lparen.IsValid():
					at := sf.off(anchor.Rparen)
					at = strings.LastIndexByte(src[:at], '\n') + 1
					var b strings.Builder
					for _, p := range paths {
						b.WriteString("\t" + spec(p) + "\n")
					}
					extra = append(extra, &iedit{sf: sf, start: at, end: at, p: text(b.String())})
				case anchor != nil:
					at := sf.off(anchor.End())
					var b strings.Builder
					for _, p := range paths {
						b.WriteString("\nimport " + spec(p))
					}
					extra = append(extra, &iedit{sf: sf, start: at, end: at, p: text(b.String())})
				default:
					at := sf.off(sf.f.Name.End())
					var b strings.Builder
					b.WriteString("\n\nimport (\n")
					for _, p := range paths {
						b.WriteString("\t" + spec(p) + "\n")
					}
					b.WriteString(")")
					extra = append(extra, &iedit{sf: sf, start: at, end: at, p: text(b.String())})
				}
			}
		}
		all = append(all, extra...)
		sort.SliceStable(all, func(i, j int) bool {
			if all[i].start != all[j].start {
				return all[i].start < all[j].start
			}
			return all[i].end-all[i].start < all[j].end-all[j].start
		})
		var b strings.Builder
		last := 0
		var final []TextEdit
		for i, ed := range all {
			if ed.start < last || i > 0 && ed.start < all[i-1].end {
				return fmt.Errorf("the changes to %s overlap", filepath.Base(path))
			}
			b.WriteString(src[last:ed.start])
			ed.newStart = b.Len()
			b.WriteString(ed.p.s)
			last = ed.end
			final = append(final, TextEdit{Start: ed.start, End: ed.end, New: ed.p.s})
		}
		b.WriteString(src[last:])
		in.out[path] = b.String()
		in.final[path] = final
	}
	return nil
}

func genDeclOf(f *ast.File, spec *ast.ImportSpec) *ast.GenDecl {
	for _, d := range f.Decls {
		if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.IMPORT {
			for _, s := range gd.Specs {
				if s == spec {
					return gd
				}
			}
		}
	}
	return nil
}

func importBase(path string) string {
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[i+1:]
	}
	return path
}

// newOffset maps an offset of a file's text to the edited text.
func (in *inliner) newOffset(path string, off int) int {
	d := 0
	for _, ed := range in.final[path] {
		if ed.End <= off {
			d += len(ed.New) - (ed.End - ed.Start)
		} else if ed.Start < off {
			return ed.Start + d
		}
	}
	return off + d
}

// exprIndex maps each file's expressions in checks by their range.
func exprIndex(checks []*checked) map[string]map[[2]int]types.TypeAndValue {
	out := map[string]map[[2]int]types.TypeAndValue{}
	for _, c := range checks {
		for x, tv := range c.info.Types {
			p, e := c.fset.Position(x.Pos()), c.fset.Position(x.End())
			if out[p.Filename] == nil {
				out[p.Filename] = map[[2]int]types.TypeAndValue{}
			}
			out[p.Filename][[2]int{p.Offset, e.Offset}] = tv
		}
	}
	return out
}

// fixConversions wraps inlined constants whose new context would give them
// another type, or compute with them differently, in a conversion to the
// type they had, and reports whether it did.
func (in *inliner) fixConversions(checks []*checked) bool {
	idx := exprIndex(checks)
	fixed := false
	pathKey := func(t types.Type) string {
		return types.TypeString(t, func(p *types.Package) string { return p.Path() })
	}
	final := func(t types.Type) types.Type {
		if b, ok := t.(*types.Basic); ok && b.Info()&types.IsUntyped != 0 {
			return types.Default(t)
		}
		return t
	}
	for path, eds := range in.edits {
		for _, ed := range eds {
			var keep, wrap []convAt
			for _, c := range ed.p.convs {
				start, end := ed.newStart+c.start, ed.newStart+c.end
				tv, ok := idx[path][[2]int{start, end}]
				if !ok || tv.Type == nil {
					keep = append(keep, c)
					continue
				}
				// The largest constant expression the constant is part of.
				outer, os, oe := tv, start, end
				for r, t := range idx[path] {
					if t.Value != nil && r[0] <= start && end <= r[1] && r[1]-r[0] > oe-os {
						outer, os, oe = t, r[0], r[1]
					}
				}
				change := pathKey(final(outer.Type)) != pathKey(c.want)
				if !change && (os != start || oe != end) {
					change = riskyArithmetic(in.out[path][os:oe])
				}
				if change {
					wrap = append(wrap, c)
				} else {
					keep = append(keep, c)
				}
			}
			ed.p.convs = keep
			for i := len(wrap) - 1; i >= 0; i-- {
				c := wrap[i]
				ts := in.typeText(c.want, c.to, ed.p)
				ed.p.wrap(c.start, c.end, ts+"(", ")")
				fixed = true
			}
		}
	}
	return fixed
}

// riskyArithmetic reports whether the constant expression src divides,
// shifts or has a non-integer constant, so that computing it untyped may
// give another result than with typed operands.
func riskyArithmetic(src string) bool {
	var sc scanner.Scanner
	fset := token.NewFileSet()
	sc.Init(fset.AddFile("", -1, len(src)), []byte(src), nil, 0)
	for {
		_, tok, _ := sc.Scan()
		switch tok {
		case token.EOF:
			return false
		case token.QUO, token.REM, token.SHL, token.SHR, token.FLOAT, token.IMAG, token.CHAR, token.STRING:
			return true
		}
	}
}

// checkRefs reports names in the inlined text that would refer to
// something else than where they came from.
func (in *inliner) checkRefs(checks []*checked) []string {
	keys := &keyer{e: in.e, owners: map[*types.Package]map[*types.Var]string{}}
	type at struct {
		path string
		off  int
	}
	uses := map[at]string{}
	for _, c := range checks {
		for id, o := range c.info.Uses {
			p := c.fset.Position(id.Pos())
			if _, edited := in.out[p.Filename]; edited {
				uses[at{p.Filename, p.Offset}] = keys.key(o, c)
			}
		}
	}
	var out []string
	for path, eds := range in.edits {
		for _, ed := range eds {
			for _, r := range ed.p.refs {
				want := r.key
				if strings.HasPrefix(want, "@") {
					i := strings.LastIndexByte(want, ':')
					file := want[1:i]
					off, err := strconv.Atoi(want[i+1:])
					if err != nil {
						continue
					}
					if _, edited := in.out[file]; edited {
						inside := false
						for _, fe := range in.final[file] {
							if fe.Start <= off && off < fe.End {
								inside = true
							}
						}
						if inside {
							continue
						}
						off = in.newOffset(file, off)
					}
					want = "@" + file + ":" + strconv.Itoa(off)
				}
				got, ok := uses[at{path, ed.newStart + r.at}]
				if !ok || got == want {
					continue
				}
				line := strings.Count(in.out[path][:ed.newStart+r.at], "\n") + 1
				out = append(out, fmt.Sprintf("%s:%d: %s would refer to another %s", filepath.Base(path), line, r.name, r.name))
			}
		}
	}
	sort.Strings(out)
	return dedupe(out)
}
