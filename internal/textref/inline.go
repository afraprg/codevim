package textref

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"codevim/internal/complete"
)

// Inline: a variable's uses get its value and its declaration goes; a
// function's calls get its body, with the arguments in place of the
// parameters, and its declaration goes once nothing else uses it.

func (e *Engine) Inline(ctx context.Context, req complete.GoRequest, scope complete.InlineScope) (complete.InlinePlan, error) {
	var plan complete.InlinePlan
	f, err := e.request(req)
	if err != nil {
		return plan, err
	}
	i := f.nameAt(req.Offset)
	if i < 0 {
		return plan, errors.New("put the caret on a variable or a function")
	}
	if v, err := f.variable(i); err != nil {
		return plan, err
	} else if v != nil {
		return e.inlineVar(ctx, f, i, v, scope)
	}
	return e.inlineFunc(ctx, f, i, scope)
}

// nameAt is the identifier at or just before off, or -1.
func (f *File) nameAt(off int) int {
	i := f.tokAt(off)
	if i < len(f.toks) && f.toks[i].s <= off && f.toks[i].k == tIdent {
		return i
	}
	if j := f.tokBefore(off); j >= 0 && f.toks[j].e == off && f.toks[j].k == tIdent {
		return j
	}
	return -1
}

// varDecl is a variable declared with a value.
type varDecl struct {
	name   int // its token
	b      *block
	s      stmt
	va, vb int // the value's tokens
	field  bool
}

// variable finds the declaration of the variable named at token i, when
// it is one (nil when it isn't, or is a function).
func (f *File) variable(i int) (*varDecl, error) {
	name := f.t(i)
	if f.declOf(i) != nil {
		return nil, nil
	}
	off := f.toks[i].s
	lo, hi := 0, len(f.toks)-1
	fn := f.funcAt(off)
	if fn != nil {
		lo, hi = fn.open+1, fn.close
	}
	dynamic := f.P.ID == "Python" || f.P.ID == "Ruby" || f.P.ID == "PHP" || f.P.ID == "Lua"
	if dynamic && fn != nil {
		for _, p := range f.params(fn) {
			if p.name == name {
				return nil, fmt.Errorf("%s is a parameter; it can't be inlined", name)
			}
		}
	}
	var found *varDecl
	for k := lo; k <= hi && k <= i; k++ {
		if f.t(k) != name || connectors[f.t(k-1)] {
			continue
		}
		decl := f.declaredAt(k) || dynamic && f.is(k+1, "=") && (f.toks[k].nl || k == 0 || f.is(k-1, ";", "local"))
		if !decl {
			continue
		}
		v, ok := f.varAt(k)
		if !ok {
			continue
		}
		if v.b != nil && !(v.b.body <= off && off <= v.b.bodyTo) {
			continue
		}
		if dynamic && found != nil {
			continue // the first assignment declares it
		}
		found = v
	}
	if found == nil && fn != nil {
		for _, p := range f.params(fn) {
			if p.name == name {
				return nil, fmt.Errorf("%s is a parameter; it can't be inlined", name)
			}
		}
	}
	if found == nil && !f.is(i+1, "(") {
		// A field or a top-level declaration.
		for k := 0; k < len(f.toks); k++ {
			if f.t(k) == name && !connectors[f.t(k-1)] && (f.declaredAt(k) || dynamic && f.is(k+1, "=") && f.toks[k].nl) {
				if v, ok := f.varAt(k); ok {
					found = v
					break
				}
			}
		}
	}
	return found, nil
}

// varAt reads the declaration statement of the name at token k.
func (f *File) varAt(k int) (*varDecl, bool) {
	bs := f.blocksAt(f.toks[k].s)
	var b *block
	if len(bs) > 0 {
		b = bs[0]
	}
	s, ok := f.stmtAt(b, f.toks[k].s)
	if !ok {
		return nil, false
	}
	j := k + 1
	if f.is(j, ":") {
		for j <= s.last && !f.is(j, "=") {
			j++
		}
	}
	if !f.is(j, "=") {
		return nil, false
	}
	vb := s.last
	if f.is(vb, ";") {
		vb--
	}
	if j+1 > vb {
		return nil, false
	}
	if f.P.ID == "Ruby" || f.P.ID == "Python" {
		for _, w := range []string{"if", "unless", "while", "until", "rescue"} {
			if m := f.find(j+1, vb, w); m >= 0 && (f.P.ID == "Ruby" || w != "if") {
				return nil, false // x = y if z: a statement, not a value
			}
		}
	}
	v := &varDecl{name: k, b: b, s: s, va: j + 1, vb: vb, field: b != nil && b.kind == bClass}
	return v, true
}

func (e *Engine) inlineVar(ctx context.Context, f *File, i int, v *varDecl, scope complete.InlineScope) (complete.InlinePlan, error) {
	name := f.t(v.name)
	plan := complete.InlinePlan{Kind: "variable", Name: name}
	if strings.ToUpper(name) == name && strings.ContainsAny(name, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		plan.Kind = "constant"
	}
	if v.field {
		return plan, fmt.Errorf("%s is a field; only variables can be inlined", name)
	}
	if len(f.split(v.va, v.vb)) > 1 {
		return plan, fmt.Errorf("%s is declared with others; split the declaration first", name)
	}
	hi := len(f.toks) - 1
	if v.b != nil {
		hi = v.b.close
	}
	var uses []int
	for k := v.s.last + 1; k <= hi; k++ {
		if f.t(k) != name || f.toks[k].k != tIdent || connectors[f.t(k-1)] {
			continue
		}
		if f.is(k+1, ":") && f.is(k-1, "(", ",") && f.inArgs(k) || f.is(k+1, "=") && f.P.ID == "Python" && f.inArgs(k) {
			continue // a named argument
		}
		if f.is(k+1, ":") && f.is(k-1, "{", ",") && f.objectKey(k) {
			continue // a key: { name: value }
		}
		if f.declaredAt(k) {
			return plan, fmt.Errorf("%s is declared again on line %d; inline it from there", name, f.line(f.toks[k].s)+1)
		}
		if f.assigns(k) {
			return plan, fmt.Errorf("%s is assigned again on line %d, so it can't be inlined", name, f.line(f.toks[k].s)+1)
		}
		uses = append(uses, k)
	}
	plan.Uses = len(uses)
	for _, u := range uses {
		if u == i {
			plan.AtUse = true
		}
	}
	if v.b == nil {
		if f.is(v.s.first, "export") {
			plan.Keeps = "it is exported"
		} else {
			for _, g := range e.related(ctx, f, name)[1:] {
				for k := range g.toks {
					if g.t(k) == name && g.toks[k].k == tIdent {
						plan.Keeps = "other files may use it"
						break
					}
				}
				if plan.Keeps != "" {
					break
				}
			}
		}
	}
	if scope == complete.InlinePreview {
		return plan, nil
	}
	if scope == complete.InlineThis {
		if !plan.AtUse {
			return plan, errors.New("put the caret on a use to inline just it")
		}
		uses = []int{i}
	}

	val := f.valueOf(v.va, v.vb)
	calls := hasCall(f, v.va, v.vb)
	if fresh := f.freshValue(v.va, v.vb); fresh != "" && len(uses) > 1 {
		return plan, fmt.Errorf("%s's value makes a new %s; inlined into %d places it would make %d different ones", name, fresh, len(uses), len(uses))
	}
	js := SameLanguage(f.P.ID, "JavaScript")
	var es edits
	for _, u := range uses {
		text := f.fit(val, u, u)
		if prev, next := f.t(u-1), f.t(u+1); js && (prev == "{" || prev == ",") && (next == "}" || next == ",") && f.objectKey(u) {
			text = name + ": " + val.text // { name } is { name: name }
		}
		if js && f.toks[u].nl && (strings.HasPrefix(text, "[") || strings.HasPrefix(text, "(") || strings.HasPrefix(text, "`")) && !f.is(u-1, ";", "{", "}") {
			text = ";" + text // a line starting with [ ( or ` would continue the last one
		}
		es.add(f, f.toks[u].s, f.toks[u].e, text)
	}
	switch {
	case calls && len(uses) > 1:
		plan.Problems = append(plan.Problems, fmt.Sprintf("the calls in %s's value would run %d times instead of once", name, len(uses)))
	case calls && len(uses) == 1 && f.inLoop(uses[0], v.b):
		plan.Problems = append(plan.Problems, fmt.Sprintf("the calls in %s's value would run on every pass of the loop", name))
	case calls && len(uses) == 0 && scope == complete.InlineAll:
		plan.Problems = append(plan.Problems, fmt.Sprintf("the calls in %s's value would no longer run", name))
	}
	read := f.names(v.va, v.vb)
	for _, u := range uses {
		for k := v.s.last + 1; k < u; k++ {
			if f.name(k) && read[f.t(k)] && f.assigns(k) {
				plan.Problems = append(plan.Problems, fmt.Sprintf("%s changes on line %d, after %s is declared; the inlined value would see the change", f.t(k), f.line(f.toks[k].s)+1, name))
				read[f.t(k)] = false
			}
		}
	}
	if scope == complete.InlineAll && plan.Keeps == "" {
		start, end := f.wholeLines(f.docStart(f.start(v.s)), f.end(v.s), false)
		es.add(f, start, end, f.emptied(v.s))
		f.guardNext(v.s, &es)
	}
	ep, err := es.plan()
	if err != nil {
		return plan, err
	}
	ep.Problems = plan.Problems
	plan.EditPlan = ep
	plan.CaretPath = f.Path
	if len(uses) > 0 {
		plan.CaretAt = es.newOffset(f, f.toks[uses[0]].s)
	} else {
		plan.CaretAt = es.newOffset(f, f.start(v.s))
	}
	return plan, nil
}

// hasCall reports whether tokens a..b call something.
func hasCall(f *File, a, b int) bool {
	for k := a; k <= b; k++ {
		if f.is(k, "(") && k > a && (f.ident(k-1) && !f.P.reserved(f.t(k-1)) || f.is(k-1, ")", "]")) || f.is(k, "new", "await", "yield") {
			return true
		}
	}
	return false
}

// inLoop reports whether token k is in a loop that block b (where the
// value was declared) doesn't contain.
func (f *File) inLoop(k int, b *block) bool {
	for _, x := range f.blocksAt(f.toks[k].s) {
		if x == b {
			return false
		}
		if f.P.has([]string{"for", "while", "until", "loop", "do", "foreach", "repeat"}, f.t(x.hdr)) || f.is(x.open, "do") {
			return true
		}
		if x.kind == bFunc {
			return false
		}
	}
	return false
}

// value is an expression to put somewhere else.
type value struct {
	text string
	pv   int // how tightly its loosest operator binds: 100 with none, 0 for a ternary or several items
	ops  map[string]bool
}

var precs = map[string]int{"||": 1, "or": 1, "??": 1, "&&": 2, "and": 2, "|": 3, "^": 4, "&": 5, "==": 6, "!=": 6,
	"===": 6, "!==": 6, "is": 6, "in": 6, "instanceof": 6, "<": 7, ">": 7, "<=": 7, ">=": 7, "<=>": 7, "as": 7,
	"..": 8, "..<": 8, "<<": 8, ">>": 8, "+": 9, "-": 9, "*": 10, "/": 10, "%": 10, "//": 10, "**": 11}

// valueOf reads tokens a..b as a value.
func (f *File) valueOf(a, b int) value {
	v := value{text: f.exprText(a, b), pv: 100, ops: map[string]bool{}}
	its := f.items(a, b)
	if len(its) != 1 || its[0].first() != a || its[0].last() != b {
		v.pv = 0
		return v
	}
	us := its[0].units
	if us[0].pre < us[0].first {
		v.pv = 12
	}
	for i := 1; i < len(us); i++ {
		for k := us[i-1].last + 1; k < us[i].pre; k++ {
			if q, ok := precs[f.t(k)]; ok {
				v.ops[f.t(k)] = true
				if q < v.pv {
					v.pv = q
				}
			}
		}
	}
	return v
}

// operandEnd reports whether token k ends an operand.
func (f *File) operandEnd(k int) bool {
	if k < 0 || k >= len(f.toks) {
		return false
	}
	switch f.toks[k].k {
	case tNum, tStr:
		return true
	case tIdent:
		return !f.P.reserved(f.t(k)) || literals[f.t(k)]
	}
	return f.is(k, ")", "]", "}")
}

var assocOps = map[string]bool{"+": true, "*": true, "&&": true, "||": true, "and": true, "or": true, "??": true, "|": true, "&": true, "^": true}

// fit is v as it reads in place of tokens u..w of g: in parentheses when
// it would bind differently there.
func (g *File) fit(v value, u, w int) string {
	if v.pv >= 100 {
		return v.text
	}
	prev, next := g.t(u-1), g.t(w+1)
	nextNL := w+1 < len(g.toks) && g.toks[w+1].nl
	if v.pv == 0 {
		if g.safeSpot(u, w) {
			return v.text
		}
		return "(" + v.text + ")"
	}
	need := false
	if q, ok := precs[prev]; ok && g.operandEnd(u-2) && !g.toks[u].nl {
		if v.pv < q {
			need = true
		} else if v.pv == q {
			same := assocOps[prev]
			for op := range v.ops {
				if precs[op] == q && op != prev && !(prev == "+" && op == "-") {
					same = false
				}
			}
			need = !same
		}
	} else if (prefixOps[prev] || prev == "not") && !g.operandEnd(u-2) && v.pv < 12 {
		need = true
	}
	if q, ok := precs[next]; ok && !nextNL && v.pv < q {
		need = true
	}
	if !nextNL && (connectors[next] || next == "(" || next == "[") || next == "!" || next == "?" && g.P.ID == "Rust" {
		need = true
	}
	if need {
		return "(" + v.text + ")"
	}
	return v.text
}

// rewrite is the text of tokens lo..hi with some tokens replaced, keeping
// what is between them.
func (f *File) rewrite(lo, hi int, repl func(k int) (string, bool)) string {
	if lo > hi {
		return ""
	}
	var sb strings.Builder
	pos := f.toks[lo].s
	for k := lo; k <= hi; k++ {
		if s, ok := repl(k); ok {
			sb.WriteString(f.Src[pos:f.toks[k].s])
			sb.WriteString(s)
			pos = f.toks[k].e
		}
	}
	sb.WriteString(f.Src[pos:f.toks[hi].e])
	return sb.String()
}

// reindent moves text written at indentation from to indentation to.
func reindent(text, from, to string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if i == 0 {
			lines[i] = to + strings.TrimLeft(l, " \t")
			continue
		}
		if strings.TrimSpace(l) == "" {
			lines[i] = ""
			continue
		}
		if strings.HasPrefix(l, from) {
			lines[i] = to + l[len(from):]
		} else {
			lines[i] = to + strings.TrimLeft(l, " \t")
		}
	}
	return strings.Join(lines, "\n")
}

// body is what a function does: statements, then the value it returns.
type body struct {
	stmts  []stmt
	result [2]int // the returned value's tokens; result[0] > result[1] when none
}

func (r *fnRef) body() (body, error) {
	f, b := r.f, r.b
	var bd body
	bd.result = [2]int{1, 0}
	ss := f.stmts(b)
	inner := func(k int) bool {
		for _, x := range f.all {
			if x != b && x.kind == bFunc && x.open > b.open && x.close <= b.close && x.open < k && k <= x.close {
				return true
			}
		}
		return false
	}
	if len(ss) > 0 {
		last := ss[len(ss)-1]
		lastTok := last.last
		if f.is(lastTok, ";") {
			lastTok--
		}
		switch {
		case f.is(last.first, "return"):
			bd.result = [2]int{last.first + 1, lastTok}
			ss = ss[:len(ss)-1]
		case f.P.ID == "Ruby" && f.primary(last.first) && !f.P.reserved(f.t(last.first)) && f.items(last.first, lastTok) != nil && f.isExpr(last.first, lastTok),
			f.P.ID == "Rust" && !f.is(last.last, ";") && !f.is(last.first, "let") && f.isExpr(last.first, lastTok):
			bd.result = [2]int{last.first, lastTok}
			ss = ss[:len(ss)-1]
		}
	}
	for _, s := range ss {
		for k := s.first; k <= s.last; k++ {
			if f.is(k, "return") && !inner(k) {
				return bd, fmt.Errorf("%s returns before its end, so it can't be inlined", r.name)
			}
		}
	}
	for k := max(b.open, b.rp) + 1; k < b.close; k++ {
		if f.t(k) == r.name && f.is(k+1, "(") && !inner(k) && k != b.nameAt {
			return bd, fmt.Errorf("%s calls itself, so it can't be inlined", r.name)
		}
	}
	bd.stmts = ss
	return bd, nil
}

func (e *Engine) inlineFunc(ctx context.Context, f *File, i int, scope complete.InlineScope) (complete.InlinePlan, error) {
	var plan complete.InlinePlan
	r, err := e.function(ctx, f, i)
	if err != nil {
		return plan, err
	}
	plan.Kind, plan.Name = r.kind(), r.name
	plan.Uses = len(r.calls)
	for _, c := range r.calls {
		if c.f == f && c.name == i {
			plan.AtUse = true
		}
	}
	if len(r.values) > 0 {
		plan.Keeps = fmt.Sprintf("it is also used without being called (%s)", plural(len(r.values), "place", "places"))
	}
	bd, err := r.body()
	if err != nil {
		return plan, err
	}
	ps := r.f.params(r.b)
	var named []param
	for _, p := range ps {
		if p.variadic || p.pattern || p.name == "" && !p.self {
			return plan, fmt.Errorf("%s has a parameter that can't be inlined (%s)", r.name, short(r.f.span(p.first, p.last), 30))
		}
		if !p.self {
			named = append(named, p)
		}
	}
	if r.others > 0 {
		plan.Problems = append(plan.Problems, fmt.Sprintf("other functions are also called %s; calls to them may be inlined too", r.name))
	}
	if scope == complete.InlinePreview {
		return plan, nil
	}
	calls := r.calls
	if scope == complete.InlineThis {
		calls = nil
		for _, c := range r.calls {
			if c.f == f && c.name == i {
				calls = []call{c}
			}
		}
		if calls == nil {
			return plan, errors.New("put the caret on a call to inline just it")
		}
	}
	df := r.f
	var es edits
	for _, c := range calls {
		if err := e.inlineCall(r, bd, named, c, &es, &plan); err != nil {
			return plan, err
		}
	}
	if scope == complete.InlineAll && plan.Keeps == "" {
		parent := r.b.parent
		s, ok := df.stmtAt(parent, df.toks[r.b.open].s)
		if ok && s.first <= r.b.hdr && s.last <= r.b.close+1 {
			end := df.end(s)
			if df.P.Blocks == Indent {
				end = r.b.bodyTo
			}
			start, end := df.wholeLines(df.docStart(df.start(s)), end, true)
			es.add(df, start, end, "")
		} else {
			plan.Keeps = "its declaration is part of a larger statement"
		}
	}
	ep, err := es.plan()
	if err != nil {
		return plan, errors.New("some calls are inside others; inline them one at a time")
	}
	ep.Problems = plan.Problems
	plan.EditPlan = ep
	plan.CaretPath = f.Path
	plan.CaretAt = es.newOffset(f, f.toks[i].s)
	if len(calls) == 1 && calls[0].f == f {
		plan.CaretAt = es.newOffset(f, f.toks[calls[0].name].s)
		if calls[0].recv >= 0 {
			plan.CaretAt = es.newOffset(f, f.toks[calls[0].recv].s)
		}
	}
	return plan, nil
}

// inlineCall puts the body in place of a call.
func (e *Engine) inlineCall(r *fnRef, bd body, ps []param, c call, es *edits, plan *complete.InlinePlan) error {
	df, g := r.f, c.f
	where := fmt.Sprintf("%s:%d", shortPath(g.Path), g.line(g.toks[c.name].s)+1)
	args := g.args(c.lp, c.rp)
	vals := make([]string, len(ps))
	argOf := make([][2]int, len(ps))
	have := make([]bool, len(ps))
	pos := 0
	for _, a := range args {
		if g.is(a.first, "...", "*", "**") {
			return fmt.Errorf("the call at %s spreads its arguments, so it can't be inlined", where)
		}
		k := -1
		if a.label != "" {
			for j, p := range ps {
				if p.name == a.label || p.label == a.label {
					k = j
				}
			}
		}
		if k < 0 {
			if a.label != "" && g.P.ID != "Swift" {
				return fmt.Errorf("the call at %s names an argument %s has no parameter for", where, r.name)
			}
			k = pos
			pos++
		}
		if k >= len(ps) {
			return fmt.Errorf("the call at %s passes more arguments than %s has parameters", where, r.name)
		}
		vals[k], argOf[k], have[k] = g.argText(a), a.value, true
	}
	for j, p := range ps {
		if !have[j] {
			if p.def == "" {
				return fmt.Errorf("the call at %s passes fewer arguments than %s has parameters", where, r.name)
			}
			vals[j] = p.def
		}
	}

	_, st, ok, whole := c.stmt()
	if !ok {
		return fmt.Errorf("the call at %s isn't in a statement", where)
	}
	hasResult := bd.result[0] <= bd.result[1]
	if !whole && !hasResult {
		return fmt.Errorf("the result of %s is used at %s, but it returns nothing", r.name, where)
	}

	// The names at the call: parameters that need a variable get one that
	// is free there.
	lo, hi := 0, len(g.toks)-1
	if fn := g.funcAt(g.toks[c.name].s); fn != nil {
		lo, hi = fn.open+1, fn.close
	}
	countUses := func(name string) int {
		n := 0
		for _, s := range bd.stmts {
			n += df.count(s.first, s.last, name)
		}
		if hasResult {
			n += df.count(bd.result[0], bd.result[1], name)
		}
		return n
	}
	repl := map[string]value{}
	var prelude []string
	for j, p := range ps {
		n := countUses(p.name)
		var v value
		calls := false
		if have[j] {
			v = g.valueOf(argOf[j][0], argOf[j][1])
			calls = hasCall(g, argOf[j][0], argOf[j][1])
		} else {
			v = value{text: p.def, pv: 0}
			if !strings.ContainsAny(p.def, " +-*/") {
				v.pv = 100
			}
			calls = strings.Contains(p.def, "(")
		}
		switch {
		case n == 0:
			if have[j] && calls {
				plan.Problems = append(plan.Problems, fmt.Sprintf("the argument %s at %s would no longer be evaluated", short(vals[j], 30), where))
			}
		case !calls || n == 1:
			repl[p.name] = v
		default:
			name := g.unique(p.name, lo, hi)
			prelude = append(prelude, g.declare(name, vals[j]))
			repl[p.name] = value{text: name, pv: 100}
		}
	}
	recv, conn := "", ""
	if c.recv >= 0 {
		recv, conn = g.span(c.recv, c.name-2), g.t(c.name-1)
		if hasCall(g, c.recv, c.name-2) {
			plan.Problems = append(plan.Problems, fmt.Sprintf("the receiver %s at %s would be evaluated for each use in the body", short(recv, 30), where))
		}
		if df.P.SelfCall == "" && df.P.Self != "" && df.P.ID != "Ruby" && !g.is(c.recv, "this", "self") {
			plan.Problems = append(plan.Problems, fmt.Sprintf("%s may use members of its class without %s; check them at %s", r.name, df.P.Self, where))
		}
	}
	sub := func(lo, hi int) string {
		return df.rewrite(lo, hi, func(k int) (string, bool) {
			s := df.t(k)
			if df.toks[k].k == tIdent && !connectors[df.t(k-1)] {
				if v, ok := repl[s]; ok && !(df.is(k+1, ":") && df.is(k-1, "(", ",")) {
					return df.fit(v, k, k), true
				}
				if recv != "" && (s == "this" || s == "self" || s == "$this") && connectors[df.t(k+1)] {
					return recv, true
				}
			}
			if recv != "" && connectors[s] && df.is(k-1, "this", "self", "$this") {
				return conn, true
			}
			return "", false
		})
	}
	for name := range repl {
		for k := lo; k <= hi; k++ {
			if g.t(k) == name && g.declaredAt(k) && repl[name].text == name {
				plan.Problems = append(plan.Problems, fmt.Sprintf("%s is declared at %s too", name, where))
				break
			}
		}
	}

	indent := g.indentOf(g.start(st))
	from := ""
	if len(bd.stmts) > 0 {
		from = df.indentOf(df.start(bd.stmts[0]))
	}
	for _, s := range bd.stmts {
		prelude = append(prelude, reindent(sub(s.first, s.last), from, indent)[len(indent):])
	}
	result := ""
	if hasResult {
		result = sub(bd.result[0], bd.result[1])
	}
	stmtStart := g.lineStart(g.start(st))
	pre := ""
	for _, p := range prelude {
		pre += indent + p + "\n"
	}
	if whole {
		end := g.end(st)
		if hasResult && hasCall(df, bd.result[0], bd.result[1]) {
			line := result
			if g.P.Semi {
				line += ";"
			}
			pre += indent + line + "\n"
		}
		s, e := g.wholeLines(stmtStart, end, false)
		if s != stmtStart {
			return fmt.Errorf("the call at %s shares its line with other code; put it on its own line first", where)
		}
		es.add(g, s, e, pre)
		return nil
	}
	if pre != "" {
		if strings.TrimSpace(g.Src[stmtStart:g.start(st)]) != "" {
			return fmt.Errorf("the call at %s shares its line with other code; put it on its own line first", where)
		}
		es.add(g, stmtStart, stmtStart, pre)
	}
	first := c.name
	if c.recv >= 0 {
		first = c.recv
	}
	rv := df.valueOf(bd.result[0], bd.result[1])
	if rv.pv < 100 {
		// The substituted text may bind more loosely than the body's.
		rv.pv = min(rv.pv, df.valueOfText(result))
	}
	rv.text = result
	es.add(g, g.toks[first].s, g.toks[c.rp].e, g.fit(rv, first, c.rp))
	return nil
}

// valueOfText is how tightly text, read on its own, binds.
func (f *File) valueOfText(text string) int {
	g, err := Parse(f.Path, text, f.P.ID)
	if err != nil || len(g.toks) == 0 {
		return 0
	}
	return g.valueOf(0, len(g.toks)-1).pv
}

// safeSpot reports whether an expression with operators can replace tokens
// u..w without parentheses.
func (f *File) safeSpot(u, w int) bool {
	prev, next := f.t(u-1), f.t(w+1)
	safePrev := prev == "" || f.toks[u].nl || prev == "(" || prev == "," || prev == "=" || prev == "return" || prev == "[" ||
		prev == "{" || prev == ";" || prev == "=>" || assignOps[prev]
	safeNext := next == "" || w+1 < len(f.toks) && f.toks[w+1].nl || next == ")" || next == "," || next == ";" || next == "]" || next == "}"
	return safePrev && safeNext
}

// count is how many times name is used in tokens lo..hi.
func (f *File) count(lo, hi int, name string) int {
	n := 0
	for k := lo; k <= hi; k++ {
		if f.t(k) == name && f.toks[k].k == tIdent && !connectors[f.t(k-1)] && !(f.is(k+1, ":") && f.is(k-1, "(", ",")) {
			n++
		}
	}
	return n
}

func shortPath(p string) string {
	if i := strings.LastIndexAny(p, "/\\"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// objectKey reports whether the name at k is a key in an object or map
// literal: { name: value }, or JavaScript's shorthand { name }.
func (f *File) objectKey(k int) bool {
	depth := 0
	for j := k - 1; j >= 0; j-- {
		switch f.t(j) {
		case "}", "]", ")":
			depth++
		case "(", "[":
			if depth == 0 {
				return false
			}
			depth--
		case "{":
			if depth > 0 {
				depth--
				continue
			}
			// An object's brace follows what starts a value.
			return f.is(j-1, "(", ",", "=", ":", "return", "[", "?", "||", "&&", "??", "=>") && !(f.is(j-1, "=>") && f.opens[j] != nil)
		}
	}
	return false
}

// freshValue says what new mutable thing the value a..b makes each time it
// is evaluated ("list", "object"), or "" when it makes none.
func (f *File) freshValue(a, b int) string {
	switch {
	case f.is(a, "[") && f.match(a) == b:
		return "list"
	case f.is(a, "{") && f.match(a) == b && f.P.ID != "Ruby":
		return "object"
	case f.is(a, "{") && f.match(a) == b:
		return "hash"
	case f.is(a, "new") && f.P.ID != "Python":
		return "object"
	case f.P.ID == "Ruby" && f.is(a+1, ".") && f.is(a+2, "new"):
		return "object"
	}
	return ""
}
