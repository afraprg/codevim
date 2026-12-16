package textref

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"codevim/internal/complete"
)

// Extract Variable: the expression gets a variable declared before its
// statement, the way the language declares one, used in its place (and in
// place of the same expression further on, until one of its names is
// assigned again).

// where finds the statement of the code at off and the tokens of the
// function (or file) it is in.
func (f *File) where(off int, what string) (*block, stmt, int, int, error) {
	bs := f.blocksAt(off)
	var b *block
	if len(bs) > 0 {
		b = bs[0]
	}
	for _, x := range bs {
		if x.kind == bClass {
			return nil, stmt{}, 0, 0, fmt.Errorf("%s works inside functions", what)
		}
		if x.kind == bFunc {
			break
		}
	}
	s, ok := f.stmtAt(b, off)
	if !ok {
		return nil, stmt{}, 0, 0, errors.New("there is no code at the caret")
	}
	for _, k := range f.all {
		if k.kind == bFunc && k.lp >= 0 && f.toks[k.lp].s <= off && off < f.toks[k.rp].e {
			return nil, stmt{}, 0, 0, fmt.Errorf("%s doesn't work in a parameter list", what)
		}
	}
	lo, hi := 0, len(f.toks)-1
	if fn := f.funcAt(off); fn != nil {
		lo, hi = fn.open+1, fn.close
	}
	return b, s, lo, hi, nil
}

// Expressions lists the expressions around offset, innermost first.
func (e *Engine) Expressions(ctx context.Context, req complete.GoRequest, offset int) ([]complete.ExprChoice, error) {
	f, err := e.request(req)
	if err != nil {
		return nil, err
	}
	_, s, _, _, err := f.where(offset, "Extract Variable")
	if err != nil {
		return nil, err
	}
	i := f.tokAt(offset)
	if i >= len(f.toks) || f.toks[i].s > offset || f.toks[i].k == tPunct && !f.is(i, "(", "[", ")", "]") {
		if j := f.tokBefore(offset); j >= 0 && f.toks[j].e == offset {
			i = j
		}
	}
	if i < s.first || i > s.last {
		return nil, errors.New("there is no expression at the caret")
	}
	var out []complete.ExprChoice
	for _, x := range f.expressions(s, i) {
		out = append(out, complete.ExprChoice{Start: f.toks[x.first].s, End: f.toks[x.last].e, Text: short(f.exprText(x.first, x.last), 60)})
	}
	if len(out) == 0 {
		return nil, errors.New("there is no expression at the caret")
	}
	return out, nil
}

// selection reads start..end as an expression: its first and last tokens.
func (f *File) selection(start, end int) (int, int, error) {
	for start < end && strings.ContainsRune(" \t\r\n", rune(f.Src[start])) {
		start++
	}
	for end > start && strings.ContainsRune(" \t\r\n;", rune(f.Src[end-1])) {
		end--
	}
	a, b := f.tokAt(start), f.tokBefore(end)
	if a >= len(f.toks) || b < a || f.toks[a].s != start || f.toks[b].e != end {
		return 0, 0, errors.New("select a whole expression")
	}
	if !f.isExpr(a, b) || f.lhs(a, b) {
		return 0, 0, errors.New("select a whole expression")
	}
	return a, b, nil
}

// innerNames lists the names declared in statement s before token a:
// lambda parameters and loop variables that the code at a can see but the
// code before s can't.
func (f *File) innerNames(s stmt, a int) map[string]bool {
	out := map[string]bool{}
	for k := s.first; k < a; k++ {
		if !f.name(k) {
			continue
		}
		switch {
		case f.declaredAt(k),
			f.is(k+1, "=>", "->") && f.P.ID != "Rust",
			f.is(k-1, "lambda"),
			f.is(k-1, "|", ",") && f.pipeParam(k),
			f.P.ID == "Swift" && f.is(k+1, "in", ",") && f.inBraceHead(k):
			out[f.t(k)] = true
		case f.is(k+1, ",", ")", ":"):
			// (a, b) => ...
			if lp, rp := f.group(s.first, s.last, k); lp >= 0 && rp < len(f.toks) && f.is(lp, "(") && f.is(rp+1, "=>", "->") {
				out[f.t(k)] = true
			}
		}
	}
	return out
}

// pipeParam reports whether name k is in |a, b| (Ruby or Rust closure
// parameters).
func (f *File) pipeParam(k int) bool {
	if f.P.ID != "Ruby" && f.P.ID != "Rust" {
		return false
	}
	j := k
	for j > 0 && (f.name(j) || f.is(j, ",", "&", "mut")) {
		j--
	}
	return f.is(j, "|")
}

func (f *File) inBraceHead(k int) bool {
	for j := k - 1; j >= 0; j-- {
		if f.is(j, "{") {
			return true
		}
		if !f.name(j) && !f.is(j, ",") {
			return false
		}
	}
	return false
}

// ExtractVariable plans the extraction of start..end into a variable
// called name (a suggestion when ""), at every occurrence when all.
func (e *Engine) ExtractVariable(ctx context.Context, req complete.GoRequest, start, end int, name string, all bool) (complete.VariablePlan, error) {
	var plan complete.VariablePlan
	f, err := e.request(req)
	if err != nil {
		return plan, err
	}
	a, b, err := f.selection(start, end)
	if err != nil {
		return plan, err
	}
	_, s, lo, hi, err := f.where(f.toks[a].s, "Extract Variable")
	if err != nil {
		return plan, err
	}
	if b > s.last {
		return plan, errors.New("select a whole expression")
	}
	used := f.names(a, b)
	for n := range f.innerNames(s, a) {
		if used[n] {
			return plan, fmt.Errorf("the expression uses %s, which is declared in the same statement", n)
		}
	}

	// The same expression elsewhere in the function, until one of its
	// names is assigned again.
	n := b - a
	type occ struct{ a, b int }
	var occs []occ
	sel := -1
	for k := lo; k+n <= hi; k++ {
		if k == a {
			sel = len(occs)
			occs = append(occs, occ{a, b})
			continue
		}
		if !f.sameTokens(a, b, f, k, k+n) || connectors[f.t(k-1)] || f.lhs(k, k+n) || f.declaresIn(k, k+n) || f.inParamList(k) ||
			f.is(k+n+1, ":") && f.is(k-1, "{", ",", "(") && (f.objectKey(k) || f.inArgs(k)) ||
			f.toks[k+n].k == tIdent && f.is(k+n+1, "(") || f.toks[k].k == tIdent && f.is(k-1, "new") {
			continue
		}
		bs := f.blocksAt(f.toks[k].s)
		var ob *block
		if len(bs) > 0 {
			ob = bs[0]
		}
		os, ok := f.stmtAt(ob, f.toks[k].s)
		if !ok {
			continue
		}
		inner := f.innerNames(os, k)
		clash := false
		for u := range used {
			clash = clash || inner[u]
		}
		if !clash {
			occs = append(occs, occ{k, k + n})
		}
	}
	var assigned []int
	for k := lo; k <= hi; k++ {
		if f.name(k) && used[f.t(k)] && f.assigns(k) {
			assigned = append(assigned, k)
		}
	}
	from, to := sel, sel
	between := func(x, y int) bool {
		for _, k := range assigned {
			if x < k && k < y {
				return true
			}
		}
		return false
	}
	for from > 0 && !between(occs[from-1].b, occs[sel].a) {
		from--
	}
	for to+1 < len(occs) && !between(occs[sel].b, occs[to+1].a) {
		to++
	}
	window := occs[from : to+1]
	plan.Occurrences = len(window)
	if name == "" {
		name = f.unique(f.suggest(a, b), lo, hi)
	}
	plan.Name = name
	if err := f.P.checkName(name, true); err != nil {
		return plan, err
	}
	if !all {
		window = []occ{{a, b}}
	}

	// Where the declaration goes: before the statement, in the innermost
	// block around every occurrence, of the first one.
	chain := func(off int) []*block {
		bs := f.blocksAt(off)
		for i, j := 0, len(bs)-1; i < j; i, j = i+1, j-1 {
			bs[i], bs[j] = bs[j], bs[i]
		}
		return bs
	}
	common := chain(f.toks[window[0].a].s)
	for _, o := range window[1:] {
		c := chain(f.toks[o.a].s)
		k := 0
		for k < len(common) && k < len(c) && common[k] == c[k] {
			k++
		}
		common = common[:k]
	}
	var into *block
	if len(common) > 0 {
		into = common[len(common)-1]
	}
	at, ok := f.stmtAt(into, f.toks[window[0].a].s)
	if !ok {
		return plan, errors.New("there is no statement to put the variable before")
	}
	if into != nil && into.kind == bClass {
		return plan, errors.New("Extract Variable works inside functions")
	}

	value := f.exprText(a, b)
	decl := f.declare(name, value)
	if f.P.ID == "C" {
		plan.Problems = append(plan.Problems, fmt.Sprintf("the type of %s is a guess; check it", name))
	}
	var es edits
	pos := f.start(at)
	ins := ""
	ls := f.lineStart(pos)
	if strings.TrimSpace(f.Src[ls:pos]) == "" {
		ins = f.Src[ls:pos] + decl + "\n"
		pos = ls
	} else {
		ins = decl + "\n" + f.indentOf(pos)
	}
	es.add(f, pos, pos, ins)
	for _, o := range window {
		es.add(f, f.toks[o.a].s, f.toks[o.b].e, name)
	}
	ep, err := es.plan()
	if err != nil {
		return plan, err
	}
	plan.Edits = ep.Edits[f.Path]
	plan.DeclAt = pos + strings.Index(ins, decl) + strings.Index(decl, name)

	// What the text can tell about the result.
	for k := lo; k <= hi; k++ {
		if f.t(k) == name && !connectors[f.t(k-1)] {
			plan.Problems = append(plan.Problems, fmt.Sprintf("%s is already used in this function", name))
			break
		}
	}
	if loop := f.t(at.first); f.P.has([]string{"while", "for", "until", "loop", "do", "foreach", "repeat"}, loop) && !f.inKid(into, at, a) {
		plan.Problems = append(plan.Problems, fmt.Sprintf("%s would be worked out once, before the loop, rather than on every pass", short(value, 30)))
	} else {
		for k := at.first; k < a; k++ {
			if chainWord(f.t(k)) && !f.inKid(into, at, k) {
				plan.Problems = append(plan.Problems, fmt.Sprintf("%s would be worked out before the %s, even when an earlier branch is taken", short(value, 30), f.t(at.first)))
				break
			}
		}
	}
	return plan, nil
}

func chainWord(s string) bool {
	return s == "else" || s == "elif" || s == "elsif" || s == "elseif" || s == "except" || s == "catch"
}

// inKid reports whether token k of statement s is inside one of the
// statement's blocks (rather than in its headers).
func (f *File) inKid(b *block, s stmt, k int) bool {
	kids := f.blocks
	if b != nil {
		kids = b.kids
	}
	off := f.toks[k].s
	for _, c := range kids {
		if c.open >= s.first && c.open <= s.last && c.body <= off && off <= c.bodyTo {
			return true
		}
	}
	return false
}

// declare is the statement declaring name with value.
func (f *File) declare(name, value string) string {
	p := f.P
	var d string
	if p.ID == "C" {
		d = fmt.Sprintf("%s %s = %s", guessCType(value), name, value)
	} else {
		d = fmt.Sprintf(p.VarDecl, name, value)
	}
	if p.Semi {
		d += ";"
	}
	return d
}

func guessCType(v string) string {
	v = strings.TrimSpace(v)
	switch {
	case strings.HasPrefix(v, "\""):
		return "const char *"
	case strings.HasPrefix(v, "'"):
		return "char"
	case len(v) > 0 && (v[0] >= '0' && v[0] <= '9' || v[0] == '.'):
		if strings.ContainsAny(v, ".eE") && !strings.HasPrefix(v, "0x") {
			return "double"
		}
		return "int"
	}
	return "int"
}

// inParamList reports whether token k is in a function's parameter list.
func (f *File) inParamList(k int) bool {
	for _, b := range f.all {
		if b.kind == bFunc && b.lp >= 0 && k > b.lp && k < b.rp {
			return true
		}
	}
	return false
}
