package complete

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// ExprChoice is an expression that Extract Variable can take.
type ExprChoice struct {
	Start, End int
	Text       string // on one line, shortened
}

// VariablePlan is what extracting a variable changes in the file.
type VariablePlan struct {
	Name        string // the suggested name, when none was given
	Occurrences int    // identical occurrences that "all" replaces, the selected one included
	Edits       []TextEdit
	DeclAt      int // where the new variable's name is in the edited text
	Problems    []string
}

// varTarget is a selected expression and where its variable goes.
type varTarget struct {
	chk  *checked
	off  func(token.Pos) int
	src  string
	fn   *ast.FuncDecl
	path []ast.Node // from the function's body to the expression
	expr ast.Expr
	stmt ast.Stmt   // the statement the declaration goes before
	list []ast.Stmt // the statement list stmt is in
	what string     // what the expression is, in messages; "the selection" by default
}

func (t *varTarget) noun() string {
	if t.what != "" {
		return t.what
	}
	return "the selection"
}

// prepareGo type-checks the request's package and returns offset
// conversion for its file.
func (e *GoEngine) prepareGo(ctx context.Context, req GoRequest) (*checked, func(token.Pos) int, int, error) {
	if e.imp == nil {
		e.imp = newGoImporter()
	}
	e.imp.begin(ctx, filepath.Dir(req.Filename))
	chk := e.check(ctx, req.Filename, req.Src, req.Overlay, strings.HasSuffix(req.Filename, "_test.go"))
	if chk == nil {
		return nil, nil, 0, errors.New("the file could not be read as Go")
	}
	tf := chk.fset.File(chk.cur.FileStart)
	if tf == nil {
		return nil, nil, 0, errors.New("the file could not be read as Go")
	}
	return chk, func(p token.Pos) int { return tf.Offset(p) }, tf.Size(), nil
}

func enclosingFunc(chk *checked, off func(token.Pos) int, start, end int) *ast.FuncDecl {
	for _, d := range chk.cur.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && f.Body != nil && off(f.Body.Lbrace) < start && end <= off(f.Body.Rbrace) {
			return f
		}
	}
	return nil
}

// pathTo returns the nodes under root that contain [start, end], outermost
// first.
func pathTo(root ast.Node, off func(token.Pos) int, start, end int) []ast.Node {
	var path []ast.Node
	ast.Inspect(root, func(n ast.Node) bool {
		if n == nil {
			return false
		}
		if ft, ok := n.(*ast.FuncType); ok && start < off(ft.Params.Pos()) {
			// A declaration's type starts at "func", before its receiver
			// and name.
			for _, p := range path {
				if fd, ok := p.(*ast.FuncDecl); ok && fd.Type == ft {
					return false
				}
			}
		}
		if off(n.Pos()) <= start && end <= off(n.End()) {
			path = append(path, n)
			return true
		}
		return false
	})
	return path
}

// Expressions lists the expressions around offset that a variable can be
// extracted from, innermost first, for the user to choose when nothing is
// selected.
func (e *GoEngine) Expressions(ctx context.Context, req GoRequest, offset int) ([]ExprChoice, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	defer e.endRequest()
	chk, off, size, err := e.prepareGo(ctx, req)
	if err != nil {
		return nil, err
	}
	if offset < 0 || offset > size {
		return nil, errors.New("the caret is outside the file")
	}
	fn := enclosingFunc(chk, off, offset, offset)
	if fn == nil {
		return nil, errors.New("the caret is not inside a function")
	}
	path := pathTo(fn.Body, off, offset, offset)
	var out []ExprChoice
	seen := map[[2]int]bool{}
	for i := len(path) - 1; i >= 0; i-- {
		if _, ok := path[i].(ast.Stmt); ok {
			break
		}
		x, ok := path[i].(ast.Expr)
		if !ok {
			continue
		}
		if _, paren := x.(*ast.ParenExpr); paren {
			continue
		}
		t := &varTarget{chk: chk, off: off, src: req.Src, fn: fn, path: path[:i+1], expr: x}
		if t.check() != nil {
			continue
		}
		r := [2]int{off(x.Pos()), off(x.End())}
		if seen[r] {
			continue
		}
		seen[r] = true
		text := strings.Join(strings.Fields(req.Src[r[0]:r[1]]), " ")
		if len(text) > 70 {
			text = text[:67] + "…"
		}
		out = append(out, ExprChoice{Start: r[0], End: r[1], Text: text})
	}
	if len(out) == 0 {
		return nil, errors.New("there is no expression at the caret")
	}
	return out, nil
}

// ExtractVariable plans declaring a variable for the expression in
// [start, end) before the statement that contains it and using the
// variable there instead; with all, also in place of identical occurrences
// later in the same block, when the expression has no calls and none of
// its variables change in between. With name "", it only suggests a name
// and counts the occurrences.
func (e *GoEngine) ExtractVariable(ctx context.Context, req GoRequest, start, end int, name string, all bool) (VariablePlan, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	defer e.endRequest()
	src := req.Src
	if start < 0 || end > len(src) || start > end {
		return VariablePlan{}, errors.New("select an expression")
	}
	for start < end && isSpace(src[start]) {
		start++
	}
	for end > start && isSpace(src[end-1]) {
		end--
	}
	if start == end {
		return VariablePlan{}, errors.New("select an expression")
	}
	if name != "" && (!token.IsIdentifier(name) || name == "_") {
		return VariablePlan{}, fmt.Errorf("%q is not a valid Go name", name)
	}
	chk, off, size, err := e.prepareGo(ctx, req)
	if err != nil {
		return VariablePlan{}, err
	}
	if end > size {
		return VariablePlan{}, errors.New("select an expression")
	}
	fn := enclosingFunc(chk, off, start, end)
	if fn == nil {
		return VariablePlan{}, errors.New("select an expression inside a function")
	}
	path := pathTo(fn.Body, off, start, end)
	// The innermost expression that is exactly the selection.
	cut := -1
	for i := len(path) - 1; i >= 0; i-- {
		if x, ok := path[i].(ast.Expr); ok && off(x.Pos()) == start && off(x.End()) == end {
			cut = i
			break
		}
	}
	if cut < 0 {
		return VariablePlan{}, errors.New("select a whole expression")
	}
	// Prefer the outermost one of the same range (a call over its function's
	// parenthesized form, say), then step out of parentheses.
	for cut > 0 {
		if x, ok := path[cut-1].(ast.Expr); ok && off(x.Pos()) == start && off(x.End()) == end {
			cut--
			continue
		}
		break
	}
	t := &varTarget{chk: chk, off: off, src: src, fn: fn, path: path[:cut+1], expr: path[cut].(ast.Expr)}
	if err := t.check(); err != nil {
		return VariablePlan{}, err
	}
	if err := t.place(); err != nil {
		return VariablePlan{}, err
	}
	others := t.occurrences()
	occ := []ast.Expr{t.expr}
	if all {
		occ = others
	}
	plan := VariablePlan{Occurrences: len(others)}
	insertPos := t.stmt.Pos()
	scope := chk.pkg.Scope().Innermost(insertPos)
	if name == "" {
		plan.Name = t.suggest(scope, insertPos)
		return plan, nil
	}
	if scope != nil && scope.Lookup(name) != nil {
		return plan, fmt.Errorf("%s is already declared in this block", name)
	}

	// The edits: the declaration, then each occurrence.
	at := off(t.stmt.Pos())
	lineStart := strings.LastIndexByte(src[:at], '\n') + 1
	decl := name + " := " + src[start:end]
	if strings.TrimSpace(src[lineStart:at]) == "" {
		decl += "\n" + src[lineStart:at]
	} else {
		decl += "; "
	}
	plan.Edits = append(plan.Edits, TextEdit{Start: at, End: at, New: decl})
	sort.Slice(occ, func(i, j int) bool { return occ[i].Pos() < occ[j].Pos() })
	for _, o := range occ {
		plan.Edits = append(plan.Edits, TextEdit{Start: off(o.Pos()), End: off(o.End()), New: name})
	}
	plan.DeclAt = at
	newAt := map[int]bool{} // where the occurrences are in the edited text
	shift := 0
	var b strings.Builder
	last := 0
	for _, ed := range plan.Edits {
		b.WriteString(src[last:ed.Start])
		if ed.Start != ed.End {
			newAt[ed.Start+shift] = true
		}
		b.WriteString(ed.New)
		shift += len(ed.New) - (ed.End - ed.Start)
		last = ed.End
	}
	b.WriteString(src[last:])

	// Check the result: new errors, and names that would now mean the new
	// variable.
	base := map[string]string{req.Filename: src}
	after := map[string]string{req.Filename: b.String()}
	for p, s := range req.Overlay {
		base[p], after[p] = s, s
	}
	root, _ := moduleOf(filepath.Dir(req.Filename))
	dirs := []string{filepath.Dir(req.Filename)}
	beforeErrs, _ := e.checkDirs(ctx, dirs, base, root)
	afterErrs, checks := e.checkDirs(ctx, dirs, after, root)
	plan.Problems = newErrors(beforeErrs, afterErrs, func(s string) string { return s })
	for _, c := range checks {
		var v types.Object
		for id, o := range c.info.Defs {
			p := c.fset.Position(id.Pos())
			if o != nil && p.Filename == req.Filename && p.Offset == plan.DeclAt {
				v = o
			}
		}
		if v == nil {
			continue
		}
		for id, o := range c.info.Uses {
			p := c.fset.Position(id.Pos())
			if o == v && !newAt[p.Offset] {
				plan.Problems = append(plan.Problems, fmt.Sprintf("%s:%d: this %s would refer to the new variable", filepath.Base(p.Filename), p.Line, name))
			}
		}
	}
	return plan, ctx.Err()
}

// check reports whether the expression can be put in a variable.
func (t *varTarget) check() error {
	info := t.chk.info
	x := t.expr
	for {
		p, ok := x.(*ast.ParenExpr)
		if !ok {
			break
		}
		x = p.X
	}
	if len(t.path) >= 2 {
		switch p := t.path[len(t.path)-2].(type) {
		case *ast.AssignStmt:
			for _, l := range p.Lhs {
				if l == t.expr {
					return errors.New("the selection is assigned to")
				}
			}
		case *ast.IncDecStmt:
			return errors.New("the selection is assigned to")
		case *ast.UnaryExpr:
			if p.Op == token.AND {
				return errors.New("the selection's address is taken")
			}
		case *ast.RangeStmt:
			if p.Key == t.expr || p.Value == t.expr {
				return errors.New("the selection is assigned to")
			}
		case *ast.SelectorExpr:
			if p.Sel == t.expr {
				return errors.New("select the whole selector expression")
			}
		case *ast.CallExpr:
			if p.Fun == t.expr {
				return errors.New("select the whole call")
			}
		case *ast.KeyValueExpr:
			if p.Key == t.expr && len(t.path) >= 3 {
				if cl, ok := t.path[len(t.path)-3].(*ast.CompositeLit); ok {
					if tv, ok := info.Types[cl]; ok && tv.Type != nil {
						if _, isStruct := tv.Type.Underlying().(*types.Struct); isStruct {
							return errors.New("the selection is a field name")
						}
					}
				}
			}
		case *ast.ExprStmt:
			return errors.New("the selection is a statement by itself")
		case *ast.CompositeLit:
			if p.Type == t.expr {
				return errors.New("the selection is a type, not a value")
			}
		}
	}
	tv, ok := info.Types[x]
	switch {
	case !ok || tv.Type == nil:
		return errors.New("select a whole expression")
	case tv.IsType():
		return errors.New("the selection is a type, not a value")
	case tv.IsBuiltin():
		return errors.New("the selection is a builtin function")
	case tv.IsVoid():
		return errors.New("the selection has no value")
	case tv.IsNil():
		return errors.New("nil has no type to give the variable")
	}
	if tup, ok := tv.Type.(*types.Tuple); ok {
		return fmt.Errorf("the selection has %d values", tup.Len())
	}
	if id, ok := x.(*ast.Ident); ok && info.Defs[id] != nil {
		return errors.New("the selection declares a name")
	}
	return nil
}

// place finds the statement the declaration goes before, and refuses
// expressions that are not evaluated exactly once there.
func (t *varTarget) place() error {
	si := -1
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
		if s, ok := t.path[i+1].(ast.Stmt); ok && containsStmt(list, s) {
			t.stmt, t.list, si = s, list, i+1
			break
		}
	}
	if si < 0 {
		return errors.New(t.noun() + " is not inside a statement")
	}
	for i := si; i < len(t.path)-1; i++ {
		n, child := t.path[i], t.path[i+1]
		switch p := n.(type) {
		case *ast.ForStmt:
			if child == p.Cond || child == p.Post {
				return errors.New(t.noun() + " is evaluated on every iteration of the loop")
			}
		case *ast.IfStmt:
			if i > si {
				if parentIf, ok := t.path[i-1].(*ast.IfStmt); ok && parentIf.Else == p {
					return errors.New(t.noun() + " is in an else-if, which is evaluated only when the conditions before it are false")
				}
			}
		case *ast.CaseClause:
			for _, e := range p.List {
				if e == child {
					return errors.New(t.noun() + " is a case expression, evaluated only when the cases before it don't match")
				}
			}
		case *ast.CommClause:
			if child == p.Comm {
				return errors.New(t.noun() + " is in a select case")
			}
		case *ast.TypeSwitchStmt:
			if child == p.Assign {
				return errors.New(t.noun() + " is a type switch guard")
			}
		case *ast.BinaryExpr:
			if (p.Op == token.LAND || p.Op == token.LOR) && child == p.Y {
				return fmt.Errorf("%s is evaluated only when the left side of %s allows it", t.noun(), p.Op)
			}
		case *ast.FuncLit:
			return errors.New(t.noun() + " is in a function literal outside its body's statements")
		}
	}
	// Names it uses must exist before the statement.
	var bad string
	ast.Inspect(t.expr, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && bad == "" {
			if o := t.chk.info.Uses[id]; o != nil && o.Pos() >= t.stmt.Pos() && o.Pos() < t.expr.Pos() {
				bad = id.Name
			}
		}
		return bad == ""
	})
	if bad != "" {
		return fmt.Errorf("%s uses %s, declared in the same statement", t.noun(), bad)
	}
	return nil
}

func containsStmt(list []ast.Stmt, s ast.Stmt) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// occurrences returns the expression and its identical copies from its
// statement to the end of its block, when that is safe: the expression has
// no calls (other than conversions and len and cap) and no receives, and
// the copies come before anything changes one of its variables.
func (t *varTarget) occurrences() []ast.Expr {
	info := t.chk.info
	pure := true
	var objs []types.Object
	ast.Inspect(t.expr, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			tv := info.Types[x.Fun]
			if !tv.IsType() {
				if id, ok := x.Fun.(*ast.Ident); !ok || (id.Name != "len" && id.Name != "cap") || !info.Types[x.Fun].IsBuiltin() {
					pure = false
				}
			}
		case *ast.UnaryExpr:
			if x.Op == token.ARROW {
				pure = false
			}
		case *ast.FuncLit:
			pure = false
		case *ast.Ident:
			if o := info.Uses[x]; o != nil {
				objs = append(objs, o)
			}
		}
		return pure
	})
	if !pure {
		return []ast.Expr{t.expr}
	}
	want := types.ExprString(t.expr)
	uses := map[types.Object]bool{}
	for _, o := range objs {
		if _, ok := o.(*types.Var); ok {
			uses[o] = true
		}
	}
	idx := -1
	for i, s := range t.list {
		if s == t.stmt {
			idx = i
		}
	}
	var out []ast.Expr
	for _, s := range t.list[idx:] {
		changed := false
		ast.Inspect(s, func(n ast.Node) bool {
			if changed {
				return false
			}
			if _, ok := n.(*ast.FuncLit); ok {
				return false
			}
			if x, ok := n.(ast.Expr); ok && x.Pos() >= t.expr.Pos() && types.ExprString(x) == want && sameObjects(info, x, objs) {
				p := pathTo(t.fn.Body, t.off, t.off(x.Pos()), t.off(x.End()))
				for len(p) > 0 && p[len(p)-1] != ast.Node(x) {
					p = p[:len(p)-1]
				}
				c := &varTarget{chk: t.chk, off: t.off, src: t.src, fn: t.fn, path: p, expr: x}
				if c.check() == nil {
					out = append(out, x)
				}
				return false
			}
			if modifies(info, n, uses) {
				changed = true
			}
			return true
		})
		if changed {
			break
		}
	}
	if len(out) == 0 || out[0] != t.expr {
		return []ast.Expr{t.expr}
	}
	return out
}

// sameObjects reports whether the names in x mean what objs are, in order.
func sameObjects(info *types.Info, x ast.Expr, objs []types.Object) bool {
	i := 0
	ok := true
	ast.Inspect(x, func(n ast.Node) bool {
		if id, isIdent := n.(*ast.Ident); isIdent {
			if o := info.Uses[id]; o != nil {
				if i >= len(objs) || objs[i] != o {
					ok = false
				}
				i++
			}
		}
		return ok
	})
	return ok && i == len(objs)
}

// modifies reports whether n assigns, increments or takes the address of
// one of vars.
func modifies(info *types.Info, n ast.Node, vars map[types.Object]bool) bool {
	hit := func(e ast.Expr) bool {
		for {
			switch x := e.(type) {
			case *ast.Ident:
				return vars[info.Uses[x]] || vars[info.Defs[x]]
			case *ast.SelectorExpr:
				e = x.X
			case *ast.IndexExpr:
				e = x.X
			case *ast.StarExpr:
				e = x.X
			case *ast.ParenExpr:
				e = x.X
			default:
				return false
			}
		}
	}
	switch s := n.(type) {
	case *ast.AssignStmt:
		for _, l := range s.Lhs {
			if hit(l) {
				return true
			}
		}
	case *ast.IncDecStmt:
		return hit(s.X)
	case *ast.UnaryExpr:
		return s.Op == token.AND && hit(s.X)
	case *ast.RangeStmt:
		return s.Key != nil && hit(s.Key) || s.Value != nil && hit(s.Value)
	case *ast.CallExpr:
		// A method that may change its receiver.
		if se, ok := s.Fun.(*ast.SelectorExpr); ok {
			if sel := info.Selections[se]; sel != nil && sel.Kind() == types.MethodVal {
				return hit(se.X)
			}
		}
	}
	return false
}

// suggest proposes a name for the variable from the expression and its
// type, unused at pos.
func (t *varTarget) suggest(scope *types.Scope, pos token.Pos) string {
	tv := t.chk.info.Types[t.expr]
	name := nameFromExpr(t.expr)
	if name == "" {
		name = nameFromType(tv.Type)
	}
	if name == "" || token.Lookup(name).IsKeyword() || name == "_" {
		name = "v"
	}
	base := name
	for i := 2; scope != nil; i++ {
		if _, o := scope.LookupParent(name, pos); o == nil {
			break
		}
		name = fmt.Sprintf("%s%d", base, i)
	}
	return name
}

func nameFromExpr(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return nameFromExpr(x.X)
	case *ast.CallExpr:
		var fn string
		switch f := x.Fun.(type) {
		case *ast.Ident:
			fn = f.Name
		case *ast.SelectorExpr:
			fn = f.Sel.Name
			if pkg, ok := f.X.(*ast.Ident); ok && pkg.Name == "fmt" {
				return "" // Sprintf and friends: by type
			}
		}
		for _, p := range []string{"Get", "get", "New", "new", "Read", "Load", "Make", "make", "Must", "To", "Parse", "Compute", "Find", "Calc"} {
			if rest := strings.TrimPrefix(fn, p); rest != fn && rest != "" && unicode.IsUpper(rune(rest[0])) {
				fn = rest
				break
			}
		}
		if fn == "" || fn == "len" || fn == "cap" {
			if fn != "" {
				return "n"
			}
			return ""
		}
		return lowerFirst(fn)
	case *ast.SelectorExpr:
		return lowerFirst(x.Sel.Name)
	case *ast.IndexExpr:
		if n := nameFromExpr(x.X); len(n) > 1 && strings.HasSuffix(n, "s") {
			return strings.TrimSuffix(n, "s")
		}
	case *ast.Ident:
		if len(x.Name) > 1 && strings.HasSuffix(x.Name, "s") && x.Name != "s" {
			return ""
		}
	}
	return ""
}

func nameFromType(t types.Type) string {
	if t == nil {
		return ""
	}
	t = types.Default(t)
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	if n, ok := t.(*types.Named); ok {
		switch n.Obj().Name() {
		case "error":
			return "err"
		}
		return lowerFirst(n.Obj().Name())
	}
	if a, ok := t.(*types.Alias); ok {
		return nameFromType(types.Unalias(a))
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		switch {
		case u.Kind() == types.String:
			return "s"
		case u.Kind() == types.Bool:
			return "ok"
		case u.Kind() == types.Byte:
			return "b"
		case u.Kind() == types.Rune:
			return "r"
		case u.Info()&types.IsFloat != 0:
			return "f"
		case u.Info()&types.IsInteger != 0:
			return "n"
		}
	case *types.Slice:
		if n := nameFromType(u.Elem()); n != "" && len(n) > 1 {
			return n + "s"
		}
		return "items"
	case *types.Map:
		return "m"
	case *types.Chan:
		return "ch"
	case *types.Signature:
		return "fn"
	case *types.Struct:
		return "v"
	case *types.Interface:
		return "v"
	}
	return "v"
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	// "URL" → "url", "HTTPClient" → "httpClient".
	r := []rune(s)
	i := 0
	for i < len(r) && unicode.IsUpper(r[i]) {
		i++
	}
	switch {
	case i == 0:
		return s
	case i == len(r):
		return strings.ToLower(s)
	case i > 1:
		i-- // the last capital starts the next word
	}
	return strings.ToLower(string(r[:i])) + string(r[i:])
}
