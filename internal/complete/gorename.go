package complete

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// RenamePlan is what renaming a Go name changes.
type RenamePlan struct {
	Symbol   Symbol
	Edits    []Location // the name's occurrences: replace Len bytes at each with the new name
	Problems []string   // what the rename would break; none when it is safe
}

// Rename plans renaming the name at req.Offset to newName in the module:
// its declaration and every use that Usages finds. It then type-checks the
// changed packages as they would be and reports, in Problems, new errors
// and references that would come to mean something else (a use captured by
// another declaration of the new name, or another name's use captured by
// the renamed one).
func (e *GoEngine) Rename(ctx context.Context, req GoRequest, newName string) (RenamePlan, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	defer e.endRequest()
	if !token.IsIdentifier(newName) {
		return RenamePlan{}, fmt.Errorf("%q is not a valid Go name", newName)
	}
	u, err := e.usages(ctx, req, nil)
	if errors.Is(err, ErrNoSymbol) {
		return RenamePlan{}, errors.New("nothing to rename at the caret")
	}
	if err != nil {
		return RenamePlan{}, err
	}
	obj := u.obj
	plan := RenamePlan{Symbol: u.sym, Edits: u.locs}
	if obj.Name() == newName {
		return plan, fmt.Errorf("it is already called %s", newName)
	}
	if obj.Name() == "_" {
		return plan, errors.New("the blank identifier cannot be renamed")
	}
	if obj.Name() == "main" && obj.Parent() == obj.Pkg().Scope() && obj.Pkg().Name() == "main" {
		plan.Problems = append(plan.Problems, "main is the program's entry point")
	}
	if fn, ok := obj.(*types.Func); ok && obj.Parent() == obj.Pkg().Scope() && fn.Name() == "init" {
		return plan, errors.New("init functions cannot be renamed")
	}
	decl := u.sym.Decl.Path
	root, _ := moduleOf(filepath.Dir(req.Filename))
	inside := func(p string) bool {
		if root == "" {
			return filepath.Dir(p) == filepath.Dir(req.Filename)
		}
		r, err := filepath.Rel(root, p)
		return err == nil && !strings.HasPrefix(r, "..")
	}
	if decl == "" || !inside(decl) || strings.HasPrefix(decl, e.imp.ctxt.GOROOT+string(filepath.Separator)) {
		where := "the standard library"
		if obj.Pkg() != nil && decl != "" && !strings.HasPrefix(decl, e.imp.ctxt.GOROOT) {
			where = obj.Pkg().Path()
		}
		return plan, fmt.Errorf("%s is declared in %s, outside this project", obj.Name(), where)
	}
	if _, ok := obj.(*types.PkgName); ok {
		hasDecl := false
		for _, l := range u.locs {
			hasDecl = hasDecl || l.Decl
		}
		if !hasDecl {
			return plan, fmt.Errorf("to rename the package %s here, give its import a name first", obj.Name())
		}
	}
	for _, l := range u.locs {
		if !inside(l.Path) {
			return plan, fmt.Errorf("%s is used in %s, outside this project", obj.Name(), l.Path)
		}
	}

	base := map[string]string{req.Filename: req.Src}
	for p, s := range req.Overlay {
		base[p] = s
	}
	plan.Problems = append(plan.Problems, e.verifyRename(ctx, u, newName, base, root)...)
	if ctx.Err() != nil {
		return plan, ctx.Err()
	}
	return plan, nil
}

// verifyRename type-checks the searched packages before and after the edits.
func (e *GoEngine) verifyRename(ctx context.Context, u found, newName string, base map[string]string, root string) []string {
	oldName := u.obj.Name()
	delta := len(newName) - len(oldName)

	// The edited files' text, and where each occurrence will start.
	byFile := map[string][]Location{}
	for _, l := range u.locs {
		byFile[l.Path] = append(byFile[l.Path], l)
	}
	after := map[string]string{}
	for p, s := range base {
		after[p] = s
	}
	edited := map[string]map[int]bool{} // file → new offsets of occurrences
	declAt := -1
	for p, locs := range byFile {
		src, ok := base[p]
		if !ok {
			b, err := os.ReadFile(p)
			if err != nil {
				return []string{fmt.Sprintf("cannot read %s: %v", filepath.Base(p), err)}
			}
			src = string(b)
			base[p] = src
		}
		starts := lineOffsets(src)
		offs := make([]int, 0, len(locs))
		for _, l := range locs {
			if l.Line < len(starts) {
				offs = append(offs, starts[l.Line]+l.Col)
			}
		}
		sort.Ints(offs)
		var b strings.Builder
		last := 0
		edited[p] = map[int]bool{}
		for i, o := range offs {
			if o < last || o+len(oldName) > len(src) || src[o:o+len(oldName)] != oldName {
				return []string{fmt.Sprintf("%s changed since it was read; try again", filepath.Base(p))}
			}
			b.WriteString(src[last:o])
			b.WriteString(newName)
			last = o + len(oldName)
			edited[p][o+i*delta] = true
			if p == u.sym.Decl.Path && starts[u.sym.Decl.Line]+u.sym.Decl.Col == o {
				declAt = o + i*delta
			}
		}
		b.WriteString(src[last:])
		after[p] = b.String()
	}

	before, _ := e.checkDirs(ctx, u.dirs, base, root)
	afterErrs, checks := e.checkDirs(ctx, u.dirs, after, root)
	if ctx.Err() != nil {
		return nil
	}

	var problems []string
	// New errors. A message is compared with the new name read as the old
	// one, so that an error that was already there is not counted again.
	same := regexp.MustCompile(`\b` + regexp.QuoteMeta(newName) + `\b`)
	seen := map[string]int{}
	for _, m := range before {
		seen[m.msg]++
	}
	for _, m := range afterErrs {
		k := same.ReplaceAllString(m.msg, oldName)
		if seen[k] > 0 {
			seen[k]--
			continue
		}
		problems = append(problems, m.at+": "+m.msg)
	}

	// References that would change meaning.
	keys := &keyer{e: e, owners: map[*types.Package]map[*types.Var]string{}}
	newKey := ""
	for _, c := range checks {
		for id, o := range c.info.Defs {
			p := c.fset.Position(id.Pos())
			if o != nil && p.Filename == u.sym.Decl.Path && p.Offset == declAt {
				newKey = keys.key(o, c)
			}
		}
	}
	if newKey == "" {
		newKey = "?" // the declaration did not survive; the errors say why
	}
	what := kindName(u.obj)
	for _, c := range checks {
		visit := func(id *ast.Ident, o types.Object) {
			if o == nil || id.Name != newName {
				return
			}
			p := c.fset.Position(id.Pos())
			at := fmt.Sprintf("%s:%d", filepath.Base(p.Filename), p.Line)
			k := keys.key(o, c)
			switch {
			case edited[p.Filename][p.Offset] && k != newKey && newKey != "?":
				problems = append(problems, fmt.Sprintf("%s: this use of %s would refer to another %s", at, oldName, newName))
			case !edited[p.Filename][p.Offset] && k == newKey:
				problems = append(problems, fmt.Sprintf("%s: this %s would refer to the renamed %s", at, newName, what))
			}
		}
		for id, o := range c.info.Uses {
			visit(id, o)
		}
	}
	sort.Strings(problems)
	return dedupe(problems)
}

type checkErr struct{ at, msg string }

// checkDirs type-checks each directory's packages (tests included) with a
// temporary importer that reads overlay, so that packages of the module
// that import each other see the overlaid text. Packages outside the module
// come from the engine's cache.
func (e *GoEngine) checkDirs(ctx context.Context, dirs []string, overlay map[string]string, root string) ([]checkErr, []*checked) {
	shared := e.imp
	tmp := &goImporter{ctxt: shared.ctxt, fset: shared.fset, std: shared.std, found: shared.found,
		pkgs: map[string]*imported{}, fail: map[string]time.Time{}, busy: map[string]bool{}, overlay: overlay}
	for dir, p := range shared.pkgs {
		if r, err := filepath.Rel(root, dir); root == "" || err != nil || strings.HasPrefix(r, "..") {
			tmp.pkgs[dir] = p
		}
	}
	e.imp = tmp
	defer func() {
		shared.files += tmp.files
		e.imp = shared
	}()
	var errs []checkErr
	var checks []*checked
	e.onError = func(err error) {
		if te, ok := err.(types.Error); ok {
			p := te.Fset.Position(te.Pos)
			msg := strings.Join(strings.Fields(te.Msg), " ") // some span lines
			errs = append(errs, checkErr{at: fmt.Sprintf("%s:%d", filepath.Base(p.Filename), p.Line), msg: msg})
		}
	}
	defer func() { e.onError = nil }()
	for _, dir := range dirs {
		if ctx.Err() != nil {
			break
		}
		tmp.begin(ctx, dir)
		fset := token.NewFileSet()
		groups := map[string][]*ast.File{}
		var order []string
		for _, f := range e.parseDir(fset, dir, "", "", overlay, true) {
			if groups[f.Name.Name] == nil {
				order = append(order, f.Name.Name)
			}
			groups[f.Name.Name] = append(groups[f.Name.Name], f)
		}
		for _, n := range order {
			if c := e.checkFiles(ctx, fset, groups[n], nil); c != nil {
				checks = append(checks, c)
			}
		}
	}
	return errs, checks
}

func kindName(o types.Object) string {
	switch x := o.(type) {
	case *types.Func:
		if sig, ok := x.Type().(*types.Signature); ok && sig.Recv() != nil {
			return "method"
		}
		return "function"
	case *types.Var:
		if x.IsField() {
			return "field"
		}
		return "variable"
	case *types.Const:
		return "constant"
	case *types.TypeName:
		return "type"
	case *types.Label:
		return "label"
	case *types.PkgName:
		return "import"
	}
	return "name"
}

// lineOffsets returns the offset where each line of s starts.
func lineOffsets(s string) []int {
	starts := []int{0}
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

func dedupe(s []string) []string {
	out := s[:0]
	for i, x := range s {
		if i == 0 || x != s[i-1] {
			out = append(out, x)
		}
	}
	return out
}
