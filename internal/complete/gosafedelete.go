package complete

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

// DeletePlan is what safely deleting a name changes.
type DeletePlan struct {
	Kind   string // function, method, type, field, variable, constant or parameter
	Name   string
	Usages []Location // uses the deletion would leave without a declaration
	Also   []string   // what goes with it: the methods of a type, a parameter's arguments
	Approx bool       // the usages are text matches, not resolved names
	EditPlan
}

// SafeDelete plans deleting the declaration of the name at req.Offset, like
// GoLand's Safe Delete. Uses that the deletion would leave behind are
// listed in Usages (uses inside what is deleted don't count); the edits
// remove the declaration with its comment, a type's methods, and a
// parameter's argument at every call, keep the calls of a deleted local
// variable's value, and remove imports nothing uses any more. The result
// is type-checked, and what it would break is in Problems.
func (e *GoEngine) SafeDelete(ctx context.Context, req GoRequest) (DeletePlan, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	defer e.endRequest()
	u, err := e.usages(ctx, req, nil)
	if errors.Is(err, ErrNoSymbol) {
		return DeletePlan{}, errors.New("nothing to delete at the caret")
	}
	if err != nil {
		return DeletePlan{}, err
	}
	obj := u.obj
	plan := DeletePlan{Name: obj.Name(), Kind: kindName(obj)}
	switch o := obj.(type) {
	case *types.Func, *types.TypeName, *types.Const:
	case *types.Var:
		if o.IsField() {
			plan.Kind = "field"
		}
	case *types.PkgName:
		return plan, fmt.Errorf("%s is an import; Optimize Imports removes unused ones", obj.Name())
	default:
		return plan, fmt.Errorf("%s is a %s, which Safe Delete doesn't handle", obj.Name(), kindName(obj))
	}
	if obj.Name() == "_" {
		return plan, errors.New("the blank identifier declares nothing")
	}
	if fn, ok := obj.(*types.Func); ok && obj.Parent() == obj.Pkg().Scope() && (fn.Name() == "init" || fn.Name() == "main" && fn.Pkg().Name() == "main") {
		return plan, fmt.Errorf("%s is called by Go itself", fn.Name())
	}
	rb, err := e.loadRefactor(ctx, req, u)
	if err != nil {
		return plan, err
	}
	in, ds := rb.in, rb.declSite
	if o := ds.sf.c.info.Defs[ds.id]; o != nil {
		obj = o // as this check sees it
	}

	// What to remove.
	var parent ast.Node
	if len(ds.path) >= 2 {
		parent = ds.path[len(ds.path)-2]
	}
	switch p := parent.(type) {
	case *ast.FuncDecl:
		in.removeFunc(&callee{sf: ds.sf, decl: p})
		if p.Recv != nil {
			plan.Kind = "method"
		}
	case *ast.TypeSpec:
		if err := in.deleteType(ds, p, obj, &plan); err != nil {
			return plan, err
		}
	case *ast.Field:
		if err := e.deleteField(ctx, req, rb, p, obj, &plan); err != nil {
			return plan, err
		}
		if plan.Kind == "parameter" {
			return plan, nil
		}
	case *ast.ValueSpec:
		if err := in.deleteSpec(ds, p, obj); err != nil {
			return plan, err
		}
	case *ast.AssignStmt:
		if err := in.deleteAssign(ds, p); err != nil {
			return plan, err
		}
	default:
		return plan, fmt.Errorf("%s is declared in a way Safe Delete doesn't handle", obj.Name())
	}

	// The uses left behind.
	for _, l := range u.locs {
		if l.Decl {
			continue
		}
		if s := in.locate(l); s != nil && in.removed(s.sf.path, s.at) {
			continue
		}
		plan.Usages = append(plan.Usages, l)
	}

	if err := e.verifyRefactor(ctx, rb, &plan.EditPlan); err != nil {
		return plan, err
	}
	plan.CaretPath = req.Filename
	plan.CaretAt = in.newOffset(req.Filename, req.Offset)
	if ds.sf.path == req.Filename && in.declEdit != nil {
		plan.CaretAt = in.newOffset(req.Filename, in.declEdit.start)
	}
	in.complete(&plan.EditPlan)
	return plan, nil
}

// removed reports whether off of the file is in text an edit removes or
// replaces.
func (in *inliner) removed(path string, off int) bool {
	for _, ed := range in.edits[path] {
		if ed.start <= off && off < ed.end {
			return true
		}
	}
	return false
}

// deleteType removes a type and its methods.
func (in *inliner) deleteType(ds *site, spec *ast.TypeSpec, obj types.Object, plan *DeletePlan) error {
	sf := ds.sf
	src := in.texts[sf.path]
	var gd *ast.GenDecl
	for _, n := range ds.path {
		if g, ok := n.(*ast.GenDecl); ok {
			gd = g
		}
	}
	var start, end int
	if gd != nil && len(gd.Specs) == 1 {
		start, end = docStart(src, sf.off(gd.Pos())), sf.off(gd.End())
	} else {
		start, end = docStart(src, sf.off(spec.Pos())), sf.off(spec.End())
	}
	start, end = wholeLines(src, start, end, gd != nil && len(gd.Specs) == 1)
	in.declEdit = in.add(sf, start, end, text(""))
	decl := in.declEdit
	defer func() { in.declEdit = decl }()

	// Its methods, in any file of the package.
	for _, f := range sf.c.files {
		tf := sf.c.fset.File(f.FileStart)
		mf := in.files[tf.Name()]
		if mf == nil {
			continue
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || len(fd.Recv.List) == 0 {
				continue
			}
			t := fd.Recv.List[0].Type
			for {
				switch x := t.(type) {
				case *ast.StarExpr:
					t = x.X
					continue
				case *ast.IndexExpr:
					t = x.X
					continue
				case *ast.IndexListExpr:
					t = x.X
					continue
				case *ast.ParenExpr:
					t = x.X
					continue
				}
				break
			}
			if id, ok := t.(*ast.Ident); ok && mf.c.info.Uses[id] == obj {
				in.removeFunc(&callee{sf: mf, decl: fd})
				plan.Also = append(plan.Also, "method "+fd.Name.Name)
			}
		}
	}
	return nil
}

// deleteField removes a struct field, an interface method, or a parameter
// with its argument at every call.
func (e *GoEngine) deleteField(ctx context.Context, req GoRequest, rb *refactorBase, field *ast.Field, obj types.Object, plan *DeletePlan) error {
	in, ds := rb.in, rb.declSite
	sf := ds.sf
	src := in.texts[sf.path]
	var list *ast.FieldList
	var owner ast.Node
	for i := len(ds.path) - 2; i >= 1; i-- {
		if l, ok := ds.path[i].(*ast.FieldList); ok && containsField(l, field) {
			list, owner = l, ds.path[i-1]
			break
		}
	}
	switch o := owner.(type) {
	case *ast.StructType:
		plan.Kind = "field"
	case *ast.InterfaceType:
		plan.Kind = "method"
	case *ast.FuncDecl:
		return fmt.Errorf("%s is the receiver", obj.Name())
	case *ast.FuncType:
		var fd *ast.FuncDecl
		for _, n := range ds.path {
			if f, ok := n.(*ast.FuncDecl); ok && f.Type == o {
				fd = f
			}
		}
		switch {
		case fd == nil:
			return fmt.Errorf("%s belongs to a function literal or type; only parameters of declared functions can be deleted", obj.Name())
		case list == fd.Recv:
			return fmt.Errorf("%s is the receiver", obj.Name())
		case list != o.Params:
			return fmt.Errorf("%s is a named result; change the results with Change Signature", obj.Name())
		}
		return e.deleteParam(ctx, req, rb, fd, obj, plan)
	default:
		return fmt.Errorf("%s is declared in a way Safe Delete doesn't handle", obj.Name())
	}
	if len(field.Names) > 1 {
		var keep []string
		for _, n := range field.Names {
			if n != ds.id {
				keep = append(keep, n.Name)
			}
		}
		in.declEdit = in.add(sf, sf.off(field.Names[0].Pos()), sf.off(field.Names[len(field.Names)-1].End()), text(strings.Join(keep, ", ")))
		return nil
	}
	start, end := docStart(src, sf.off(field.Pos())), sf.off(field.End())
	if le := strings.IndexByte(src[end:], '\n'); le >= 0 && strings.HasPrefix(strings.TrimSpace(src[end:end+le]), "//") {
		end += le
	}
	start, end = wholeLines(src, start, end, false)
	in.declEdit = in.add(sf, start, end, text(""))
	return nil
}

func containsField(l *ast.FieldList, f *ast.Field) bool {
	for _, x := range l.List {
		if x == f {
			return true
		}
	}
	return false
}

// deleteParam removes a parameter with Change Signature.
func (e *GoEngine) deleteParam(ctx context.Context, req GoRequest, rb *refactorBase, fd *ast.FuncDecl, obj types.Object, plan *DeletePlan) error {
	plan.Kind = "parameter"
	for _, l := range rbLocs(rb) {
		plan.Usages = append(plan.Usages, l)
	}
	at := rb.declSite.sf.off(fd.Name.Pos())
	freq := req
	freq.Offset = at
	t, err := e.sigTarget(ctx, freq)
	if err != nil {
		return err
	}
	ch := SigChange{Name: t.info.Name, Results: t.info.Results}
	found := false
	for _, p := range t.info.Params {
		if p.Name == obj.Name() && !found {
			found = true
			continue
		}
		ch.Params = append(ch.Params, p)
	}
	if !found {
		return fmt.Errorf("%s could not be found among %s's parameters", obj.Name(), t.info.Name)
	}
	if t.info.Calls > 0 {
		plan.Also = append(plan.Also, "its argument in "+plural(t.info.Calls, "call", "calls"))
	}
	ep, err := e.changeSignature(ctx, freq, ch)
	if err != nil {
		return err
	}
	plan.EditPlan = ep
	return nil
}

// rbLocs turns a refactoring's uses into locations.
func rbLocs(rb *refactorBase) []Location {
	var out []Location
	for _, s := range rb.uses {
		text := rb.in.texts[s.sf.path]
		ls := strings.LastIndexByte(text[:s.at], '\n') + 1
		le := strings.IndexByte(text[s.at:], '\n')
		if le < 0 {
			le = len(text)
		} else {
			le += s.at
		}
		out = append(out, Location{Path: s.sf.path, Line: s.sf.line(s.id.Pos()) - 1, Col: s.at - ls, Len: len(s.id.Name), Text: text[ls:le]})
	}
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// deleteSpec removes a name declared with var or const.
func (in *inliner) deleteSpec(ds *site, spec *ast.ValueSpec, obj types.Object) error {
	sf := ds.sf
	src := in.texts[sf.path]
	info := sf.c.info
	var gd *ast.GenDecl
	var local bool
	for _, n := range ds.path {
		switch x := n.(type) {
		case *ast.GenDecl:
			gd = x
		case *ast.FuncDecl, *ast.FuncLit:
			local = true
		}
	}
	idx := 0
	for i, n := range spec.Names {
		if n == ds.id {
			idx = i
		}
	}
	at := func(n ast.Node) string { return src[sf.off(n.Pos()):sf.off(n.End())] }

	// In a const group, the specs after it may repeat its value (the next
	// one gets it written out) or count with iota.
	if gd != nil && gd.Tok == token.CONST && len(spec.Values) > 0 && len(spec.Names) == 1 {
		for i, sp := range gd.Specs {
			if sp != ast.Spec(spec) || i+1 >= len(gd.Specs) {
				continue
			}
			if next := gd.Specs[i+1].(*ast.ValueSpec); len(next.Values) == 0 && len(next.Names) == len(spec.Values) {
				v := ""
				if spec.Type != nil {
					v = " " + at(spec.Type)
				}
				v += " = "
				for j, x := range spec.Values {
					if j > 0 {
						v += ", "
					}
					v += at(x)
				}
				end := sf.off(next.Names[len(next.Names)-1].End())
				in.add(sf, end, end, text(v))
			}
		}
	}
	if gd != nil && gd.Tok == token.CONST && len(spec.Names) == 1 && usesIota(gd) {
		for i, sp := range gd.Specs {
			if sp == ast.Spec(spec) && i+1 < len(gd.Specs) {
				in.warn = append(in.warn, fmt.Sprintf("the constants after %s count with iota; their values would go down by one", obj.Name()))
			}
		}
	}

	if len(spec.Names) > 1 {
		if len(spec.Values) != 0 && len(spec.Values) != len(spec.Names) {
			in.declEdit = in.add(sf, sf.off(ds.id.Pos()), sf.off(ds.id.End()), text("_"))
			return nil
		}
		var names, vals []string
		for i, n := range spec.Names {
			if i == idx {
				continue
			}
			names = append(names, n.Name)
			if len(spec.Values) > 0 {
				vals = append(vals, at(spec.Values[i]))
			}
		}
		repl := strings.Join(names, ", ")
		if spec.Type != nil {
			repl += " " + at(spec.Type)
		}
		if len(vals) > 0 {
			repl += " = " + strings.Join(vals, ", ")
		}
		in.declEdit = in.add(sf, sf.off(spec.Pos()), sf.off(spec.End()), text(repl))
		if len(spec.Values) > 0 && !pureExpr(info, spec.Values[idx]) {
			in.warn = append(in.warn, fmt.Sprintf("the calls in %s's value, %s, would no longer run", obj.Name(), at(spec.Values[idx])))
		}
		return nil
	}

	var start, end int
	if gd != nil && len(gd.Specs) == 1 {
		start, end = docStart(src, sf.off(gd.Pos())), sf.off(gd.End())
	} else {
		start, end = docStart(src, sf.off(spec.Pos())), sf.off(spec.End())
	}
	if le := strings.IndexByte(src[end:], '\n'); le >= 0 && strings.HasPrefix(strings.TrimSpace(src[end:end+le]), "//") {
		end += le
	}
	keep := ""
	if len(spec.Values) == 1 && !pureExpr(info, spec.Values[0]) {
		if local {
			keep = keepEffects(at(spec.Values[0]), spec.Values[0])
		} else {
			in.warn = append(in.warn, fmt.Sprintf("the calls in %s's value, %s, would no longer run", obj.Name(), at(spec.Values[0])))
		}
	}
	if keep == "" {
		start, end = wholeLines(src, start, end, !local && gd != nil && len(gd.Specs) == 1)
	} else if gd != nil && len(gd.Specs) > 1 {
		return fmt.Errorf("%s's value has calls; move it out of the group first", obj.Name())
	}
	in.declEdit = in.add(sf, start, end, text(keep))
	return nil
}

// deleteAssign removes a name declared with :=.
func (in *inliner) deleteAssign(ds *site, st *ast.AssignStmt) error {
	sf := ds.sf
	src := in.texts[sf.path]
	if st.Tok != token.DEFINE {
		return fmt.Errorf("%s is declared in a way Safe Delete doesn't handle", ds.id.Name)
	}
	if len(st.Lhs) > 1 {
		in.declEdit = in.add(sf, sf.off(ds.id.Pos()), sf.off(ds.id.End()), text("_"))
		return nil
	}
	start, end := sf.off(st.Pos()), sf.off(st.End())
	keep := ""
	if v := st.Rhs[0]; !pureExpr(sf.c.info, v) {
		keep = keepEffects(src[sf.off(v.Pos()):sf.off(v.End())], v)
	}
	if keep == "" {
		start, end = wholeLines(src, start, end, false)
	}
	in.declEdit = in.add(sf, start, end, text(keep))
	return nil
}

// keepEffects is a statement that still evaluates a deleted value.
func keepEffects(text string, x ast.Expr) string {
	if isCallOrRecv(x) {
		return text
	}
	return "_ = " + text
}

func usesIota(gd *ast.GenDecl) bool {
	found := false
	for _, sp := range gd.Specs {
		ast.Inspect(sp, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == "iota" {
				found = true
			}
			return !found
		})
	}
	return found
}
