package complete

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Location is a place in a file.
type Location struct {
	Path string // absolute
	Line int    // 0-based
	Col  int    // 0-based byte column
	Len  int    // bytes of the name there
	Text string // the line, for previews
	Decl bool   // the declaration, rather than a use
}

// Symbol is what the caret is on.
type Symbol struct {
	Name   string
	Kind   Kind
	Detail string   // its type or signature
	Decl   Location // where it is declared; Path is "" when there is no source
	AtDecl bool     // the caret is on the declaration itself
}

// ErrNoSymbol means there is no identifier the type checker knows at the
// caret.
var ErrNoSymbol = errors.New("no symbol at the caret")

// Definition finds the declaration of the identifier at req.Offset.
func (e *GoEngine) Definition(ctx context.Context, req GoRequest) (Symbol, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	defer e.endRequest()
	chk, obj, id := e.resolve(ctx, req)
	if obj == nil {
		return Symbol{}, ErrNoSymbol
	}
	return e.symbol(chk, obj, id, req), nil
}

// Usages finds the declaration of the identifier at req.Offset and every use
// of it in the module: in the packages that can see it, test files
// included. progress, if set, is called as packages are checked.
func (e *GoEngine) Usages(ctx context.Context, req GoRequest, progress func(done, total int)) (Symbol, []Location, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	defer e.endRequest()
	u, err := e.usages(ctx, req, progress)
	return u.sym, u.locs, err
}

// found is what usages found.
type found struct {
	sym  Symbol
	obj  types.Object
	chk  *checked
	locs []Location
	dirs []string // the package directories searched
}

func (e *GoEngine) usages(ctx context.Context, req GoRequest, progress func(done, total int)) (found, error) {
	chk, obj, id := e.resolve(ctx, req)
	if obj == nil {
		return found{}, ErrNoSymbol
	}
	sym := e.symbol(chk, obj, id, req)
	u := found{sym: sym, obj: obj, chk: chk}
	keys := &keyer{e: e, owners: map[*types.Package]map[*types.Var]string{}}
	key := keys.key(obj, chk)
	if key == "" {
		return u, fmt.Errorf("%s is built into Go", obj.Name())
	}

	// Where to look: the package itself for local and unexported names,
	// plus every package of the module that imports it for exported ones.
	curDir := filepath.Dir(req.Filename)
	dirs := []string{curDir}
	if !strings.HasPrefix(key, "@") && obj.Pkg() != nil {
		declPath := strings.TrimSuffix(obj.Pkg().Path(), "_test")
		root, _ := moduleOf(curDir)
		if root != "" {
			dirs = e.importers(ctx, root, curDir, declPath, obj.Exported(), req.Overlay)
		}
	}

	var locs []Location
	seen := map[string]bool{}
	overlay := map[string]string{req.Filename: req.Src}
	for p, s := range req.Overlay {
		overlay[p] = s
	}
	for i, dir := range dirs {
		if ctx.Err() != nil {
			return u, ctx.Err()
		}
		if progress != nil {
			progress(i, len(dirs))
		}
		e.imp.begin(ctx, dir)
		fset := token.NewFileSet()
		groups := map[string][]*ast.File{}
		var order []string
		for _, f := range e.parseDir(fset, dir, "", "", overlay, true) {
			n := f.Name.Name
			if groups[n] == nil {
				order = append(order, n)
			}
			groups[n] = append(groups[n], f)
		}
		for _, n := range order {
			c := e.checkFiles(ctx, fset, groups[n], nil)
			if c == nil {
				continue
			}
			add := func(id *ast.Ident, o types.Object, decl bool) {
				if o == nil || o.Name() != obj.Name() || keys.key(o, c) != key {
					return
				}
				p := c.fset.Position(id.Pos())
				k := fmt.Sprintf("%s:%d", p.Filename, p.Offset)
				if seen[k] {
					return
				}
				seen[k] = true
				locs = append(locs, Location{Path: p.Filename, Line: p.Line - 1, Col: p.Column - 1, Len: len(id.Name), Decl: decl})
			}
			for id, o := range c.info.Defs {
				add(id, o, true)
			}
			for id, o := range c.info.Uses {
				add(id, o, false)
			}
		}
	}
	if progress != nil {
		progress(len(dirs), len(dirs))
	}
	sort.Slice(locs, func(i, j int) bool {
		a, b := locs[i], locs[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Col < b.Col
	})
	FillText(locs, overlay)
	u.locs, u.dirs = locs, dirs
	return u, nil
}

func (e *GoEngine) endRequest() {
	if e.imp != nil {
		e.imp.begin(context.TODO(), "")
	}
}

// resolve checks the package of the request's file and finds the object
// named by the identifier at (or just before) the caret.
func (e *GoEngine) resolve(ctx context.Context, req GoRequest) (*checked, types.Object, *ast.Ident) {
	if e.imp == nil {
		e.imp = newGoImporter()
	}
	if req.Offset < 0 || req.Offset > len(req.Src) {
		return nil, nil, nil
	}
	e.imp.begin(ctx, filepath.Dir(req.Filename))
	chk := e.check(ctx, req.Filename, req.Src, req.Overlay, strings.HasSuffix(req.Filename, "_test.go"))
	if chk == nil {
		return nil, nil, nil
	}
	tf := chk.fset.File(chk.cur.FileStart)
	if tf == nil || req.Offset > tf.Size() {
		return nil, nil, nil
	}
	pos := tf.Pos(req.Offset)
	var id *ast.Ident
	ast.Inspect(chk.cur, func(n ast.Node) bool {
		if n == nil || id != nil || pos < n.Pos() || pos > n.End() {
			return false
		}
		if x, ok := n.(*ast.Ident); ok {
			id = x
			return false
		}
		return true
	})
	if id == nil {
		return chk, nil, nil
	}
	obj := chk.info.Uses[id]
	if obj == nil {
		obj = chk.info.Defs[id]
	}
	if obj == nil {
		// A type switch's variable: each case has its own object.
		for n, o := range chk.info.Implicits {
			if _, ok := n.(*ast.CaseClause); ok && o.Name() == id.Name {
				obj = o
				break
			}
		}
	}
	return chk, obj, id
}

// symbol describes obj, found at id in chk.
func (e *GoEngine) symbol(chk *checked, obj types.Object, id *ast.Ident, req GoRequest) Symbol {
	qf := func(p *types.Package) string {
		if p == nil || p == chk.pkg {
			return ""
		}
		return p.Name()
	}
	sym := Symbol{Name: obj.Name()}
	if it, ok := goItem(obj, qf); ok {
		sym.Kind = it.Kind
		sym.Detail = strings.TrimSpace(it.Params + " " + it.Detail)
	}
	if obj.Pkg() == nil {
		sym.Decl = builtinLocation(e.imp.ctxt.GOROOT, obj.Name())
	} else if p := e.position(chk, obj); p.IsValid() {
		sym.Decl = Location{Path: p.Filename, Line: p.Line - 1, Col: p.Column - 1, Len: len(obj.Name()), Decl: true}
	}
	if id != nil && sym.Decl.Path == chk.fset.Position(id.Pos()).Filename && chk.fset.Position(id.Pos()).Offset == e.offset(chk, obj) {
		sym.AtDecl = true
	}
	overlay := map[string]string{req.Filename: req.Src}
	for p, s := range req.Overlay {
		overlay[p] = s
	}
	if sym.Decl.Path != "" {
		l := []Location{sym.Decl}
		FillText(l, overlay)
		sym.Decl = l[0]
	}
	return sym
}

// position returns where obj is declared. Objects of the checked package
// have positions in its file set; imported ones in the importer's.
func (e *GoEngine) position(chk *checked, obj types.Object) token.Position {
	if !obj.Pos().IsValid() {
		return token.Position{}
	}
	if obj.Pkg() == chk.pkg {
		return chk.fset.Position(obj.Pos())
	}
	return e.imp.fset.Position(obj.Pos())
}

func (e *GoEngine) offset(chk *checked, obj types.Object) int {
	p := e.position(chk, obj)
	if !p.IsValid() {
		return -1
	}
	return p.Offset
}

// keyer names objects so that the same declaration seen from different
// type-checks (a package checked on its own and as an import of another)
// gets the same key: "path.Name", "path.Type.Method", "path.Type.Field";
// local names get "@file:offset", which only matches within a package.
type keyer struct {
	e      *GoEngine
	owners map[*types.Package]map[*types.Var]string // field → owning type name
}

func (k *keyer) key(obj types.Object, chk *checked) string {
	if obj == nil || obj.Pkg() == nil {
		return ""
	}
	path := strings.TrimSuffix(obj.Pkg().Path(), "_test")
	at := func() string {
		p := k.e.position(chk, obj)
		if !p.IsValid() {
			return ""
		}
		return "@" + p.Filename + ":" + strconv.Itoa(p.Offset)
	}
	switch o := obj.(type) {
	case *types.PkgName:
		return at()
	case *types.Func:
		if sig, ok := o.Type().(*types.Signature); ok && sig.Recv() != nil {
			if n := namedOf(sig.Recv().Type()); n != nil {
				return path + "." + n.Obj().Name() + "." + o.Name()
			}
			return at()
		}
	case *types.Var:
		if o.IsField() {
			if owner := k.owner(o); owner != "" {
				return path + "." + owner + "." + o.Name()
			}
			return at()
		}
	}
	if obj.Parent() == obj.Pkg().Scope() {
		return path + "." + obj.Name()
	}
	return at()
}

// owner returns the name of the package-level struct type a field belongs
// to ("" for fields of anonymous structs).
func (k *keyer) owner(v *types.Var) string {
	m := k.owners[v.Pkg()]
	if m == nil {
		m = map[*types.Var]string{}
		k.owners[v.Pkg()] = m
		sc := v.Pkg().Scope()
		for _, name := range sc.Names() {
			tn, ok := sc.Lookup(name).(*types.TypeName)
			if !ok {
				continue
			}
			if st, ok := tn.Type().Underlying().(*types.Struct); ok {
				for i := 0; i < st.NumFields(); i++ {
					m[st.Field(i)] = name
				}
			}
		}
	}
	return m[v]
}

// namedOf returns the named type behind t, *t or an instance of a generic
// type.
func namedOf(t types.Type) *types.Named {
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	if n, ok := t.(*types.Named); ok {
		return n.Origin()
	}
	return nil
}

// importers lists the module's package directories where a name of the
// package declPath can be used: that package's own directory and, for an
// exported name, those that import it. The current directory comes first.
func (e *GoEngine) importers(ctx context.Context, root, cur, declPath string, exported bool, overlay map[string]string) []string {
	out := []string{cur}
	seen := map[string]bool{cur: true}
	_, mod := moduleOf(root)
	visited := 0
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			return nil
		}
		name := d.Name()
		if p != root && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" ||
			name == "vendor" || name == "node_modules" || fileExists(filepath.Join(p, "go.mod"))) {
			return filepath.SkipDir
		}
		if visited++; visited > 5000 || seen[p] {
			return nil
		}
		path := mod
		if rel, err := filepath.Rel(root, p); err == nil && rel != "." {
			path += "/" + filepath.ToSlash(rel)
		}
		if path == declPath {
			seen[p] = true
			out = append(out, p)
			return nil
		}
		if exported && e.dirImports(p, declPath, overlay) {
			seen[p] = true
			out = append(out, p)
		}
		return nil
	})
	return out
}

// dirImports reports whether a Go file of dir imports path.
func (e *GoEngine) dirImports(dir, path string, overlay map[string]string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	fset := token.NewFileSet()
	for _, de := range entries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".go") {
			continue
		}
		p := filepath.Join(dir, de.Name())
		var src any
		if s, ok := overlay[p]; ok {
			src = s
		}
		f, _ := parser.ParseFile(fset, p, src, parser.ImportsOnly)
		if f == nil {
			continue
		}
		for _, im := range f.Imports {
			if v, err := strconv.Unquote(im.Path.Value); err == nil && v == path {
				return true
			}
		}
	}
	return false
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// builtinDecl finds a predeclared name in GOROOT/src/builtin/builtin.go.
var builtinDecl = regexp.MustCompile(`^(?:func|type)\s+(\w+)|^\t(\w+)\b`)

// builtinLocation returns where Go documents a predeclared name.
func builtinLocation(goroot, name string) Location {
	path := filepath.Join(goroot, "src", "builtin", "builtin.go")
	data, err := os.ReadFile(path)
	if err != nil {
		return Location{}
	}
	for i, line := range strings.Split(string(data), "\n") {
		m := builtinDecl.FindStringSubmatchIndex(line)
		if m == nil {
			continue
		}
		s, e := m[2], m[3]
		if s < 0 {
			s, e = m[4], m[5]
		}
		if line[s:e] == name {
			return Location{Path: path, Line: i, Col: s, Len: len(name), Text: line, Decl: true}
		}
	}
	return Location{}
}

// FillText sets each location's line text, from unsaved text when there is
// some, else from the file.
func FillText(locs []Location, overlay map[string]string) {
	files := map[string][]string{}
	for i := range locs {
		l := &locs[i]
		lines, ok := files[l.Path]
		if !ok {
			text, has := overlay[l.Path]
			if !has {
				if b, err := os.ReadFile(l.Path); err == nil {
					text = string(b)
				}
			}
			lines = strings.Split(text, "\n")
			files[l.Path] = lines
		}
		if l.Line < len(lines) {
			l.Text = strings.TrimRight(lines[l.Line], "\r")
		}
	}
}
