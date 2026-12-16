package complete

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
)

// SigParam is a parameter, as declared or as it should become.
type SigParam struct {
	Name    string
	Type    string // as written, "...T" for a variadic one
	From    int    // its index in the declaration before the change; -1 for a new one
	Default string // for a new parameter, what the calls pass for it
}

// SigInfo is a function's signature, for changing it.
type SigInfo struct {
	Kind    string // function or method
	Name    string
	Recv    string // the receiver as written, "(s *Shop)"; "" for a function
	Params  []SigParam
	Results string // as written: "", "int" or "(int, error)"
	Calls   int    // calls to update
	Values  int    // other uses, such as passing it as a value
	// Format writes a signature as the language does; nil for Go.
	Format func(name string, ps []SigParam, results string) string
	// Typed says whether parameters have types (and Results is used).
	Untyped bool
}

// SigChange is how a signature should become.
type SigChange struct {
	Name    string
	Params  []SigParam
	Results string
}

// sigTarget is the function whose signature changes.
type sigTarget struct {
	rb   *refactorBase
	sf   *srcFile
	fd   *ast.FuncDecl
	fn   *types.Func
	sig  *types.Signature
	info SigInfo
}

func (e *GoEngine) sigTarget(ctx context.Context, req GoRequest) (*sigTarget, error) {
	u, err := e.usages(ctx, req, nil)
	if errors.Is(err, ErrNoSymbol) {
		return nil, errors.New("put the caret on a function or method")
	}
	if err != nil {
		return nil, err
	}
	fn, ok := u.obj.(*types.Func)
	if !ok {
		return nil, fmt.Errorf("%s is a %s; only functions and methods have a signature to change", u.obj.Name(), kindName(u.obj))
	}
	if sig, ok := fn.Type().(*types.Signature); ok && sig.Recv() != nil && types.IsInterface(sig.Recv().Type()) {
		return nil, fmt.Errorf("%s is an interface method; changing those isn't supported yet", fn.Name())
	}
	rb, err := e.loadRefactor(ctx, req, u)
	if err != nil {
		return nil, err
	}
	t := &sigTarget{rb: rb, sf: rb.declSite.sf}
	for _, n := range rb.declSite.path {
		if f, ok := n.(*ast.FuncDecl); ok && f.Name == rb.declSite.id {
			t.fd = f
		}
	}
	if t.fd == nil {
		return nil, fmt.Errorf("the declaration of %s could not be read", fn.Name())
	}
	if f, ok := t.sf.c.info.Defs[t.fd.Name].(*types.Func); ok {
		fn = f
	}
	t.fn, t.sig = fn, fn.Type().(*types.Signature)
	if t.sig.TypeParams().Len() > 0 || t.sig.RecvTypeParams().Len() > 0 {
		return nil, fmt.Errorf("%s is generic; changing generic signatures isn't supported yet", fn.Name())
	}

	src := rb.in.texts[t.sf.path]
	text := func(n ast.Node) string { return src[t.sf.off(n.Pos()):t.sf.off(n.End())] }
	t.info = SigInfo{Kind: "function", Name: fn.Name()}
	if t.fd.Recv != nil {
		t.info.Kind, t.info.Recv = "method", text(t.fd.Recv)
	}
	i := 0
	for _, f := range t.fd.Type.Params.List {
		typ := text(f.Type)
		if len(f.Names) == 0 {
			t.info.Params = append(t.info.Params, SigParam{Type: typ, From: i})
			i++
		}
		for _, n := range f.Names {
			t.info.Params = append(t.info.Params, SigParam{Name: n.Name, Type: typ, From: i})
			i++
		}
	}
	if r := t.fd.Type.Results; r != nil {
		t.info.Results = text(r)
	}
	for _, s := range rb.uses {
		if callOf(s) != nil {
			t.info.Calls++
		} else {
			t.info.Values++
		}
	}
	return t, nil
}

// FuncSignature describes the signature of the function or method at
// req.Offset, for ChangeSignature.
func (e *GoEngine) FuncSignature(ctx context.Context, req GoRequest) (SigInfo, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	defer e.endRequest()
	t, err := e.sigTarget(ctx, req)
	if err != nil {
		return SigInfo{}, err
	}
	return t.info, nil
}

// ChangeSignature plans renaming the function or method at req.Offset and
// adding, removing, reordering, renaming or retyping its parameters, or
// changing its results, like GoLand's Change Signature: the declaration,
// the body's uses of renamed parameters, and every call's arguments (new
// parameters get their default value) change. The result is type-checked,
// and new errors, and arguments with calls that would no longer run, are
// reported in Problems.
func (e *GoEngine) ChangeSignature(ctx context.Context, req GoRequest, ch SigChange) (EditPlan, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	defer e.endRequest()
	return e.changeSignature(ctx, req, ch)
}

func (e *GoEngine) changeSignature(ctx context.Context, req GoRequest, ch SigChange) (EditPlan, error) {
	t, err := e.sigTarget(ctx, req)
	if err != nil {
		return EditPlan{}, err
	}
	if err := t.validate(&ch); err != nil {
		return EditPlan{}, err
	}
	rb, in, sf, fd := t.rb, t.rb.in, t.sf, t.fd
	old := t.info.Params
	oldName := t.fn.Name()

	// The name, wherever it is used.
	if ch.Name != oldName {
		for _, s := range append([]*site{rb.declSite}, rb.uses...) {
			in.add(s.sf, s.at, s.at+len(oldName), text(ch.Name))
		}
	}

	// The declaration.
	changed := len(ch.Params) != len(old)
	for i, p := range ch.Params {
		if p.From != i || p.Name != old[i].Name || p.Type != old[i].Type {
			changed = true
		}
	}
	params := fd.Type.Params
	if changed {
		in.add(sf, sf.off(params.Opening), sf.off(params.Closing)+1, text("("+paramList(ch.Params)+")"))
	}
	if ch.Results != t.info.Results {
		end := sf.off(params.Closing) + 1
		if fd.Type.Results != nil {
			end = sf.off(fd.Type.Results.End())
		}
		r := ""
		if ch.Results != "" {
			r = " " + ch.Results
		}
		in.add(sf, sf.off(params.Closing)+1, end, text(r))
	}

	// The body: renamed parameters, and names that would mean them.
	var vars []*types.Var
	for i := 0; i < t.sig.Params().Len(); i++ {
		vars = append(vars, t.sig.Params().At(i))
	}
	info := sf.c.info
	kept := map[int]bool{}
	for _, p := range ch.Params {
		if p.From >= 0 {
			kept[p.From] = true
		}
	}
	if fd.Body != nil {
		isSel := map[*ast.Ident]bool{}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if se, ok := n.(*ast.SelectorExpr); ok {
				isSel[se.Sel] = true
			}
			return true
		})
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok || isSel[id] {
				return true
			}
			o := info.Uses[id]
			for i, v := range vars {
				if o != types.Object(v) {
					continue
				}
				if !kept[i] {
					in.warn = append(in.warn, fmt.Sprintf("%s:%d: the body still uses %s, which is removed",
						filepath.Base(sf.path), sf.line(id.Pos()), v.Name()))
				}
				for _, p := range ch.Params {
					if p.From == i && p.Name != v.Name() {
						in.add(sf, sf.off(id.Pos()), sf.off(id.End()), text(p.Name))
					}
				}
			}
			if o == nil || o.Pos().IsValid() && fd.Pos() <= o.Pos() && o.Pos() < fd.End() {
				return true
			}
			for _, p := range ch.Params {
				if p.Name == id.Name && (p.From < 0 || old[p.From].Name != p.Name) {
					in.warn = append(in.warn, fmt.Sprintf("%s:%d: %s here would mean the parameter instead of the %s it is now",
						filepath.Base(sf.path), sf.line(id.Pos()), id.Name, kindName(o)))
				}
			}
			return true
		})
	}

	// The calls.
	identity := len(ch.Params) == len(old)
	for i, p := range ch.Params {
		if p.From != i {
			identity = false
		}
	}
	if !identity {
		for _, s := range rb.uses {
			if c := callOf(s); c != nil {
				t.rewriteCall(s, c, ch)
			}
		}
	}

	plan := EditPlan{}
	if err := e.verifyRefactor(ctx, rb, &plan); err != nil {
		return plan, err
	}
	plan.CaretPath = req.Filename
	plan.CaretAt = in.newOffset(req.Filename, req.Offset)
	in.complete(&plan)
	return plan, nil
}

// rewriteCall puts call c's arguments in the new order, with defaults for
// new parameters.
func (t *sigTarget) rewriteCall(s *site, c *ast.CallExpr, ch SigChange) {
	in, sf := t.rb.in, s.sf
	src := in.texts[sf.path]
	info := sf.c.info
	at := fmt.Sprintf("%s:%d", filepath.Base(sf.path), sf.line(c.Pos()))
	argText := func(x ast.Expr) string { return src[sf.off(x.Pos()):sf.off(x.End())] }
	args := c.Args
	var lead []string
	if se, ok := ast.Unparen(c.Fun).(*ast.SelectorExpr); ok {
		if sel := info.Selections[se]; sel != nil && sel.Kind() == types.MethodExpr && len(args) > 0 {
			lead, args = []string{argText(args[0])}, args[1:]
		}
	}
	n := len(t.info.Params)
	if len(args) == 1 && n > 1 {
		if _, multi := info.Types[args[0]].Type.(*types.Tuple); multi {
			in.warn = append(in.warn, at+": the arguments come from a call with several results; change this call by hand")
			return
		}
	}
	variadic := t.sig.Variadic()
	groups := make([][]ast.Expr, n)
	for i, x := range args {
		j := i
		if variadic && j >= n-1 {
			j = n - 1
		}
		if j < n {
			groups[j] = append(groups[j], x)
		}
	}
	used := map[int]bool{}
	out := lead
	for _, p := range ch.Params {
		if p.From < 0 {
			out = append(out, p.Default)
			continue
		}
		used[p.From] = true
		for k, x := range groups[p.From] {
			a := argText(x)
			if variadic && p.From == n-1 && c.Ellipsis.IsValid() && k == len(groups[p.From])-1 {
				a += "..."
			}
			out = append(out, a)
		}
	}
	for i, g := range groups {
		if used[i] {
			continue
		}
		for _, x := range g {
			if !pureExpr(info, x) {
				in.warn = append(in.warn, fmt.Sprintf("%s: the argument %s has calls, which would no longer run", at, argText(x)))
			}
		}
	}
	in.add(sf, sf.off(c.Lparen)+1, sf.off(c.Rparen), text(strings.Join(out, ", ")))
}

// validate checks the change and fills in what it leaves implied.
func (t *sigTarget) validate(ch *SigChange) error {
	ch.Name = strings.TrimSpace(ch.Name)
	ch.Results = strings.TrimSpace(ch.Results)
	if !token.IsIdentifier(ch.Name) || ch.Name == "_" {
		return fmt.Errorf("%q is not a valid Go name", ch.Name)
	}
	n := len(t.info.Params)
	named, unnamed := 0, 0
	seen := map[string]bool{}
	from := map[int]bool{}
	recv := ""
	if t.fd.Recv != nil && len(t.fd.Recv.List) > 0 && len(t.fd.Recv.List[0].Names) > 0 {
		recv = t.fd.Recv.List[0].Names[0].Name
	}
	for i := range ch.Params {
		p := &ch.Params[i]
		p.Name, p.Type, p.Default = strings.TrimSpace(p.Name), strings.TrimSpace(p.Type), strings.TrimSpace(p.Default)
		label := fmt.Sprintf("parameter %d", i+1)
		if p.Name != "" {
			label = "parameter " + p.Name
			if !token.IsIdentifier(p.Name) {
				return fmt.Errorf("%q is not a valid Go name", p.Name)
			}
			if p.Name != "_" && seen[p.Name] {
				return fmt.Errorf("there are two parameters called %s", p.Name)
			}
			if p.Name == recv && recv != "_" {
				return fmt.Errorf("%s is the receiver's name", p.Name)
			}
			seen[p.Name] = true
			named++
		} else {
			unnamed++
		}
		if p.Type == "" {
			return fmt.Errorf("%s has no type", label)
		}
		typ := p.Type
		if strings.HasPrefix(typ, "...") {
			if i != len(ch.Params)-1 {
				return fmt.Errorf("only the last parameter can be variadic (...)")
			}
			typ = typ[3:]
		}
		if _, err := parser.ParseExpr(typ); err != nil {
			return fmt.Errorf("the type of %s, %q, is not a Go type", label, p.Type)
		}
		switch {
		case p.From >= n:
			return fmt.Errorf("%s comes from a parameter that doesn't exist", label)
		case p.From >= 0 && from[p.From]:
			return fmt.Errorf("%s is listed twice", label)
		case p.From >= 0:
			from[p.From] = true
			if t.sig.Variadic() && p.From == n-1 && i != len(ch.Params)-1 {
				return fmt.Errorf("the variadic %s must stay last", label)
			}
		case t.info.Calls > 0 && p.Default == "":
			return fmt.Errorf("give the new %s a default value for the calls to pass", label)
		case p.Default != "":
			if _, err := parser.ParseExpr(p.Default); err != nil {
				return fmt.Errorf("the default value of %s, %q, is not a Go expression", label, p.Default)
			}
		}
	}
	if named > 0 && unnamed > 0 {
		return errors.New("either every parameter has a name or none has")
	}
	if ch.Results != "" {
		if _, err := parser.ParseExpr("func() " + ch.Results); err != nil {
			return fmt.Errorf("the results %q are not Go types", ch.Results)
		}
	}
	return nil
}

// paramList writes parameters, sharing a type between neighbours: a, b int.
func paramList(ps []SigParam) string {
	var b strings.Builder
	for i, p := range ps {
		if i > 0 {
			b.WriteString(", ")
		}
		if p.Name == "" {
			b.WriteString(p.Type)
			continue
		}
		b.WriteString(p.Name)
		if i+1 < len(ps) && ps[i+1].Name != "" && ps[i+1].Type == p.Type && !strings.HasPrefix(p.Type, "...") {
			continue
		}
		b.WriteString(" " + p.Type)
	}
	return b.String()
}

// SigText writes a signature: func (r T) name(params) results.
func SigText(recv, name string, ps []SigParam, results string) string {
	s := "func "
	if recv != "" {
		s += recv + " "
	}
	s += name + "(" + paramList(ps) + ")"
	if results != "" {
		s += " " + results
	}
	return s
}
