package textref

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"codevim/internal/complete"
)

// Safe Delete: the declaration at the caret goes once nothing uses it; the
// uses found by text are listed first.

func (e *Engine) SafeDelete(ctx context.Context, req complete.GoRequest) (complete.DeletePlan, error) {
	plan := complete.DeletePlan{Approx: true}
	f, err := e.request(req)
	if err != nil {
		return plan, err
	}
	i := f.nameAt(req.Offset)
	if i < 0 || f.P.reserved(f.t(i)) && !f.is(i, "self", "this") {
		return plan, errors.New("put the caret on the name of what to delete")
	}
	name := f.t(i)
	plan.Name = name

	// A parameter.
	for _, b := range f.all {
		if b.kind != bFunc || b.lp < 0 || f.toks[i].s < f.toks[b.lp].s || f.toks[i].s > f.toks[b.rp].s {
			continue
		}
		for _, p := range f.params(b) {
			if p.nameTok != i {
				continue
			}
			if p.self {
				return plan, fmt.Errorf("%s is the receiver", name)
			}
			if b.name == "" || b.nameAt < 0 {
				return plan, fmt.Errorf("%s belongs to a function without a name; only parameters of declared functions can be deleted", name)
			}
			return e.deleteParam(ctx, f, b, p, plan)
		}
	}

	// A function, a class, or a variable.
	if b := f.declOf(i); b != nil || f.is(i+1, "(") && f.classNamed(name) == nil && !f.isVarName(i) {
		r, err := e.function(ctx, f, i)
		if err != nil {
			return plan, err
		}
		return e.deleteFunc(r, f, req, plan)
	}
	if cb := f.classAt(i); cb != nil {
		return e.deleteClass(ctx, f, cb, plan)
	}
	if cb := f.classNamed(name); cb != nil && !f.isVarName(i) {
		return e.deleteClass(ctx, f, cb, plan)
	}
	if v, err := f.variable(i); err != nil {
		return plan, err
	} else if v != nil {
		return e.deleteVar(ctx, f, v, plan)
	}
	if d := f.fieldNamed(name); d >= 0 {
		v, ok := f.varAt(d)
		if !ok {
			bs := f.blocksAt(f.toks[d].s)
			s, _ := f.stmtAt(bs[0], f.toks[d].s)
			v = &varDecl{name: d, b: bs[0], s: s, va: 1, vb: 0, field: true}
		}
		v.field = true
		return e.deleteVar(ctx, f, v, plan)
	}
	if f.is(i-1, ",") && f.is(i+1, "=", ",", ";") {
		bs := f.blocksAt(f.toks[i].s)
		var b *block
		if len(bs) > 0 {
			b = bs[0]
		}
		if s, ok := f.stmtAt(b, f.toks[i].s); ok && f.P.has(f.P.DeclKeys, f.t(s.first)) {
			return plan, fmt.Errorf("%s is declared with others; split the declaration first", name)
		}
	}
	if f.P.reserved(name) {
		return plan, errors.New("put the caret on the name of what to delete")
	}
	return plan, fmt.Errorf("the declaration of %s wasn't found; Safe Delete works on functions, classes, variables, fields and parameters", name)
}

// isVarName reports whether the name at i is a variable declared before it.
func (f *File) isVarName(i int) bool {
	v, err := f.variable(i)
	return err == nil && v != nil
}

// classAt is the class whose name is token i.
func (f *File) classAt(i int) *block {
	for _, b := range f.all {
		if b.kind == bClass && b.nameAt == i {
			return b
		}
	}
	return nil
}

// classNamed is the class (not an impl or extension) called name.
func (f *File) classNamed(name string) *block {
	for _, b := range f.all {
		if b.kind == bClass && b.name == name && !f.is(b.hdr, "impl", "extension") {
			return b
		}
	}
	return nil
}

// fieldNamed is the token declaring a field called name, or -1.
func (f *File) fieldNamed(name string) int {
	for k := range f.toks {
		if f.t(k) != name || connectors[f.t(k-1)] {
			continue
		}
		bs := f.blocksAt(f.toks[k].s)
		if len(bs) == 0 || bs[0].kind != bClass {
			continue
		}
		s, ok := f.stmtAt(bs[0], f.toks[k].s)
		if !ok {
			continue
		}
		if f.declaredAt(k) || k == s.first && f.is(k+1, ":", "=", ";") || f.is(k+1, ":") && f.P.Params == NameColonType {
			return k
		}
	}
	return -1
}

// declStmt is the statement that declares block b, when it is all of it.
func (f *File) declStmt(b *block) (stmt, bool) {
	s, ok := f.stmtAt(b.parent, f.toks[b.open].s)
	if !ok || s.first > b.hdr || s.last > b.close+1 {
		return s, false
	}
	return s, true
}

// remove removes a statement with its comment and the blank line after.
func (f *File) remove(s stmt, es *edits, blank bool) (int, int) {
	end := f.end(s)
	start, end := f.wholeLines(f.docStart(f.start(s)), end, blank)
	es.add(f, start, end, f.emptied(s))
	f.guardNext(s, es)
	return start, end
}

// emptied is what stays when statement s is removed: "pass" when it is
// all of a Python block, which can't be empty.
func (f *File) emptied(s stmt) string {
	if f.P.ID != "Python" {
		return ""
	}
	bs := f.blocksAt(f.toks[s.first].s)
	if len(bs) == 0 {
		return ""
	}
	if ss := f.stmts(bs[0]); len(ss) != 1 || ss[0].first != s.first {
		return ""
	}
	return f.Src[f.lineStart(f.toks[s.first].s):f.toks[s.first].s] + "pass\n"
}

// guardNext keeps the statement after s, once s is removed, from joining
// the one before it: in JavaScript without semicolons a line that starts
// with ( [ or ` continues the last one.
func (f *File) guardNext(s stmt, es *edits) {
	if !SameLanguage(f.P.ID, "JavaScript") || f.is(s.last, ";") {
		return
	}
	n := s.last + 1
	if n >= len(f.toks) || !f.toks[n].nl || !(f.is(n, "(", "[") || f.toks[n].k == tStr && f.Src[f.toks[n].s] == '`') {
		return
	}
	if s.first == 0 || f.is(s.first-1, ";", "{", "}") {
		return
	}
	es.add(f, f.toks[n].s, f.toks[n].s, ";")
}

func (e *Engine) finishDelete(f *File, req complete.GoRequest, es *edits, plan complete.DeletePlan, at int) (complete.DeletePlan, error) {
	problems := plan.Problems
	ep, err := es.plan()
	if err != nil {
		return plan, err
	}
	ep.Problems = problems
	plan.EditPlan = ep
	plan.CaretPath = f.Path
	plan.CaretAt = es.newOffset(f, at)
	sortLocs(plan.Usages)
	return plan, nil
}

func (e *Engine) deleteFunc(r *fnRef, f *File, req complete.GoRequest, plan complete.DeletePlan) (complete.DeletePlan, error) {
	plan.Kind, plan.Name = r.kind(), r.name
	if r.class == nil && (r.name == "main" || r.name == "__init__" || r.name == "init" || r.name == "constructor") {
		return plan, fmt.Errorf("%s is called by the language itself", r.name)
	}
	if r.class != nil && (r.name == "__init__" || r.name == "constructor" || r.name == "init") {
		return plan, fmt.Errorf("%s is called by the language itself", r.name)
	}
	inside := func(g *File, k int) bool { return g == r.f && k > r.b.hdr && k <= r.b.close }
	for _, c := range r.calls {
		if !inside(c.f, c.name) {
			plan.Usages = append(plan.Usages, c.f.loc(c.name, false))
		}
	}
	for _, v := range r.values {
		if !inside(v.f, v.tok) {
			plan.Usages = append(plan.Usages, v.f.loc(v.tok, false))
		}
	}
	s, ok := r.f.declStmt(r.b)
	if !ok {
		return plan, fmt.Errorf("%s is declared as part of a larger statement", r.name)
	}
	var es edits
	start, _ := r.f.remove(s, &es, true)
	at := req.Offset
	if r.f == f {
		at = start
	}
	if r.others > 0 {
		plan.Problems = append(plan.Problems, fmt.Sprintf("other functions are also called %s; their uses are listed too", r.name))
	}
	return e.finishDelete(f, req, &es, plan, at)
}

func (e *Engine) deleteClass(ctx context.Context, f *File, cb *block, plan complete.DeletePlan) (complete.DeletePlan, error) {
	name := cb.name
	plan.Kind, plan.Name = "class", name
	for k := cb.hdr; k < cb.open; k++ {
		if f.P.has(f.P.ClassKeys, f.t(k)) {
			plan.Kind = f.t(k)
			break
		}
	}
	var es edits
	s, ok := f.declStmt(cb)
	if !ok {
		return plan, fmt.Errorf("%s is declared as part of a larger statement", name)
	}
	start, _ := f.remove(s, &es, true)
	gone := map[*File][][2]int{f: {{cb.hdr, cb.close}}}
	for _, g := range e.related(ctx, f, name) {
		for _, b := range g.all {
			if b == cb || b.kind != bClass || b.name != name || !g.is(b.hdr, "impl", "extension") {
				continue
			}
			if s, ok := g.declStmt(b); ok {
				g.remove(s, &es, true)
				gone[g] = append(gone[g], [2]int{b.hdr, b.close})
				plan.Also = append(plan.Also, short(g.span(b.hdr, b.open-1), 40))
			}
		}
	}
	for _, g := range e.related(ctx, f, name) {
		for k := range g.toks {
			if g.t(k) != name || g.toks[k].k != tIdent || connectors[g.t(k-1)] && !g.is(k-1, "::") {
				continue
			}
			in := false
			for _, r := range gone[g] {
				in = in || r[0] <= k && k <= r[1]
			}
			if !in {
				plan.Usages = append(plan.Usages, g.loc(k, false))
			}
		}
	}
	return e.finishDelete(f, complete.GoRequest{}, &es, plan, start)
}

func (e *Engine) deleteVar(ctx context.Context, f *File, v *varDecl, plan complete.DeletePlan) (complete.DeletePlan, error) {
	name := f.t(v.name)
	plan.Kind = "variable"
	if v.field {
		plan.Kind = "field"
	} else if strings.ToUpper(name) == name && strings.ContainsAny(name, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		plan.Kind = "constant"
	}
	s := v.s
	// One name per statement.
	head := s.last
	if v.va <= v.vb {
		head = v.va - 1
	}
	for k := s.first; k < head; k++ {
		if f.is(k, ",") && !f.inArgs(k) && k > v.name || f.is(k, ",") && k < v.name && f.name(k+1) && !f.inArgs(k) {
			return plan, fmt.Errorf("%s is declared with others; split the declaration first", name)
		}
	}
	local := !v.field && v.b != nil && f.funcAt(f.toks[v.name].s) != nil
	lo, hi := s.last+1, len(f.toks)-1
	if v.b != nil && !v.field {
		hi = v.b.close
	}
	if !local {
		lo = 0
	}
	for k := lo; k <= hi; k++ {
		if k == v.name || f.t(k) != name || f.toks[k].k != tIdent || k >= s.first && k <= s.last {
			continue
		}
		member := connectors[f.t(k-1)]
		if v.field && !member && f.classOf2(k) != v.b {
			continue
		}
		if !v.field && member {
			continue
		}
		if f.is(k+1, ":") && f.is(k-1, "(", ",") && f.inArgs(k) {
			continue
		}
		plan.Usages = append(plan.Usages, f.loc(k, false))
	}
	if !local {
		for _, g := range e.related(ctx, f, name)[1:] {
			for k := range g.toks {
				if g.t(k) == name && g.toks[k].k == tIdent && connectors[g.t(k-1)] == v.field {
					plan.Usages = append(plan.Usages, g.loc(k, false))
				}
			}
		}
	}
	var es edits
	keep := ""
	if v.va <= v.vb && hasCall(f, v.va, v.vb) {
		if local {
			keep = f.exprText(v.va, v.vb)
			its := f.items(v.va, v.vb)
			callish := len(its) == 1 && len(its[0].units) == 1 && f.is(v.vb, ")")
			if !callish && SameLanguage(f.P.ID, "JavaScript") {
				keep = "void (" + keep + ")"
			}
			if f.P.Semi {
				keep += ";"
			}
		} else {
			plan.Problems = append(plan.Problems, fmt.Sprintf("the calls in %s's value, %s, would no longer run", name, short(f.exprText(v.va, v.vb), 30)))
		}
	}
	start := f.start(s)
	if keep != "" {
		es.add(f, start, f.end(s), keep)
	} else {
		start, _ = f.remove(s, &es, false)
	}
	return e.finishDelete(f, complete.GoRequest{}, &es, plan, start)
}

// classOf2 is the class whose body token k is in, or nil.
func (f *File) classOf2(k int) *block {
	for _, b := range f.blocksAt(f.toks[k].s) {
		if b.kind == bClass {
			return b
		}
	}
	return nil
}

func (e *Engine) deleteParam(ctx context.Context, f *File, b *block, p param, plan complete.DeletePlan) (complete.DeletePlan, error) {
	plan.Kind, plan.Name = "parameter", p.name
	r := &fnRef{f: f, b: b, name: b.name, class: f.classOf(b)}
	if r.class != nil && r.class.kind != bClass {
		r.class = nil
	}
	e.refs(ctx, r)
	for k := max(b.open, b.rp) + 1; k <= b.close && k < len(f.toks); k++ {
		if f.t(k) == p.name && f.toks[k].k == tIdent && !connectors[f.t(k-1)] && !(f.is(k+1, ":") && f.is(k-1, "(", ",") && f.inArgs(k)) {
			plan.Usages = append(plan.Usages, f.loc(k, false))
		}
	}
	info := r.info()
	ch := complete.SigChange{Name: r.name, Results: info.Results}
	for _, sp := range info.Params {
		if sp.Name != p.name {
			ch.Params = append(ch.Params, sp)
		}
	}
	if len(r.calls) > 0 {
		plan.Also = append(plan.Also, "its argument in "+plural(len(r.calls), "call", "calls"))
	}
	var es edits
	problems, err := e.changeSignature(r, ch, &es)
	if err != nil {
		return plan, err
	}
	for _, pr := range problems {
		if !strings.Contains(pr, "still uses") {
			plan.Problems = append(plan.Problems, pr)
		}
	}
	return e.finishDelete(f, complete.GoRequest{}, &es, plan, f.toks[p.first].s)
}
