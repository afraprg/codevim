package complete

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/build"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// GoEngine answers completion requests for Go files with the type checker.
// It checks the package being edited from source on every request. Its
// imports (the standard library, the module's own packages and its
// dependencies) are checked once, without function bodies, and kept until
// their files change.
//
// Requests are served one at a time. Locating a dependency runs "go list",
// so they need the go command; without it, only the standard library and
// the package itself are known.
type GoEngine struct {
	mu      sync.Mutex
	imp     *goImporter
	onError func(error) // while set, receives the type checker's errors
	sib     siblings
}

// NewGoEngine returns an engine with nothing loaded yet.
func NewGoEngine() *GoEngine { return &GoEngine{} }

// GoRequest is one completion request.
type GoRequest struct {
	Filename string            // absolute path of the file being edited
	Src      string            // its current text
	Offset   int               // byte offset of the caret in Src
	Overlay  map[string]string // unsaved text of other open Go files, by path
}

// GoResult is the answer to a GoRequest.
type GoResult struct {
	Items  []Item
	Member bool // the caret follows "x." and Items are what x has
	OK     bool // the type checker understood the caret's position
}

// cursorIdent replaces the word being typed while the package is checked,
// so that "x." is a complete selector and the caret's position is known.
const cursorIdent = "codevimˑcaret"

// Limits on the package being edited, so that a request stays fast.
const (
	maxPackageFiles = 300
	maxPackageBytes = 8 << 20
)

// Complete returns the names that can be typed at req.Offset.
func (e *GoEngine) Complete(ctx context.Context, req GoRequest) GoResult {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.imp == nil {
		e.imp = newGoImporter()
	}
	if req.Offset < 0 || req.Offset > len(req.Src) {
		return GoResult{}
	}
	dir := filepath.Dir(req.Filename)
	e.imp.begin(ctx, dir)
	defer e.imp.begin(context.TODO(), "")

	// The word being typed, and whether it follows a dot.
	ws := req.Offset
	for ws > 0 {
		r, sz := utf8.DecodeLastRuneInString(req.Src[:ws])
		if !IsIdentRune(r) {
			break
		}
		ws -= sz
	}
	member := ws > 0 && req.Src[ws-1] == '.' && !(ws > 1 && req.Src[ws-2] == '.')
	end := req.Offset
	for end < len(req.Src) {
		r, sz := utf8.DecodeRuneInString(req.Src[end:])
		if !IsIdentRune(r) {
			break
		}
		end += sz
	}
	src := req.Src[:ws] + cursorIdent + req.Src[end:]

	chk := e.check(ctx, req.Filename, src, req.Overlay, strings.HasSuffix(req.Filename, "_test.go"))
	if chk == nil {
		return GoResult{}
	}
	cur, pkg := chk.cur, chk.pkg
	info := chk.info
	fset := chk.fset
	qf := func(p *types.Package) string {
		if p == nil || p == pkg {
			return ""
		}
		return p.Name()
	}
	tf := fset.File(cur.FileStart)
	if tf == nil || ws > tf.Size() {
		return GoResult{}
	}
	pos := tf.Pos(ws)

	if member {
		var sel *ast.SelectorExpr
		ast.Inspect(cur, func(n ast.Node) bool {
			if s, ok := n.(*ast.SelectorExpr); ok && s.Sel != nil && s.Sel.Pos() == pos {
				sel = s
				return false
			}
			return sel == nil
		})
		if sel == nil {
			return GoResult{Member: true}
		}
		if id, ok := sel.X.(*ast.Ident); ok {
			if pn, ok := info.Uses[id].(*types.PkgName); ok {
				return GoResult{Items: packageMembers(pn.Imported(), pkg, qf), Member: true, OK: true}
			}
		}
		tv, ok := info.Types[sel.X]
		if !ok || tv.Type == nil || tv.Type == types.Typ[types.Invalid] {
			return GoResult{Member: true}
		}
		return GoResult{Items: members(tv.Type, pkg, qf, tv.IsType()), Member: true, OK: true}
	}
	return GoResult{Items: scopeItems(pkg, pos, qf), OK: true}
}

// checked is a type-checked package.
type checked struct {
	fset  *token.FileSet
	files []*ast.File
	cur   *ast.File // the file the request is about, if any
	pkg   *types.Package
	info  *types.Info
}

const parseMode = parser.AllErrors | parser.SkipObjectResolution

// check type-checks, with function bodies, the package of the file at path
// whose text is src: the file and the other files of its directory in the
// same package (test files too when tests is true). overlay holds unsaved
// text by path.
//
// The other files are only needed for their declarations: they come from
// e.sib, parsed without function bodies and kept between requests.
func (e *GoEngine) check(ctx context.Context, path, src string, overlay map[string]string, tests bool) *checked {
	fset := e.sib.fileSet()
	cur, _ := parser.ParseFile(fset, path, src, parseMode)
	if cur == nil || cur.Name == nil || ctx.Err() != nil {
		return nil
	}
	files := []*ast.File{cur}
	files = append(files, e.sib.files(e.imp.ctxt, filepath.Dir(path), cur.Name.Name, path, overlay, tests)...)
	if ctx.Err() != nil {
		return nil
	}
	return e.checkFiles(ctx, fset, files, cur)
}

// siblings keeps the files of the packages being edited between requests,
// parsed without function bodies: a request type-checks the file it is about
// in full and needs only the declarations of the others. Parsing every file
// of a package on each keystroke, and type-checking all their bodies, cost
// most of the CPU of typing in a large package. A file is read again when
// its size or modification time changes; unsaved text is parsed each time.
type siblings struct {
	fset   *token.FileSet
	parsed map[string]*sibFile // by path
}

type sibFile struct {
	size  int64
	mod   time.Time
	match bool      // the file is in the build (tags, GOOS)
	read  bool      // f was parsed
	f     *ast.File // without bodies; nil when it does not parse
}

// fileSet returns the set the cached files are in. Every request adds the
// edited file to it, so it is replaced, with the cache, once it has grown.
func (s *siblings) fileSet() *token.FileSet {
	if s.fset == nil || s.fset.Base() > 64<<20 {
		s.fset = token.NewFileSet()
		s.parsed = map[string]*sibFile{}
	}
	return s.fset
}

// files returns the Go files of dir in package name, except skip, within the
// limits on a package's size, like GoEngine.parseDir but without function
// bodies and from the cache.
func (s *siblings) files(ctxt build.Context, dir, name, skip string, overlay map[string]string, tests bool) []*ast.File {
	entries, _ := os.ReadDir(dir)
	var files []*ast.File
	var total int
	for _, de := range entries {
		fn := de.Name()
		p := filepath.Join(dir, fn)
		if de.IsDir() || !strings.HasSuffix(fn, ".go") || p == skip ||
			(!tests && strings.HasSuffix(fn, "_test.go")) || len(files) >= maxPackageFiles {
			continue
		}
		var f *ast.File
		if text, ok := overlay[p]; ok {
			if ok, err := ctxt.MatchFile(dir, fn); err != nil || !ok {
				continue
			}
			if total += len(text); total > maxPackageBytes {
				break
			}
			f, _ = parser.ParseFile(s.fset, p, text, parseMode)
			stripBodies(f)
		} else {
			fi, err := de.Info()
			if err != nil {
				continue
			}
			c := s.parsed[p]
			if c == nil || c.size != fi.Size() || !c.mod.Equal(fi.ModTime()) {
				c = &sibFile{size: fi.Size(), mod: fi.ModTime()}
				ok, err := ctxt.MatchFile(dir, fn)
				c.match = err == nil && ok
				s.parsed[p] = c
			}
			if !c.match {
				continue
			}
			if total += int(fi.Size()); total > maxPackageBytes {
				break
			}
			if !c.read {
				c.f, _ = parser.ParseFile(s.fset, p, nil, parseMode)
				stripBodies(c.f)
				c.read = true
			}
			f = c.f
		}
		if f != nil && f.Name != nil && (name == "" || f.Name.Name == name) {
			files = append(files, f)
		}
	}
	return files
}

// stripBodies drops the bodies of f's functions: the type checker then only
// reads their signatures.
func stripBodies(f *ast.File) {
	if f == nil {
		return
	}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok {
			fd.Body = nil
		}
	}
}

// parseDir parses the Go files of dir in package name, except skip, within
// the limits on a package's size.
func (e *GoEngine) parseDir(fset *token.FileSet, dir, name, skip string, overlay map[string]string, tests bool) []*ast.File {
	entries, _ := os.ReadDir(dir)
	var files []*ast.File
	var total int
	for _, de := range entries {
		fn := de.Name()
		p := filepath.Join(dir, fn)
		if de.IsDir() || !strings.HasSuffix(fn, ".go") || p == skip ||
			(!tests && strings.HasSuffix(fn, "_test.go")) || len(files) >= maxPackageFiles {
			continue
		}
		if ok, err := e.imp.ctxt.MatchFile(dir, fn); err != nil || !ok {
			continue
		}
		var text any
		if s, ok := overlay[p]; ok {
			text = s
			total += len(s)
		} else if fi, err := de.Info(); err == nil {
			total += int(fi.Size())
		}
		if total > maxPackageBytes {
			break
		}
		f, _ := parser.ParseFile(fset, p, text, parseMode)
		if f != nil && f.Name != nil && (name == "" || f.Name.Name == name) {
			files = append(files, f)
		}
	}
	return files
}

// checkFiles type-checks files as one package, named by its import path so
// that its objects compare with those of packages that import it.
func (e *GoEngine) checkFiles(ctx context.Context, fset *token.FileSet, files []*ast.File, cur *ast.File) *checked {
	if len(files) == 0 {
		return nil
	}
	info := &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Defs:       map[*ast.Ident]types.Object{},
		Uses:       map[*ast.Ident]types.Object{},
		Scopes:     map[ast.Node]*types.Scope{},
		Implicits:  map[ast.Node]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	name := files[0].Name.Name
	path := importPathOf(fset.Position(files[0].Package).Filename, name)
	conf := types.Config{Importer: e.imp, FakeImportC: true, Error: func(err error) {
		if e.onError != nil {
			e.onError(err)
		}
	}}
	pkg, _ := conf.Check(path, fset, files, info)
	if pkg == nil || ctx.Err() != nil {
		return nil
	}
	return &checked{fset: fset, files: files, cur: cur, pkg: pkg, info: info}
}

// importPathOf returns the import path of the package of a file: its
// module's path and the directory below the module, "_test" added for an
// external test package. Outside a module it is the package name.
func importPathOf(file, pkgName string) string {
	dir := filepath.Dir(file)
	root, mod := moduleOf(dir)
	if mod == "" {
		return pkgName
	}
	path := mod
	if rel, err := filepath.Rel(root, dir); err == nil && rel != "." {
		path += "/" + filepath.ToSlash(rel)
	}
	if strings.HasSuffix(pkgName, "_test") {
		path += "_test"
	}
	return path
}

// moduleOf finds the module that contains dir: its root and its path.
func moduleOf(dir string) (root, path string) {
	for d := dir; ; {
		if data, err := os.ReadFile(filepath.Join(d, "go.mod")); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if f := strings.Fields(line); len(f) >= 2 && f[0] == "module" {
					return d, strings.Trim(f[1], `"`)
				}
			}
			return d, ""
		}
		parent := filepath.Dir(d)
		if parent == d {
			return "", ""
		}
		d = parent
	}
}

// Warm loads the imports of a file in the background, so that the first
// suggestions come quickly. It does nothing if a request is running.
func (e *GoEngine) Warm(ctx context.Context, filename, src string) {
	if !e.mu.TryLock() {
		return
	}
	e.mu.Unlock()
	e.Complete(ctx, GoRequest{Filename: filename, Src: src, Offset: len(src)})
}

// scopeItems lists every name visible at pos: locals declared before it,
// parameters, the package's declarations, imports and Go's predeclared
// names.
func scopeItems(pkg *types.Package, pos token.Pos, qf types.Qualifier) []Item {
	scope := pkg.Scope().Innermost(pos)
	if scope == nil {
		scope = pkg.Scope()
	}
	seen := map[string]bool{cursorIdent: true, "_": true}
	var out []Item
	for s := scope; s != nil; s = s.Parent() {
		var boost int
		local := false
		switch {
		case s == types.Universe:
			boost = 12
		case s == pkg.Scope():
			boost = 30
		case s.Parent() == pkg.Scope(): // a file: its imports
			boost = 28
		default:
			boost, local = 40, true
		}
		for _, name := range s.Names() {
			if seen[name] {
				continue
			}
			obj := s.Lookup(name)
			if local && obj.Pos() >= pos {
				continue // declared later
			}
			seen[name] = true
			if s == types.Universe && (name == "iota" || name == "unsafe") {
				continue
			}
			if it, ok := goItem(obj, qf); ok {
				it.Boost = boost
				out = append(out, it)
			}
		}
	}
	return out
}

// packageMembers lists what an imported package exports.
func packageMembers(p, from *types.Package, qf types.Qualifier) []Item {
	var out []Item
	for _, name := range p.Scope().Names() {
		obj := p.Scope().Lookup(name)
		if !obj.Exported() && p != from {
			continue
		}
		if it, ok := goItem(obj, qf); ok {
			it.Boost = 30
			out = append(out, it)
		}
	}
	return out
}

// members lists the fields and methods of a value of type t, including
// those promoted from embedded fields. For a type name (a method
// expression) only methods are listed.
func members(t types.Type, from *types.Package, qf types.Qualifier, typeName bool) []Item {
	visible := func(o types.Object) bool { return o.Exported() || o.Pkg() == from }
	seen := map[string]bool{}
	var out []Item
	add := func(obj types.Object, boost int) {
		if seen[obj.Name()] || !visible(obj) {
			return
		}
		seen[obj.Name()] = true
		if it, ok := goItem(obj, qf); ok {
			it.Boost = boost
			out = append(out, it)
		}
	}
	// Fields, breadth first, so that shallower names hide deeper ones.
	if !typeName {
		base := t
		if p, ok := t.(*types.Pointer); ok {
			base = p.Elem()
		}
		type level struct {
			st    *types.Struct
			depth int
		}
		var queue []level
		if st, ok := base.Underlying().(*types.Struct); ok {
			queue = append(queue, level{st, 0})
		}
		visited := map[*types.Struct]bool{}
		for len(queue) > 0 {
			l := queue[0]
			queue = queue[1:]
			if visited[l.st] || l.depth > 3 {
				continue
			}
			visited[l.st] = true
			for i := 0; i < l.st.NumFields(); i++ {
				f := l.st.Field(i)
				add(f, 32-2*l.depth)
				if f.Embedded() {
					ft := f.Type()
					if p, ok := ft.(*types.Pointer); ok {
						ft = p.Elem()
					}
					if st, ok := ft.Underlying().(*types.Struct); ok {
						queue = append(queue, level{st, l.depth + 1})
					}
				}
			}
		}
	}
	var ms *types.MethodSet
	if _, isPtr := t.(*types.Pointer); isPtr || types.IsInterface(t) {
		ms = types.NewMethodSet(t)
	} else {
		ms = types.NewMethodSet(types.NewPointer(t))
	}
	for i := 0; i < ms.Len(); i++ {
		add(ms.At(i).Obj(), 30-len(ms.At(i).Index()))
	}
	return out
}

// builtinParams are the parameters shown for Go's built-in functions.
var builtinParams = map[string]string{
	"append": "(slice []T, elems ...T)", "cap": "(v Type)", "clear": "(t T)", "close": "(c chan<- T)",
	"complex": "(r, i FloatType)", "copy": "(dst, src []T)", "delete": "(m map[K]V, key K)",
	"imag": "(c ComplexType)", "len": "(v Type)", "make": "(t Type, size ...int)",
	"max": "(x T, y ...T)", "min": "(x T, y ...T)", "new": "(Type)", "panic": "(v any)",
	"print": "(args ...Type)", "println": "(args ...Type)", "real": "(c ComplexType)", "recover": "()",
}

var builtinResults = map[string]string{
	"append": "[]T", "cap": "int", "complex": "ComplexType", "copy": "int", "imag": "FloatType",
	"len": "int", "make": "T", "max": "T", "min": "T", "new": "*Type", "real": "FloatType", "recover": "any",
}

// goItem describes a Go object as a suggestion.
func goItem(obj types.Object, qf types.Qualifier) (Item, bool) {
	it := Item{Label: obj.Name()}
	switch o := obj.(type) {
	case *types.Func:
		sig, _ := o.Type().(*types.Signature)
		it.Kind = Function
		if sig != nil && sig.Recv() != nil {
			it.Kind = Method
		}
		if sig != nil {
			it.Params, it.Detail = splitSignature(sig, qf)
		}
		it.Call = true
	case *types.Var:
		it.Kind = Variable
		if o.IsField() {
			it.Kind = Field
		}
		it.Detail = types.TypeString(o.Type(), qf)
	case *types.Const:
		it.Kind = Constant
		it.Detail = types.TypeString(o.Type(), qf)
		if b, ok := o.Type().(*types.Basic); ok && b.Info()&types.IsUntyped != 0 {
			v := o.Val().ExactString()
			if b.Kind() == types.UntypedRune {
				if r, ok := constant.Int64Val(o.Val()); ok {
					v = strconv.QuoteRune(rune(r))
				}
			}
			if len(v) <= 24 {
				it.Detail = "= " + v
			}
		}
	case *types.TypeName:
		it.Kind = Type
		switch u := o.Type().Underlying().(type) {
		case *types.Interface:
			it.Kind = Interface
			it.Detail = "interface"
		case *types.Struct:
			it.Detail = "struct"
		case *types.Basic:
			if o.Pkg() != nil {
				it.Detail = u.Name()
			}
		default:
			it.Detail = types.TypeString(u, qf)
		}
		if o.IsAlias() && o.Pkg() != nil {
			it.Detail = "= " + types.TypeString(o.Type(), qf)
		}
	case *types.PkgName:
		it.Kind = Package
		it.Detail = o.Imported().Path()
	case *types.Builtin:
		it.Kind = Function
		it.Params = builtinParams[o.Name()]
		it.Detail = builtinResults[o.Name()]
		it.Call = true
	case *types.Nil:
		it.Kind = Constant
	default:
		return it, false
	}
	if len(it.Detail) > 60 {
		it.Detail = it.Detail[:57] + "…"
	}
	return it, true
}

// splitSignature returns a signature's parameter list "(a int, b ...string)"
// and its results "(int, error)".
func splitSignature(sig *types.Signature, qf types.Qualifier) (params, results string) {
	var b bytes.Buffer
	types.WriteSignature(&b, sig, qf)
	s := b.String()
	depth := 0
	for i, r := range s {
		switch r {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				return s[:i+1], strings.TrimSpace(s[i+1:])
			}
		}
	}
	return s, ""
}

// --- importer ---------------------------------------------------------------

// goImporter type-checks imported packages from source, without function
// bodies, and keeps them. A package outside GOROOT is checked again when
// its files change.
type goImporter struct {
	ctxt  build.Context
	fset  *token.FileSet
	ctx   context.Context
	pkgs  map[string]*imported // by directory
	std   map[string]*build.Package
	found map[string]*build.Package // by source directory and import path
	fail  map[string]time.Time      // imports that could not be found, and when
	busy  map[string]bool
	files int // files parsed into fset; the set is replaced when it grows large

	// lists holds, by main package directory, where "go list -deps" found
	// its dependencies. One go list per package replaces one per import:
	// go/build runs the go command for every package outside GOROOT, and
	// each run loads the module graph (about 5 s of CPU to open a file of
	// this project, 0.3 s with the list).
	lists map[string]*depList

	// stamps caches stampOf by directory for a second: a request imports
	// the same packages again and again, and checking every file of each
	// on every keystroke was most of the system calls of typing.
	stamps map[string]stampAt

	// overlay is text to use instead of files', by path. Only a temporary
	// importer has one, so that its packages are never kept.
	overlay map[string]string
}

type imported struct {
	pkg   *types.Package
	stamp string
}

type stampAt struct {
	stamp string
	at    time.Time
}

type depList struct {
	stamp string            // go.mod and go.work when listed: a change lists again
	dirs  map[string]string // import path → directory
}

func newGoImporter() *goImporter {
	im := &goImporter{ctxt: build.Default, lists: map[string]*depList{}, stamps: map[string]stampAt{}}
	im.ctxt.GOROOT = goroot()
	im.reset()
	return im
}

func (im *goImporter) reset() {
	im.fset = token.NewFileSet()
	im.pkgs = map[string]*imported{}
	im.std = map[string]*build.Package{}
	im.found = map[string]*build.Package{}
	im.fail = map[string]time.Time{}
	im.busy = map[string]bool{}
	im.files = 0
}

// begin sets the request's context and the directory of the main package.
func (im *goImporter) begin(ctx context.Context, dir string) {
	im.ctx = ctx
	im.ctxt.Dir = dir
	if im.files > 40000 {
		im.reset() // keep the file set's memory bounded
	}
}

var errCanceled = errors.New("canceled")

func (im *goImporter) Import(path string) (*types.Package, error) {
	return im.ImportFrom(path, "", 0)
}

func (im *goImporter) ImportFrom(path, dir string, _ types.ImportMode) (*types.Package, error) {
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	if path == "C" {
		return nil, fmt.Errorf("cgo")
	}
	if im.ctx != nil && im.ctx.Err() != nil {
		return nil, errCanceled
	}
	bp, err := im.locate(path, dir)
	if err != nil {
		return nil, err
	}
	stamp := ""
	if !bp.Goroot && !inModCache(bp.Dir) {
		stamp = im.stamp(bp)
	}
	if e, ok := im.pkgs[bp.Dir]; ok && e.stamp == stamp {
		return e.pkg, nil
	}
	if im.busy[bp.Dir] {
		return nil, fmt.Errorf("import cycle through %s", path)
	}
	im.busy[bp.Dir] = true
	defer delete(im.busy, bp.Dir)
	var files []*ast.File
	for _, name := range append(append([]string(nil), bp.GoFiles...), bp.CgoFiles...) {
		p := filepath.Join(bp.Dir, name)
		var src any
		if text, ok := im.overlay[p]; ok {
			src = text
		}
		f, _ := parser.ParseFile(im.fset, p, src, parser.SkipObjectResolution)
		im.files++
		if f != nil {
			files = append(files, f)
		}
	}
	conf := types.Config{Importer: im, IgnoreFuncBodies: true, FakeImportC: true, Error: func(error) {}}
	pkg, _ := conf.Check(bp.ImportPath, im.fset, files, nil)
	if pkg == nil {
		return nil, fmt.Errorf("cannot load %s", path)
	}
	if im.ctx != nil && im.ctx.Err() != nil {
		return pkg, nil // incomplete: do not keep it
	}
	im.pkgs[bp.Dir] = &imported{pkg: pkg, stamp: stamp}
	return pkg, nil
}

// locate finds an imported package's directory and files.
func (im *goImporter) locate(path, dir string) (*build.Package, error) {
	if bp, ok := im.std[path]; ok {
		return bp, nil
	}
	key := dir + "\x00" + path
	if bp, ok := im.found[key]; ok {
		return bp, nil
	}
	if t, ok := im.fail[key]; ok && time.Since(t) < time.Minute {
		return nil, fmt.Errorf("cannot find %s", path)
	}
	if d, ok := im.listed(path); ok {
		if bp, err := im.ctxt.ImportDir(d, 0); err == nil && bp.Dir != "" {
			bp.ImportPath = path
			im.found[key] = bp
			return bp, nil
		}
	}
	bp, err := im.ctxt.Import(path, dir, 0)
	if bp == nil || bp.Dir == "" {
		im.fail[key] = time.Now()
		if err == nil {
			err = fmt.Errorf("cannot find %s", path)
		}
		return nil, err
	}
	if bp.Goroot {
		im.std[path] = bp
	} else {
		im.found[key] = bp
	}
	return bp, nil
}

// listed returns the directory of a dependency of the request's package, as
// the go command resolves it, from one "go list -deps" per package; false
// for paths not in that list (new imports, standard packages), which are
// located one at a time.
func (im *goImporter) listed(path string) (string, bool) {
	main := im.ctxt.Dir
	if main == "" || im.lists == nil {
		return "", false
	}
	stamp := moduleStamp(main)
	l := im.lists[main]
	if l == nil || l.stamp != stamp {
		l = &depList{stamp: stamp, dirs: goListDeps(im.ctx, main)}
		im.lists[main] = l
	}
	d, ok := l.dirs[path]
	return d, ok
}

// goListDeps maps the import paths of the package in dir and of all its
// dependencies outside the standard library (found in GOROOT without the go
// command) to their directories. It returns an empty map when the go command
// is missing or fails.
func goListDeps(ctx context.Context, dir string) map[string]string {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "list", "-e", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}\t{{.Dir}}{{end}}", ".")
	cmd.Dir = dir
	out, _ := cmd.Output()
	dirs := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		if path, d, ok := strings.Cut(line, "\t"); ok && d != "" {
			dirs[path] = d
		}
	}
	return dirs
}

// moduleStamp identifies the state of the go.mod and go.work files that
// decide how imports in dir resolve.
func moduleStamp(dir string) string {
	var b strings.Builder
	for d := dir; ; {
		for _, name := range []string{"go.mod", "go.work"} {
			if fi, err := os.Stat(filepath.Join(d, name)); err == nil {
				fmt.Fprintf(&b, "%s %d %d;", filepath.Join(d, name), fi.Size(), fi.ModTime().UnixNano())
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			return b.String()
		}
		d = parent
	}
}

// stamp is stampOf, computed at most once a second per directory.
func (im *goImporter) stamp(bp *build.Package) string {
	if im.stamps == nil {
		return stampOf(bp)
	}
	if c, ok := im.stamps[bp.Dir]; ok && time.Since(c.at) < time.Second {
		return c.stamp
	}
	st := stampOf(bp)
	im.stamps[bp.Dir] = stampAt{stamp: st, at: time.Now()}
	return st
}

// modCache is the Go module cache, whose directories never change once
// written: their packages need no stamp.
var modCache = func() string {
	if d := os.Getenv("GOMODCACHE"); d != "" {
		return filepath.Clean(d)
	}
	if gp := filepath.SplitList(build.Default.GOPATH); len(gp) > 0 && gp[0] != "" {
		return filepath.Join(gp[0], "pkg", "mod")
	}
	return ""
}()

func inModCache(dir string) bool {
	return modCache != "" && strings.HasPrefix(dir, modCache+string(filepath.Separator))
}

// stampOf identifies the state of a package's files.
func stampOf(bp *build.Package) string {
	var b strings.Builder
	for _, name := range append(append([]string(nil), bp.GoFiles...), bp.CgoFiles...) {
		if fi, err := os.Stat(filepath.Join(bp.Dir, name)); err == nil {
			fmt.Fprintf(&b, "%s %d %d;", name, fi.Size(), fi.ModTime().UnixNano())
		}
	}
	return b.String()
}

// goroot finds the Go installation: the one this binary was built with if
// it is still there, else the one the go command reports.
func goroot() string {
	if g := build.Default.GOROOT; g != "" {
		if fi, err := os.Stat(filepath.Join(g, "src", "fmt")); err == nil && fi.IsDir() {
			return g
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "go", "env", "GOROOT").Output()
	if err != nil {
		return build.Default.GOROOT
	}
	return strings.TrimSpace(string(out))
}
