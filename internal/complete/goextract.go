package complete

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"go/types"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// TextEdit replaces the bytes [Start, End) of a file's text with New.
type TextEdit struct {
	Start, End int
	New        string
}

// ExtractPlan is what extracting a function changes in the file.
type ExtractPlan struct {
	Signature string     // "func name(a int, s string) (int, error)"; name is "‹name›" when none was given
	Call      string     // the code that replaces the selection
	Edits     []TextEdit // offsets in the request's text, in order
	CallAt    int        // where the call starts in the edited text
	Problems  []string   // compile errors the extraction would cause
}

// Extract plans extracting the code in [start, end) of req.Src, a sequence
// of whole statements or one expression inside a function, into a new
// function or method called name, declared after the enclosing function.
// Variables of the enclosing function that the code reads become
// parameters; variables it declares or changes that are used after it
// become results. With name "", only the signature is worked out (for the
// dialog that asks for the name).
func (e *GoEngine) Extract(ctx context.Context, req GoRequest, start, end int, name string) (ExtractPlan, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	defer e.endRequest()
	if e.imp == nil {
		e.imp = newGoImporter()
	}
	src := req.Src
	if start < 0 || end > len(src) || start > end {
		return ExtractPlan{}, errors.New("select the code to extract")
	}
	for start < end && isSpace(src[start]) {
		start++
	}
	for end > start && (isSpace(src[end-1]) || src[end-1] == ';') {
		end--
	}
	if start == end {
		return ExtractPlan{}, errors.New("select the code to extract")
	}
	if name != "" && !token.IsIdentifier(name) {
		return ExtractPlan{}, fmt.Errorf("%q is not a valid Go name", name)
	}
	e.imp.begin(ctx, filepath.Dir(req.Filename))
	chk := e.check(ctx, req.Filename, src, req.Overlay, strings.HasSuffix(req.Filename, "_test.go"))
	if chk == nil {
		return ExtractPlan{}, errors.New("the file could not be read as Go")
	}
	tf := chk.fset.File(chk.cur.FileStart)
	if tf == nil || end > tf.Size() {
		return ExtractPlan{}, errors.New("the file could not be read as Go")
	}
	off := func(p token.Pos) int { return tf.Offset(p) }

	// The enclosing function.
	var fn *ast.FuncDecl
	for _, d := range chk.cur.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && f.Body != nil && off(f.Body.Lbrace) < start && end <= off(f.Body.Rbrace) {
			fn = f
		}
	}
	if fn == nil {
		return ExtractPlan{}, errors.New("select code inside a function")
	}

	x := &extraction{chk: chk, fn: fn, off: off, src: src, start: start, end: end}
	if err := x.selectCode(); err != nil {
		return ExtractPlan{}, err
	}
	if err := x.analyze(); err != nil {
		return ExtractPlan{}, err
	}
	plan, err := x.generate(name)
	if err != nil || name == "" {
		return plan, err
	}

	// Name clashes, then the type checker's view of the result.
	if x.method {
		if o, _, _ := types.LookupFieldOrMethod(x.recvType, true, chk.pkg, name); o != nil {
			return plan, fmt.Errorf("%s already has a field or method %s", types.TypeString(x.recvType, x.qf), name)
		}
	} else if chk.pkg.Scope().Lookup(name) != nil {
		return plan, fmt.Errorf("the package already declares %s", name)
	}
	var b strings.Builder
	last := 0
	for _, ed := range plan.Edits {
		b.WriteString(src[last:ed.Start])
		b.WriteString(ed.New)
		last = ed.End
	}
	b.WriteString(src[last:])
	base := map[string]string{req.Filename: src}
	for p, s := range req.Overlay {
		base[p] = s
	}
	after := map[string]string{req.Filename: b.String()}
	for p, s := range req.Overlay {
		after[p] = s
	}
	root, _ := moduleOf(filepath.Dir(req.Filename))
	dirs := []string{filepath.Dir(req.Filename)}
	beforeErrs, _ := e.checkDirs(ctx, dirs, base, root)
	afterErrs, _ := e.checkDirs(ctx, dirs, after, root)
	plan.Problems = newErrors(beforeErrs, afterErrs, func(s string) string { return s })
	return plan, ctx.Err()
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// extraction is the analysis of one selection.
type extraction struct {
	chk        *checked
	fn         *ast.FuncDecl
	off        func(token.Pos) int
	src        string
	start, end int

	stmts []ast.Stmt // the selected statements, or
	expr  ast.Expr   // the selected expression

	params  []*types.Var // read inside, declared before it in the function
	results []*types.Var // declared or changed inside and used after it
	defined map[*types.Var]bool
	method  bool // uses the receiver (or its type parameters)
	generic bool // uses the function's type parameters

	recvType types.Type
	qf       types.Qualifier
}

// selectCode finds the statements or the expression selected.
func (x *extraction) selectCode() error {
	var found []ast.Stmt
	var lists [][]ast.Stmt
	ast.Inspect(x.fn.Body, func(n ast.Node) bool {
		switch b := n.(type) {
		case *ast.BlockStmt:
			lists = append(lists, b.List)
		case *ast.CaseClause:
			lists = append(lists, b.Body)
		case *ast.CommClause:
			lists = append(lists, b.Body)
		}
		return true
	})
	for _, list := range lists {
		var in []ast.Stmt
		ok := true
		for _, s := range list {
			ss, se := x.off(s.Pos()), x.off(s.End())
			switch {
			case ss >= x.start && se <= x.end:
				in = append(in, s)
			case se <= x.start || ss >= x.end:
			default:
				ok = false // cut in the middle
			}
		}
		if !ok || len(in) == 0 {
			continue
		}
		first, last := x.off(in[0].Pos()), x.off(in[len(in)-1].End())
		if first == x.start && onlyComments(x.src[last:x.end]) {
			found = in
			x.end = last
		}
	}
	if found != nil {
		x.stmts = found
		for _, s := range found {
			if _, ok := s.(*ast.LabeledStmt); ok {
				return errors.New("the selection starts a labeled statement")
			}
		}
		return nil
	}

	// One expression.
	var parent ast.Node
	var stack []ast.Node
	ast.Inspect(x.fn.Body, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return false
		}
		if e, ok := n.(ast.Expr); ok && x.expr == nil && x.off(e.Pos()) == x.start && x.off(e.End()) == x.end {
			x.expr = e
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}
		}
		stack = append(stack, n)
		return true
	})
	if x.expr == nil {
		return errors.New("select whole statements or one expression")
	}
	for {
		p, ok := x.expr.(*ast.ParenExpr)
		if !ok {
			break
		}
		x.expr = p.X
	}
	tv, ok := x.chk.info.Types[x.expr]
	switch {
	case !ok || tv.Type == nil:
		return errors.New("select whole statements or one expression")
	case tv.IsType():
		return errors.New("the selection is a type, not a value")
	case tv.IsBuiltin():
		return errors.New("the selection is a builtin function")
	}
	if t, ok := tv.Type.(*types.Tuple); ok && t.Len() == 0 {
		return errors.New("the selection has no value; select the whole statement")
	}
	switch p := parent.(type) {
	case *ast.AssignStmt:
		for _, l := range p.Lhs {
			if l == x.expr {
				return errors.New("the selection is assigned to")
			}
		}
	case *ast.UnaryExpr:
		if p.Op == token.AND {
			return errors.New("the selection's address is taken")
		}
	case *ast.IncDecStmt:
		return errors.New("the selection is assigned to")
	case *ast.RangeStmt:
		if p.Key == x.expr || p.Value == x.expr {
			return errors.New("the selection is assigned to")
		}
	case *ast.SelectorExpr:
		if p.Sel == x.expr {
			return errors.New("select the whole selector expression")
		}
	case *ast.KeyValueExpr:
		if p.Key == x.expr {
			if _, ok := x.chk.info.Uses[x.expr.(*ast.Ident)].(*types.Var); ok {
				return errors.New("the selection is a field name")
			}
		}
	}
	return nil
}

// onlyComments reports whether s is whitespace and line comments only.
func onlyComments(s string) bool {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "//") {
			return false
		}
	}
	return true
}

func (x *extraction) nodes() []ast.Node {
	if x.expr != nil {
		return []ast.Node{x.expr}
	}
	out := make([]ast.Node, len(x.stmts))
	for i, s := range x.stmts {
		out[i] = s
	}
	return out
}

func (x *extraction) inside(p token.Pos) bool {
	o := x.off(p)
	return o >= x.start && o < x.end
}

// analyze finds the parameters and results and refuses code whose meaning
// would change in a function of its own.
func (x *extraction) analyze() error {
	info := x.chk.info
	inFn := func(p token.Pos) bool { return p >= x.fn.Pos() && p < x.fn.End() }
	var recv *types.Var
	if x.fn.Recv != nil && len(x.fn.Recv.List) > 0 && len(x.fn.Recv.List[0].Names) > 0 {
		recv, _ = info.Defs[x.fn.Recv.List[0].Names[0]].(*types.Var)
	}
	if x.fn.Recv != nil && len(x.fn.Recv.List) > 0 {
		x.recvType = info.Types[x.fn.Recv.List[0].Type].Type
	}

	x.defined = map[*types.Var]bool{}
	read := map[*types.Var]bool{}
	changed := map[*types.Var]bool{}
	var order []*types.Var
	note := func(v *types.Var) {
		if !read[v] && !changed[v] {
			order = append(order, v)
		}
	}
	outer := func(id *ast.Ident) *types.Var {
		v, ok := info.Uses[id].(*types.Var)
		if !ok || v.IsField() || !inFn(v.Pos()) || x.inside(v.Pos()) {
			return nil
		}
		return v
	}
	// root returns the variable at the root of an assigned expression whose
	// change is lost when the variable is copied: x, x.f and x[i] of a
	// struct or array value.
	var root func(e ast.Expr, direct bool) *ast.Ident
	root = func(e ast.Expr, direct bool) *ast.Ident {
		switch t := e.(type) {
		case *ast.Ident:
			return t
		case *ast.ParenExpr:
			return root(t.X, direct)
		case *ast.SelectorExpr:
			if tv, ok := info.Types[t.X]; ok && isValueAggregate(tv.Type) {
				return root(t.X, false)
			}
		case *ast.IndexExpr:
			if tv, ok := info.Types[t.X]; ok && isArray(tv.Type) {
				return root(t.X, false)
			}
		}
		return nil
	}
	writeOnly := map[*ast.Ident]bool{}
	change := func(e ast.Expr, plain bool) {
		if id := root(e, true); id != nil {
			if v := outer(id); v != nil {
				note(v)
				changed[v] = true
				if plain && id == e {
					writeOnly[id] = true
				}
			}
		}
	}

	var problem error
	loops := 0 // enclosing for, switch and select statements inside the selection
	labels := map[string]bool{}
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		if problem != nil {
			return false
		}
		switch s := n.(type) {
		case *ast.FuncLit:
			// Its returns and branches are its own; only names matter.
			ast.Inspect(s.Body, func(m ast.Node) bool {
				if id, ok := m.(*ast.Ident); ok {
					x.ident(id, outer, note, read, recv)
				}
				return true
			})
			ast.Inspect(s.Type, func(m ast.Node) bool {
				if id, ok := m.(*ast.Ident); ok {
					x.ident(id, outer, note, read, recv)
				}
				return true
			})
			return false
		case *ast.ReturnStmt:
			problem = errors.New("the selection contains a return statement")
		case *ast.DeferStmt:
			problem = errors.New("the selection contains defer, which would run when the new function returns")
		case *ast.LabeledStmt:
			labels[s.Label.Name] = true
		case *ast.BranchStmt:
			switch {
			case s.Tok == token.FALLTHROUGH && loops == 0:
				problem = errors.New("the selection contains fallthrough")
			case s.Label != nil && !labels[s.Label.Name] && !x.labelInside(s.Label.Name):
				problem = fmt.Errorf("the selection contains %s to a label outside it", s.Tok)
			case s.Label == nil && s.Tok != token.FALLTHROUGH && loops == 0:
				problem = fmt.Errorf("the selection contains %s for a loop outside it", s.Tok)
			case s.Tok == token.GOTO && s.Label == nil:
				problem = errors.New("the selection contains goto")
			}
		case *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			if r, ok := s.(*ast.RangeStmt); ok && r.Tok == token.ASSIGN {
				if r.Key != nil {
					change(r.Key, true)
				}
				if r.Value != nil {
					change(r.Value, true)
				}
			}
			loops++
			ast.Inspect(s, func(m ast.Node) bool {
				if m == s {
					return true
				}
				if m == nil {
					return false
				}
				return visit(m)
			})
			loops--
			return false
		case *ast.AssignStmt:
			for _, l := range s.Lhs {
				id, isIdent := l.(*ast.Ident)
				switch {
				case s.Tok != token.DEFINE:
					change(l, s.Tok == token.ASSIGN)
				case isIdent && info.Defs[id] == nil:
					change(l, true) // redeclared by :=, so assigned
				}
			}
		case *ast.IncDecStmt:
			change(s.X, false)
		case *ast.UnaryExpr:
			if s.Op == token.AND {
				if id := root(s.X, true); id != nil && outer(id) != nil {
					problem = fmt.Errorf("the selection takes the address of %s", id.Name)
				}
			}
		case *ast.CallExpr:
			// A pointer method called on a struct variable changes it.
			if se, ok := s.Fun.(*ast.SelectorExpr); ok {
				if sel := info.Selections[se]; sel != nil && sel.Kind() == types.MethodVal {
					if sig, ok := sel.Obj().Type().(*types.Signature); ok && sig.Recv() != nil {
						if _, ptr := sig.Recv().Type().(*types.Pointer); ptr {
							if tv, ok := info.Types[se.X]; ok && !isPointer(tv.Type) {
								change(se.X, false)
							}
						}
					}
				}
			}
		case *ast.Ident:
			if !writeOnly[s] {
				x.ident(s, outer, note, read, recv)
			}
			if v, ok := info.Defs[s].(*types.Var); ok && v != nil && !v.IsField() {
				x.defined[v] = true
			}
		}
		return problem == nil
	}
	for _, n := range x.nodes() {
		ast.Inspect(n, func(m ast.Node) bool {
			if m == nil {
				return false
			}
			return visit(m)
		})
	}
	if problem != nil {
		return problem
	}
	if x.method && x.fn.Recv == nil {
		x.method = false
	}
	if x.generic && x.fn.Recv != nil {
		x.method, x.generic = true, false // the type parameters are the receiver's
	}

	// Results: what the selection declares or changes that is used later.
	usedAfter := map[*types.Var]bool{}
	for id, o := range info.Uses {
		v, ok := o.(*types.Var)
		if !ok || x.inside(id.Pos()) || !inFn(id.Pos()) {
			continue
		}
		usedAfter[v] = true
	}
	if x.expr == nil {
		var defs []*types.Var
		for v := range x.defined {
			if usedAfter[v] {
				defs = append(defs, v)
			}
		}
		sort.Slice(defs, func(i, j int) bool { return defs[i].Pos() < defs[j].Pos() })
		x.results = append(x.results, defs...)
		for _, v := range order {
			if changed[v] && usedAfter[v] {
				x.results = append(x.results, v)
			}
		}
	}
	for _, v := range order {
		if read[v] || changed[v] && usedAfter[v] {
			x.params = append(x.params, v)
		}
	}

	// Qualify types as the file imports them.
	names := map[string]string{}
	for _, im := range x.chk.cur.Imports {
		path, _ := strconv.Unquote(im.Path.Value)
		switch {
		case im.Name != nil && im.Name.Name != "_" && im.Name.Name != ".":
			names[path] = im.Name.Name
		case im.Name == nil:
			if pn, ok := info.Implicits[im].(*types.PkgName); ok {
				names[path] = pn.Name()
			}
		}
	}
	x.qf = func(p *types.Package) string {
		if p == nil || p == x.chk.pkg {
			return ""
		}
		if n, ok := names[p.Path()]; ok {
			return n
		}
		return p.Name()
	}
	return nil
}

// ident notes a name read in the selection.
func (x *extraction) ident(id *ast.Ident, outer func(*ast.Ident) *types.Var, note func(*types.Var), read map[*types.Var]bool, recv *types.Var) {
	o := x.chk.info.Uses[id]
	if tn, ok := o.(*types.TypeName); ok {
		if _, isTP := tn.Type().(*types.TypeParam); isTP && x.fn.Pos() <= tn.Pos() && tn.Pos() < x.fn.End() {
			x.generic = true
		}
		return
	}
	v := outer(id)
	if v == nil {
		return
	}
	if v == recv {
		x.method = true
		return
	}
	note(v)
	read[v] = true
}

// labelInside reports whether a label is declared in the selection.
func (x *extraction) labelInside(name string) bool {
	found := false
	for _, n := range x.nodes() {
		ast.Inspect(n, func(m ast.Node) bool {
			if l, ok := m.(*ast.LabeledStmt); ok && l.Label.Name == name {
				found = true
			}
			return !found
		})
	}
	return found
}

func isPointer(t types.Type) bool {
	_, ok := t.Underlying().(*types.Pointer)
	return ok
}

func isArray(t types.Type) bool {
	_, ok := t.Underlying().(*types.Array)
	return ok
}

func isValueAggregate(t types.Type) bool {
	switch t.Underlying().(type) {
	case *types.Struct, *types.Array:
		return true
	}
	return false
}

// generate writes the new function and the call.
func (x *extraction) generate(name string) (ExtractPlan, error) {
	shown := name
	if shown == "" {
		shown = "‹name›"
	}
	var params []string
	var args []string
	for _, v := range x.params {
		params = append(params, v.Name()+" "+types.TypeString(v.Type(), x.qf))
		args = append(args, v.Name())
	}
	var results []string
	if x.expr != nil {
		t := x.chk.info.Types[x.expr].Type
		if tup, ok := t.(*types.Tuple); ok {
			for i := 0; i < tup.Len(); i++ {
				results = append(results, types.TypeString(types.Default(tup.At(i).Type()), x.qf))
			}
		} else {
			results = append(results, types.TypeString(types.Default(t), x.qf))
		}
	} else {
		for _, v := range x.results {
			results = append(results, types.TypeString(v.Type(), x.qf))
		}
	}
	head := "func "
	call := shown + "(" + strings.Join(args, ", ") + ")"
	if x.method {
		r := x.fn.Recv.List[0]
		head += "(" + x.src[x.off(r.Pos()):x.off(r.End())] + ") "
		call = r.Names[0].Name + "." + call
	}
	head += shown
	if x.generic && x.fn.Type.TypeParams != nil {
		tp := x.fn.Type.TypeParams
		head += x.src[x.off(tp.Opening) : x.off(tp.Closing)+1]
	}
	head += "(" + strings.Join(params, ", ") + ")"
	switch len(results) {
	case 0:
	case 1:
		head += " " + results[0]
	default:
		head += " (" + strings.Join(results, ", ") + ")"
	}
	plan := ExtractPlan{Signature: head}
	if name == "" {
		return plan, nil
	}

	// The body: the selection, indented one level.
	var body string
	if x.expr != nil {
		body = "\treturn " + x.src[x.start:x.end] + "\n"
	} else {
		lineStart := strings.LastIndexByte(x.src[:x.start], '\n') + 1
		indent := x.src[lineStart:x.start]
		if strings.TrimSpace(indent) != "" {
			indent = leadingSpace(indent)
		}
		var b strings.Builder
		for i, line := range strings.Split(x.src[x.start:x.end], "\n") {
			if i > 0 {
				line = strings.TrimPrefix(line, indent)
			}
			if strings.TrimSpace(line) == "" {
				b.WriteString("\n")
				continue
			}
			b.WriteString("\t" + line + "\n")
		}
		if len(x.results) > 0 {
			var rs []string
			for _, v := range x.results {
				rs = append(rs, v.Name())
			}
			b.WriteString("\treturn " + strings.Join(rs, ", ") + "\n")
		}
		body = b.String()
	}
	fnText := head + " {\n" + body + "}"
	if formatted, err := format.Source([]byte("package p\n\n" + fnText)); err == nil {
		fnText = strings.TrimSpace(strings.TrimPrefix(string(formatted), "package p\n\n"))
	}

	// The call, and the variables it assigns.
	if x.expr == nil && len(x.results) > 0 {
		var lhs []string
		var predeclare []string
		allNew := true
		for _, v := range x.results {
			lhs = append(lhs, v.Name())
			if !x.defined[v] {
				allNew = false
			}
		}
		op := " := "
		if !allNew {
			op = " = "
			for _, v := range x.results {
				if x.defined[v] {
					predeclare = append(predeclare, "var "+v.Name()+" "+types.TypeString(v.Type(), x.qf))
				}
			}
		}
		lineStart := strings.LastIndexByte(x.src[:x.start], '\n') + 1
		indent := leadingSpace(x.src[lineStart:x.start])
		pre := ""
		for _, p := range predeclare {
			pre += p + "\n" + indent
		}
		call = pre + strings.Join(lhs, ", ") + op + call
	}
	plan.Call = call
	insertAt := x.off(x.fn.End())
	plan.Edits = []TextEdit{
		{Start: x.start, End: x.end, New: call},
		{Start: insertAt, End: insertAt, New: "\n\n" + fnText},
	}
	if i := strings.LastIndex(call, "\n"); i >= 0 {
		plan.CallAt = x.start + i + 1 + len(leadingSpace(call[i+1:]))
	} else {
		plan.CallAt = x.start
	}
	return plan, nil
}

func leadingSpace(s string) string {
	return s[:len(s)-len(strings.TrimLeft(s, " \t"))]
}

// newErrors returns the errors in after that are not in before, comparing
// messages after norm.
func newErrors(before, after []checkErr, norm func(string) string) []string {
	seen := map[string]int{}
	for _, m := range before {
		seen[m.msg]++
	}
	var out []string
	for _, m := range after {
		k := norm(m.msg)
		if seen[k] > 0 {
			seen[k]--
			continue
		}
		out = append(out, m.at+": "+m.msg)
	}
	sort.Strings(out)
	return dedupe(out)
}
