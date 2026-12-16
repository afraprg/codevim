package textref

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"codevim/internal/complete"
)

// Change Signature: rename a function, and add, remove, reorder, rename or
// retype its parameters (and change its result type), updating its calls.

// FuncSignature describes the function at the caret.
func (e *Engine) FuncSignature(ctx context.Context, req complete.GoRequest) (complete.SigInfo, error) {
	var info complete.SigInfo
	f, err := e.request(req)
	if err != nil {
		return info, err
	}
	i := f.nameAt(req.Offset)
	if i < 0 {
		return info, errors.New("put the caret on a function's name")
	}
	r, err := e.function(ctx, f, i)
	if err != nil {
		return info, err
	}
	return r.info(), nil
}

func (r *fnRef) info() complete.SigInfo {
	f := r.f
	info := complete.SigInfo{Kind: r.kind(), Name: r.name, Calls: len(r.calls), Values: len(r.values)}
	for n, p := range f.params(r.b) {
		if p.self {
			info.Recv = f.span(p.first, p.last)
			continue
		}
		info.Params = append(info.Params, complete.SigParam{Name: p.name, Type: p.typ, From: n})
	}
	info.Results = f.resultType(r.b)
	p := f.P
	info.Untyped = p.Unknown == "" && p.ID != "Python" && p.ID != "PHP"
	info.Format = func(name string, ps []complete.SigParam, results string) string {
		var xs []xparam
		for _, sp := range ps {
			xs = append(xs, xparam{sp.Name, sp.Type})
		}
		h := f.header(name, xs, results, info.Recv, false, false, false)
		h = strings.TrimSuffix(strings.TrimSuffix(h, " {"), " = {")
		if p.ID == "Swift" {
			h = strings.ReplaceAll(h, "(_ ", "(")
			h = strings.ReplaceAll(h, ", _ ", ", ")
		}
		return strings.TrimSuffix(h, ":")
	}
	return info
}

// ChangeSignature plans the change.
func (e *Engine) ChangeSignature(ctx context.Context, req complete.GoRequest, ch complete.SigChange) (complete.EditPlan, error) {
	var plan complete.EditPlan
	f, err := e.request(req)
	if err != nil {
		return plan, err
	}
	i := f.nameAt(req.Offset)
	if i < 0 {
		return plan, errors.New("put the caret on a function's name")
	}
	r, err := e.function(ctx, f, i)
	if err != nil {
		return plan, err
	}
	var es edits
	problems, err := e.changeSignature(r, ch, &es)
	if err != nil {
		return plan, err
	}
	plan, err = es.plan()
	if err != nil {
		return plan, err
	}
	plan.Problems = problems
	plan.CaretPath = f.Path
	plan.CaretAt = es.newOffset(f, f.toks[i].s)
	return plan, nil
}

func (e *Engine) changeSignature(r *fnRef, ch complete.SigChange, es *edits) ([]string, error) {
	df, p := r.f, r.f.P
	info := r.info()
	old := df.params(r.b)
	var problems []string
	ch.Name = strings.TrimSpace(ch.Name)
	if err := p.checkName(ch.Name, false); err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, sp := range ch.Params {
		if err := p.checkName(sp.Name, p.Sigil != ""); err != nil {
			return nil, err
		}
		if names[sp.Name] {
			return nil, fmt.Errorf("two parameters are called %s", sp.Name)
		}
		names[sp.Name] = true
		if sp.From >= len(old) {
			return nil, errors.New("a parameter is out of range")
		}
		switch {
		case sp.Type == "" && p.Unknown != "" && !p.Loose && p.ID != "Python":
			return nil, fmt.Errorf("give %s a type", sp.Name)
		case sp.Type != "" && info.Untyped:
			return nil, fmt.Errorf("%s parameters have no types", p.Name)
		case sp.From < 0 && strings.TrimSpace(sp.Default) == "" && len(r.calls) > 0:
			return nil, fmt.Errorf("enter the value calls pass for %s", sp.Name)
		}
		if sp.From >= 0 && (old[sp.From].variadic || old[sp.From].pattern) && sp.Name != old[sp.From].name {
			return nil, fmt.Errorf("%s can't be renamed here", old[sp.From].name)
		}
	}
	for i, sp := range ch.Params {
		if sp.From >= 0 && old[sp.From].variadic && i != len(ch.Params)-1 && p.ID != "Python" && p.ID != "Swift" && p.ID != "Ruby" {
			return nil, fmt.Errorf("%s takes the rest of the arguments, so it must stay last", old[sp.From].name)
		}
	}
	if err := df.checkOrder(old, ch.Params); err != nil {
		return nil, err
	}
	for n, op := range old {
		if op.pattern {
			kept := false
			for _, sp := range ch.Params {
				kept = kept || sp.From == n
			}
			if !kept {
				return nil, errors.New("destructured parameters can't be removed here")
			}
		}
	}
	results := strings.TrimSpace(ch.Results)
	if results != strings.TrimSpace(info.Results) && info.Untyped {
		return nil, fmt.Errorf("%s functions have no result types", p.Name)
	}

	// The declaration's parameters.
	var list []string
	for _, op := range old {
		if op.self {
			list = append(list, df.span(op.first, op.last))
		}
	}
	for _, sp := range ch.Params {
		if sp.From >= 0 {
			op := old[sp.From]
			if op.name == sp.Name && op.typ == sp.Type {
				list = append(list, df.span(op.first, op.last))
				continue
			}
			list = append(list, df.paramText(sp.Name, sp.Type, op))
			continue
		}
		list = append(list, df.paramText(sp.Name, sp.Type, param{label: "", def: ""}))
	}
	if r.b.lp >= 0 && df.is(r.b.lp, "(") {
		lo, hi := df.toks[r.b.lp].e, df.toks[r.b.rp].s
		text := strings.Join(list, ", ")
		if was := df.Src[lo:hi]; strings.HasPrefix(strings.TrimLeft(was, " \t"), "\n") && len(old) > 0 && text != "" {
			// One parameter on each line, as it was.
			ind := df.indentOf(df.toks[old[0].first].s)
			end := "\n"
			if df.is(r.b.rp-1, ",") {
				end = ",\n"
			}
			text = "\n" + ind + strings.Join(list, ",\n"+ind) + end + df.indentOf(df.toks[r.b.rp].s)
		}
		if text != df.Src[lo:hi] {
			es.add(df, lo, hi, text)
		}
	} else if p.ID == "Ruby" && len(list) > 0 {
		at := df.toks[r.b.nameAt].e
		end := at
		if r.b.lp == r.b.nameAt {
			end = df.toks[r.b.rp-1].e
		}
		es.add(df, at, end, "("+strings.Join(list, ", ")+")")
	} else if len(list) > 0 {
		return nil, errors.New("the parameter list wasn't found")
	}

	// The result type.
	if results != strings.TrimSpace(info.Results) {
		if err := df.setResult(r.b, info.Results, results, es); err != nil {
			return nil, err
		}
	}

	// The body: renamed parameters; removed ones still used.
	renames := map[string]string{}
	for _, sp := range ch.Params {
		if sp.From >= 0 && old[sp.From].name != sp.Name {
			renames[old[sp.From].name] = sp.Name
		}
	}
	bodyLo, bodyHi := max(r.b.open, r.b.rp)+1, r.b.close
	for k := bodyLo; k <= bodyHi && k < len(df.toks); k++ {
		if df.toks[k].k != tIdent || connectors[df.t(k-1)] || df.is(k+1, ":") && df.is(k-1, "(", ",") && df.inArgs(k) {
			continue
		}
		if to, ok := renames[df.t(k)]; ok {
			es.add(df, df.toks[k].s, df.toks[k].e, to)
		}
	}
	for n, op := range old {
		kept := false
		for _, sp := range ch.Params {
			kept = kept || sp.From == n
		}
		if !kept && !op.self && df.count(bodyLo, bodyHi, op.name) > 0 {
			problems = append(problems, fmt.Sprintf("the body still uses %s, which is removed", op.name))
		}
	}
	for _, sp := range ch.Params {
		if sp.From < 0 && df.count(bodyLo, bodyHi, sp.Name) > 0 {
			problems = append(problems, fmt.Sprintf("the body already uses the name %s", sp.Name))
		}
	}

	// The name, wherever it is used.
	if ch.Name != r.name {
		es.add(df, df.toks[r.b.nameAt].s, df.toks[r.b.nameAt].e, ch.Name)
		for _, c := range r.calls {
			es.add(c.f, c.f.toks[c.name].s, c.f.toks[c.name].e, ch.Name)
		}
		for _, v := range r.values {
			es.add(v.f, v.f.toks[v.tok].s, v.f.toks[v.tok].e, ch.Name)
		}
	}

	// The calls.
	identity := len(ch.Params) == len(info.Params)
	for n, sp := range ch.Params {
		identity = identity && sp.From == info.Params[n].From && sp.Name == old[sp.From].name
	}
	if !identity {
		for _, c := range r.calls {
			if err := rewriteCall(c, old, ch.Params, es, &problems); err != nil {
				return nil, err
			}
		}
	}
	// In Ruby a bare name calls the method: it gets the new arguments.
	if p.ID == "Ruby" {
		var added []string
		for _, sp := range ch.Params {
			if sp.From < 0 {
				added = append(added, strings.TrimSpace(sp.Default))
			}
		}
		for _, v := range r.values {
			if !identity && v.f.parenless(v.tok) {
				problems = append(problems, fmt.Sprintf("the call at %s:%d has no parentheses; update its arguments by hand", shortPath(v.f.Path), v.f.line(v.f.toks[v.tok].s)+1))
				continue
			}
			if len(added) > 0 {
				t := v.f.toks[v.tok]
				es.add(v.f, t.e, t.e, "("+strings.Join(added, ", ")+")")
			}
		}
	}
	if r.others > 0 {
		problems = append(problems, fmt.Sprintf("other functions are also called %s; calls to them were changed too", r.name))
	}
	return problems, nil
}

// Kinds of parameter, in the order Python and Ruby want them.
const (
	pkRequired = iota
	pkOptional
	pkRest
	pkKeyword
	pkKwRest
	pkBlock
)

func (f *File) paramKind(op param) int {
	text := f.Src[f.toks[op.first].s:f.toks[op.last].e]
	switch {
	case strings.HasPrefix(text, "**"):
		return pkKwRest
	case strings.HasPrefix(text, "&") && f.P.ID == "Ruby":
		return pkBlock
	case strings.HasPrefix(text, "*"):
		return pkRest
	case f.P.ID == "Ruby" && op.nameTok >= 0 && f.is(op.nameTok+1, ":"):
		return pkKeyword
	case op.def != "":
		return pkOptional
	}
	return pkRequired
}

// checkOrder says what is wrong with the order of the new parameters in
// languages that have rules for it.
func (f *File) checkOrder(old []param, ps []complete.SigParam) error {
	id := f.P.ID
	if id != "Python" && id != "Ruby" && id != "C++" && id != "C#" {
		return nil
	}
	name := func(sp complete.SigParam) string { return sp.Name }
	prevKind, prev := -1, ""
	for _, sp := range ps {
		kind := pkRequired
		if sp.From >= 0 {
			if old[sp.From].self {
				continue
			}
			kind = f.paramKind(old[sp.From])
		}
		switch {
		case prevKind == pkBlock:
			return fmt.Errorf("%s takes the block, so it must stay last", prev)
		case prevKind == pkKwRest && kind != pkBlock:
			return fmt.Errorf("%s takes the remaining keywords, so it must come after %s", prev, name(sp))
		case id == "Ruby" && prevKind == pkKeyword && kind < pkKeyword:
			return fmt.Errorf("%s is a keyword parameter, so %s can't come after it", prev, name(sp))
		case id == "Python" && prevKind >= pkRest && sp.From < 0:
			return fmt.Errorf("%s would only be passed by keyword after %s; put it before", name(sp), prev)
		case id != "Ruby" && kind == pkRequired && prevKind == pkOptional:
			return fmt.Errorf("%s has no default value, so it can't come after %s, which has one", name(sp), prev)
		}
		if kind > prevKind || id == "Ruby" && !(prevKind == pkRest && kind == pkRequired) {
			prevKind = max(prevKind, kind)
		}
		prev = name(sp)
	}
	return nil
}

// paramText writes a parameter.
func (f *File) paramText(name, typ string, was param) string {
	p := f.P
	s := name
	switch {
	case typ == "":
	case p.Params == TypeName || p.ID == "PHP":
		s = typ + " " + name
	default:
		s = name + ": " + typ
	}
	if p.ID == "Swift" && was.label != "" && was.label != was.name {
		s = was.label + " " + s
	}
	if was.def != "" {
		if p.ID == "Python" && typ == "" {
			s += "=" + was.def
		} else {
			s += " = " + was.def
		}
	}
	return s
}

// setResult changes a function's result type from old to now.
func (f *File) setResult(b *block, old, now string, es *edits) error {
	p := f.P
	switch {
	case p.Params == TypeName && p.ID != "PHP":
		if b.nameAt <= b.hdr && old == "" {
			return errors.New("the result type wasn't found")
		}
		j := b.nameAt - 1
		for j > b.hdr && !p.has([]string{"public", "private", "protected", "static", "final", "virtual", "override", "async", "inline", "internal", "abstract", "synchronized"}, f.t(j-1)) {
			j--
		}
		if now == "" {
			now = p.Void
		}
		es.add(f, f.toks[j].s, f.toks[b.nameAt-1].e, now)
		return nil
	}
	arrow := ": "
	if p.ID == "Rust" || p.ID == "Swift" || p.ID == "Python" {
		arrow = " -> "
	}
	k := b.rp + 1
	if f.is(k, ":", "->") {
		e := k + 1
		for e < b.open && !f.is(e, "{", "=", "where", "throws") {
			e++
		}
		if now == "" {
			es.add(f, f.toks[b.rp].e, f.toks[e-1].e, "")
		} else {
			es.add(f, f.toks[k+1].s, f.toks[e-1].e, now)
		}
		return nil
	}
	if now != "" {
		es.add(f, f.toks[b.rp].e, f.toks[b.rp].e, arrow+now)
	}
	return nil
}

// rewriteCall updates a call's arguments for new parameters.
func rewriteCall(c call, old []param, ps []complete.SigParam, es *edits, problems *[]string) error {
	g := c.f
	where := fmt.Sprintf("%s:%d", shortPath(g.Path), g.line(g.toks[c.name].s)+1)
	var named []param
	for _, op := range old {
		if !op.self {
			named = append(named, op)
		}
	}
	args := g.args(c.lp, c.rp)
	byOld := make([]*arg, len(named))
	pos := 0
	for n := range args {
		a := &args[n]
		if g.is(a.first, "...", "*", "**") {
			*problems = append(*problems, fmt.Sprintf("the call at %s spreads its arguments; update it by hand", where))
			return nil
		}
		k := -1
		if a.label != "" {
			for j, op := range named {
				if op.name == a.label || op.label == a.label {
					k = j
				}
			}
		}
		if k < 0 {
			k = pos
			pos++
		}
		if k < len(named) {
			byOld[k] = a
		} else {
			*problems = append(*problems, fmt.Sprintf("the call at %s passes more arguments than the function has parameters", where))
			return nil
		}
	}
	// From the declaration's index (all parameters) to named's.
	idx := map[int]int{}
	j := 0
	for n, op := range old {
		if !op.self {
			idx[n] = j
			j++
		}
	}
	var out []string
	var pending []string // defaults of skipped parameters, written only if a later argument follows
	for _, sp := range ps {
		text, label := "", ""
		if sp.From >= 0 {
			op := named[idx[sp.From]]
			a := byOld[idx[sp.From]]
			if a == nil {
				if op.def != "" {
					pending = append(pending, op.def)
					continue
				}
				*problems = append(*problems, fmt.Sprintf("the call at %s doesn't pass %s", where, op.name))
				return nil
			}
			text = g.argText(*a)
			if a.label != "" {
				label = a.label
				if a.label == op.name {
					label = sp.Name
				}
			}
		} else {
			text = strings.TrimSpace(sp.Default)
		}
		if g.P.ID == "Swift" && label == "" {
			label = sp.Name
			if sp.From >= 0 && named[idx[sp.From]].label == "_" {
				label = ""
			}
		}
		out = append(out, pending...)
		pending = nil
		if label != "" {
			sep := ": "
			if g.P.ID == "Python" {
				sep = "="
			} else if g.P.ID == "Kotlin" || g.P.ID == "Scala" {
				sep = " = "
			}
			text = label + sep + text
		}
		out = append(out, text)
	}
	text := strings.Join(out, ", ")
	lo, hi := g.toks[c.lp].e, g.toks[c.rp].s
	if text != g.Src[lo:hi] {
		es.add(g, lo, hi, text)
	}
	return nil
}
