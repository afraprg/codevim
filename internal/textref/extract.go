package textref

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"codevim/internal/complete"
)

// Extract Method: the selected statements (or expression) become a new
// function, or a method when they are in one, declared next to the
// function they are in; the names they read from it become parameters,
// and the ones they set that are used afterwards come back as results.

type xparam struct {
	name, typ string
}

// decls lists, for each name, the tokens of lo..hi where it is declared
// (assigned for the first time, in languages that don't declare).
// arrowParams reports whether name => body is a lambda in the language.
func (f *File) arrowParams() bool {
	return SameLanguage(f.P.ID, "JavaScript") || f.P.has([]string{"C#", "Scala", "Dart"}, f.P.ID)
}

// scopedDecl reports whether the name at k is declared only for a block
// inside the statement: a lambda's or a block's parameter.
func (f *File) scopedDecl(k int) bool {
	switch {
	case f.is(k+1, "=>") && f.arrowParams(), f.is(k+1, "->") && f.inBraceHead(k), f.is(k-1, "lambda"),
		f.is(k-1, "|", ",") && f.pipeParam(k),
		f.P.ID == "Swift" && f.is(k+1, "in", ",") && f.inBraceHead(k):
		return true
	case f.is(k+1, ",", ")"):
		if lp := f.enclosingParen(k); lp >= 0 && f.is(f.match(lp)+1, "=>") {
			return true
		}
	}
	for _, b := range f.all {
		if b.kind == bFunc && b.lp >= 0 && k > b.lp && k < b.rp {
			return true
		}
	}
	return false
}

func (f *File) decls(lo, hi int) map[string][]int {
	out := map[string][]int{}
	add := func(k int) { out[f.t(k)] = append(out[f.t(k)], k) }
	dynamic := f.P.ID == "Python" || f.P.ID == "Ruby" || f.P.ID == "PHP" || f.P.ID == "Lua"
	for _, b := range f.all {
		if b.kind == bFunc && b.lp >= lo && b.lp <= hi {
			for _, p := range f.params(b) {
				if p.nameTok >= 0 {
					add(p.nameTok)
				}
				if p.self && p.nameTok < 0 {
					continue
				}
			}
		}
	}
	for k := lo; k <= hi && k < len(f.toks); k++ {
		if !f.name(k) || connectors[f.t(k-1)] {
			continue
		}
		start := f.toks[k].nl || k == 0 || f.is(k-1, ";", "local", "{", "}")
		switch {
		case f.declaredAt(k):
			add(k)
		case dynamic && start && (f.is(k+1, "=") || f.is(k+1, ",") && f.tupleAssign(k)):
			add(k)
		case dynamic && f.is(k-1, ",") && f.tupleAssign(k):
			add(k)
		case f.is(k+1, "=>") && f.arrowParams() || f.is(k+1, "->") && f.inBraceHead(k),
			f.is(k-1, "lambda"),
			f.is(k-1, "|", ",") && f.pipeParam(k),
			f.P.ID == "Swift" && f.is(k+1, "in", ",") && f.inBraceHead(k),
			f.is(k-1, "as") && f.P.ID == "Python",
			f.is(k-1, "=>") && f.is(k-2, "rescue"),
			f.is(k-1, "(") && f.is(k-2, "catch") && f.is(k+1, ")"):
			add(k)
		case f.forVar(k):
			add(k)
		case f.is(k+1, ",", ")"):
			if lp := f.enclosingParen(k); lp >= 0 && f.is(f.match(lp)+1, "=>") {
				add(k)
			}
		}
	}
	return out
}

// tupleAssign reports whether name k is in "a, b = ..." at a statement's start.
func (f *File) tupleAssign(k int) bool {
	j := k
	for j > 0 && (f.name(j-1) || f.is(j-1, ",")) && !f.toks[j].nl {
		j--
	}
	if !(f.toks[j].nl || j == 0 || f.is(j-1, ";", "local")) {
		return false
	}
	for e := k; e < len(f.toks) && (f.name(e) || f.is(e, ",")); e++ {
		if f.is(e+1, "=") {
			return true
		}
	}
	return false
}

// forVar reports whether name k is a loop variable: for x in, for (x of, for k, v in.
func (f *File) forVar(k int) bool {
	j := k - 1
	for j >= 0 && (f.name(j) || f.is(j, ",", "(", "const", "let", "var", "val", "mut", "&", "local")) {
		if f.is(j, "for") {
			break
		}
		j--
	}
	if !f.is(j, "for") {
		return false
	}
	for e := k + 1; e < len(f.toks); e++ {
		if f.is(e, "in", "of", "=", ":") {
			return true
		}
		if !(f.name(e) || f.is(e, ",", ")")) {
			return false
		}
	}
	return false
}

// enclosingParen is the "(" around token k on its line, or -1.
func (f *File) enclosingParen(k int) int {
	depth := 0
	for j := k - 1; j >= 0; j-- {
		switch f.t(j) {
		case ")", "]", "}":
			depth++
		case "(", "[", "{":
			if depth == 0 {
				if f.is(j, "(") {
					return j
				}
				return -1
			}
			depth--
		}
	}
	return -1
}

// typeOf is the type written for the name declared at token k, or "".
func (f *File) typeOf(k int, ps []param) string {
	for _, p := range ps {
		if p.nameTok == k {
			return p.typ
		}
	}
	if f.is(k+1, ":") && (f.P.Params == NameColonType || f.P.ID == "Python") {
		e := k + 2
		depth := 0
		for e < len(f.toks) {
			if f.is(e, "(", "[", "<", "{") {
				depth++
			}
			if f.is(e, ")", "]", ">", "}") {
				if depth == 0 {
					break
				}
				depth--
			}
			if depth == 0 && (f.is(e, "=", ",", ";") || f.toks[e].nl) {
				break
			}
			e++
		}
		if e > k+2 {
			return f.span(k+2, e-1)
		}
		return ""
	}
	if f.P.Params == TypeName {
		j := k - 1
		depth := 0
		for j >= 0 {
			s := f.t(j)
			if s == ">" || s == "]" {
				depth++
			} else if s == "<" || s == "[" {
				depth--
			} else if depth == 0 && !(f.ident(j) && !f.P.has([]string{"final", "const", "static", "var", "auto", "let", "val", "readonly", "volatile", "register"}, s) || connectors[s] || s == "*" || s == "&" || s == "?") {
				break
			}
			j--
		}
		if j+1 < k {
			t := f.span(j+1, k-1)
			if t != "var" && t != "auto" {
				return t
			}
		}
	}
	return ""
}

// Extract plans extracting start..end into a function called name
// ("‹name›" in the signature when "").
func (e *Engine) Extract(ctx context.Context, req complete.GoRequest, start, end int, name string) (complete.ExtractPlan, error) {
	var plan complete.ExtractPlan
	f, err := e.request(req)
	if err != nil {
		return plan, err
	}
	p := f.P
	for start < end && strings.ContainsRune(" \t\r\n", rune(f.Src[start])) {
		start++
	}
	for end > start && strings.ContainsRune(" \t\r\n", rune(f.Src[end-1])) {
		end--
	}
	if start >= end {
		return plan, errors.New("select the code to extract")
	}

	// Statements, or an expression.
	bs := f.blocksAt(start)
	var b *block
	if len(bs) > 0 {
		b = bs[0]
	}
	for _, x := range bs {
		if x.kind == bClass {
			return plan, errors.New("Extract Method works inside functions")
		}
		if x.kind == bFunc {
			break
		}
	}
	var sel []stmt
	for _, s := range f.stmts(b) {
		ss, se := f.start(s), f.end(s)
		switch {
		case ss >= start && se <= end:
			sel = append(sel, s)
		case ss < end && se > start && len(sel) == 0 && !(ss <= start && se >= end):
			return plan, errors.New("select whole statements or an expression")
		case ss < end && se > start && len(sel) > 0:
			return plan, errors.New("select whole statements or an expression")
		}
	}
	expr := false
	var a, z int
	if len(sel) == 0 || f.toks[sel[0].first].s != start || f.end(sel[len(sel)-1]) != end && !(f.end(sel[len(sel)-1]) == end+1 && f.is(sel[len(sel)-1].last, ";")) {
		x, y, err := f.selection(start, end)
		if err != nil {
			return plan, errors.New("select whole statements or an expression")
		}
		a, z, expr = x, y, true
	} else {
		a, z = sel[0].first, sel[len(sel)-1].last
		for _, s := range sel {
			if chain[f.t(s.first)] {
				return plan, fmt.Errorf("the selection splits an if or case at %q; select it whole", f.t(s.first))
			}
		}
	}

	// The function it is in, and the one under the class or file that the
	// new one goes next to.
	fn := f.funcAt(f.toks[a].s)
	host := fn
	for host != nil {
		up := host.parent
		for up != nil && up.kind == bControl {
			up = up.parent
		}
		if up == nil || up.kind == bClass {
			break
		}
		host = up
	}
	lo, hi := 0, len(f.toks)-1
	var hostPs []param
	if host != nil {
		lo, hi = host.lp, host.close
		if lo < 0 {
			lo = host.open + 1
		}
		hostPs = f.params(host)
	}
	if host == nil && b != nil {
		// Top-level code in a block (a script's if or loop).
		lo, hi = 0, len(f.toks)-1
	}
	class := (*block)(nil)
	if host != nil {
		class = f.classOf(host)
		if class != nil && class.kind != bClass {
			class = nil
		}
	}

	// Control flow.
	inner := func(k int) bool {
		for _, x := range f.all {
			if x.kind == bFunc && x.open >= a && x.close <= z && x.open < k && k <= x.close {
				return true
			}
		}
		return false
	}
	returns := false
	async := false
	for k := a; k <= z; k++ {
		if inner(k) {
			continue
		}
		switch f.t(k) {
		case "return":
			if expr {
				break
			}
			last := sel[len(sel)-1]
			if k != last.first {
				return plan, errors.New("the selection returns before its end; only a return at its end can be extracted")
			}
			returns = true
		case "break", "continue", "next", "redo":
			loop := false
			for _, x := range f.blocksAt(f.toks[k].s) {
				if x.hdr < a {
					break
				}
				if p.has([]string{"for", "while", "until", "loop", "do", "foreach", "repeat", "switch", "match", "case"}, f.t(x.hdr)) || f.is(x.open, "do") {
					loop = true
					break
				}
			}
			if !loop {
				return plan, fmt.Errorf("the selection has a %s for a loop outside it", f.t(k))
			}
		case "yield":
			if p.ID != "Ruby" {
				return plan, errors.New("the selection yields, so it can't be extracted")
			}
			return plan, errors.New("the selection yields to the method's block, so it can't be extracted")
		case "retry":
			if p.ID == "Ruby" && f.find(a, k, "rescue") < 0 {
				return plan, errors.New("the selection has a retry for a rescue outside it")
			}
		case "await":
			async = true
		}
	}

	// What it reads and what it sets.
	ds := f.decls(lo, hi)
	declBefore := map[string]int{}
	declIn := map[string]int{}
	for n, ks := range ds {
		for _, k := range ks {
			if k < a {
				if _, ok := declBefore[n]; !ok {
					declBefore[n] = k
				}
			} else if k <= z {
				if _, ok := declIn[n]; !ok {
					declIn[n] = k
				}
			}
		}
	}
	usesSelf := false
	var params []string
	seen := map[string]bool{}
	assignedIn := map[string]bool{}
	for k := a; k <= z; k++ {
		s := f.t(k)
		if f.is(k, "this", "self", "$this", "super") && f.toks[k].k == tIdent {
			usesSelf = true
		}
		if !f.name(k) || connectors[f.t(k-1)] || f.is(k+1, ":") && f.is(k-1, "(", ",") && f.inArgs(k) {
			continue
		}
		if f.assigns(k) || declIn[s] == k && !f.scopedDecl(k) {
			assignedIn[s] = true
		}
		if p.ID == "Ruby" && s[0] >= 'A' && s[0] <= 'Z' {
			continue // a constant
		}
		if _, ok := declBefore[s]; !ok || seen[s] {
			continue
		}
		if d, ok := declIn[s]; ok && d <= k {
			continue
		}
		if f.is(k+1, "=") && (f.toks[k].nl || k == a) && (p.ID == "Python" || p.ID == "Ruby" || p.ID == "PHP" || p.ID == "Lua") {
			continue // written before it is read
		}
		seen[s] = true
		params = append(params, s)
	}
	var outs []string
	outDecl := map[string]bool{}
	for n := range assignedIn {
		_, before := declBefore[n]
		_, in := declIn[n]
		if !before && !in {
			continue
		}
		for k := z + 1; k <= hi; k++ {
			if f.t(k) == n && f.toks[k].k == tIdent && !connectors[f.t(k-1)] {
				outs = append(outs, n)
				outDecl[n] = in && !before
				break
			}
		}
	}
	sortByFirst(f, outs, a, z)
	if expr && len(outs) > 0 {
		outs = nil
	}
	if returns && len(outs) > 0 {
		return plan, errors.New("the selection both returns and sets variables used after it")
	}
	if len(outs) > 1 && p.Tuple == "" {
		return plan, fmt.Errorf("the selection sets %s, which are used after it, and %s functions return one value", andList(outs), p.Name)
	}
	if len(outs) > 1 && p.Tuple == "pair" && len(outs) > 3 {
		return plan, fmt.Errorf("the selection sets %s, which are used after it; Kotlin returns at most three values", andList(outs))
	}
	if len(outs) > 1 {
		mixed := false
		for _, n := range outs {
			mixed = mixed || outDecl[n] != outDecl[outs[0]]
		}
		if mixed && p.ID != "Python" && p.ID != "Ruby" && p.ID != "Lua" && p.ID != "PHP" {
			return plan, fmt.Errorf("the selection declares some of %s and changes others; split it", andList(outs))
		}
	}

	// Types.
	var guessed []string
	typeOf := func(n string) string {
		if p.Unknown == "" && p.ID != "Python" {
			return ""
		}
		k, ok := declBefore[n]
		if !ok {
			k, ok = declIn[n]
		}
		t := ""
		if ok {
			t = f.typeOf(k, hostPs)
		}
		if t == "" && p.Unknown != "" {
			t = p.Unknown
			guessed = append(guessed, n)
		}
		return t
	}
	var xps []xparam
	for _, n := range params {
		xps = append(xps, xparam{n, typeOf(n)})
	}
	result := ""
	switch {
	case expr:
		if p.Unknown != "" {
			result = p.Unknown
			guessed = append(guessed, "the result")
			if p.ID == "C" {
				result = guessCType(f.exprText(a, z))
			}
		}
	case returns:
		if fnRes := f.resultType(host); fnRes != "" {
			result = fnRes
		} else if p.Unknown != "" {
			result = p.Unknown
			guessed = append(guessed, "the result")
		}
	case len(outs) == 1:
		result = typeOf(outs[0])
	case len(outs) > 1:
		var ts []string
		for _, n := range outs {
			ts = append(ts, typeOf(n))
		}
		result = tupleType(p, ts)
	}

	// The new function.
	if name == "" {
		name = "‹name›"
	} else if err := p.checkName(name, false); err != nil {
		return plan, err
	}
	method := class != nil
	selfParam := ""
	if method && p.ID == "Python" {
		selfParam = "self"
		if len(hostPs) == 0 || !hostPs[0].self {
			selfParam = ""
		} else {
			selfParam = hostPs[0].name
		}
	}
	if method && p.ID == "Rust" && usesSelf && len(hostPs) > 0 && hostPs[0].self {
		selfParam = f.span(hostPs[0].first, hostPs[0].last)
	}
	static := host != nil && f.find(host.hdr, max(host.lp, host.hdr), "static") >= 0
	header := f.header(name, xps, result, selfParam, method, static, async)
	plan.Signature = strings.TrimSuffix(strings.TrimSpace(strings.SplitN(header, "\n", 2)[0]), " {")

	if name == "‹name›" {
		return plan, nil
	}

	// Its body.
	hostIndent := ""
	if host != nil {
		hostIndent = f.indentOf(f.toks[host.hdr].s)
	}
	unit := f.indentUnit()
	bodyIndent := hostIndent + unit
	var body []string
	if expr {
		body = append(body, f.returnLine(f.exprText(a, z)))
	} else {
		from := f.indentOf(f.start(sel[0]))
		text := f.Src[f.start(sel[0]):f.end(sel[len(sel)-1])]
		body = append(body, strings.Split(reindent(text, from, bodyIndent)[len(bodyIndent):], "\n")...)
		if len(outs) == 1 {
			body = append(body, f.returnLine(outs[0]))
		} else if len(outs) > 1 {
			body = append(body, f.returnLine(tupleValue(p, outs)))
		}
	}
	// Body lines keep their own indentation below the first.
	var fb strings.Builder
	fb.WriteString(hostIndent + header + "\n")
	for i, l := range body {
		if strings.TrimSpace(l) == "" {
			fb.WriteString("\n")
			continue
		}
		if i == 0 || !strings.HasPrefix(l, bodyIndent) {
			fb.WriteString(bodyIndent + strings.TrimLeft(l, " \t") + "\n")
		} else {
			fb.WriteString(l + "\n")
		}
	}
	fb.WriteString(f.footer(hostIndent))
	fn2 := strings.TrimRight(fb.String(), "\n")

	// The call.
	var args []string
	for _, x := range xps {
		args = append(args, x.name)
	}
	callee := name
	if method {
		switch {
		case p.ID == "Python" && selfParam == "":
			callee = class.name + "." + name
		case p.ID == "Rust" && selfParam == "":
			callee = "Self::" + name
		case p.SelfCall != "":
			callee = p.SelfCall + name
		}
	}
	callText := callee + "(" + strings.Join(args, ", ") + ")"
	if async {
		callText = "await " + callText
		if p.ID == "Rust" {
			callText = callee + "(" + strings.Join(args, ", ") + ").await"
		}
	}
	var stmtText string
	switch {
	case expr:
		stmtText = callText
	case returns:
		stmtText = "return " + callText
	case len(outs) == 0:
		stmtText = callText
	case len(outs) == 1 && outDecl[outs[0]]:
		stmtText = strings.TrimSuffix(f.declare(outs[0], callText), ";")
		if k := declIn[outs[0]]; p.has(p.DeclKeys, f.t(k-1)) && p.ID != "Groovy" {
			stmtText = f.t(k-1) + " " + outs[0] + " = " + callText // as it was declared: var, let, val...
			if f.is(k-1, "mut") && f.is(k-2, "let") {
				stmtText = "let mut " + outs[0] + " = " + callText
			}
		} else if t := f.typeOf(k, hostPs); p.Params == TypeName && t != "" {
			stmtText = t + " " + outs[0] + " = " + callText
		}
	case len(outs) == 1:
		stmtText = outs[0] + " = " + callText
	default:
		stmtText = tupleReceive(p, outs, outDecl[outs[0]], callText)
	}
	if !expr && p.Semi {
		stmtText += ";"
	}
	if p.ID == "Ruby" && returns {
		stmtText = "return " + callText
	}

	var es edits
	repStart, repEnd := f.toks[a].s, f.toks[z].e
	es.add(f, repStart, repEnd, stmtText)
	before := p.ID == "Lua" || p.ID == "C" || p.ID == "C++" && !method || host == nil
	if host == nil || before {
		at := 0
		if host != nil {
			at = f.lineStart(f.docStart(f.toks[host.hdr].s))
		} else {
			top, _ := f.stmtAt(nil, repStart)
			at = f.lineStart(f.docStart(f.start(top)))
		}
		gap := "\n\n"
		if p.ID == "Python" && !method {
			gap = "\n\n\n"
		}
		es.add(f, at, at, fn2+gap)
	} else {
		hs, ok := f.stmtAt(host.parent, f.toks[host.open].s)
		end := f.toks[host.close].e
		if ok {
			end = f.end(hs)
		}
		if p.Blocks == Indent {
			end = host.bodyTo
		}
		gap := "\n\n"
		if p.ID == "Python" && !method {
			gap = "\n\n\n"
		}
		es.add(f, end, end, gap+fn2)
	}
	ep, err := es.plan()
	if err != nil {
		return plan, err
	}
	plan.Edits = ep.Edits[f.Path]
	plan.Call = stmtText
	plan.CallAt = es.newOffset(f, repStart)
	if i := strings.Index(stmtText, callee+"("); i >= 0 {
		plan.CallAt += i + len(callee) - len(name)
	}

	if len(guessed) > 0 && !p.Loose {
		plan.Problems = append(plan.Problems, fmt.Sprintf("the types of %s are guesses (%s); check them", andList(guessed), p.Unknown))
	}
	for _, x := range f.all {
		if x.kind == bFunc && x.name == name {
			plan.Problems = append(plan.Problems, fmt.Sprintf("%s is already declared on line %d", name, f.line(f.toks[x.nameAt].s)+1))
			break
		}
	}
	if usesSelf && !method {
		plan.Problems = append(plan.Problems, fmt.Sprintf("the selection uses %s, which the new function won't have", p.Self))
	}
	return plan, nil
}

func sortByFirst(f *File, names []string, a, z int) {
	pos := map[string]int{}
	for k := a; k <= z; k++ {
		if _, ok := pos[f.t(k)]; !ok {
			pos[f.t(k)] = k
		}
	}
	for i := 1; i < len(names); i++ {
		for j := i; j > 0 && pos[names[j]] < pos[names[j-1]]; j-- {
			names[j], names[j-1] = names[j-1], names[j]
		}
	}
}

func andList(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// resultType is the result type a function declares, or "".
func (f *File) resultType(b *block) string {
	if b == nil || b.rp < 0 {
		return ""
	}
	switch {
	case f.P.Params == NameColonType || f.is(b.rp+1, "->"):
		k := b.rp + 1
		if f.is(k, ":", "->") {
			e := k + 1
			for e < b.open && !f.is(e, "{", "=", "where", "throws") {
				e++
			}
			if e > k+1 {
				return f.span(k+1, e-1)
			}
		}
	case f.P.Params == TypeName:
		if b.nameAt > b.hdr {
			j := b.nameAt - 1
			for j > b.hdr && !f.P.has([]string{"public", "private", "protected", "static", "final", "virtual", "override", "async", "inline", "internal", "abstract", "synchronized"}, f.t(j-1)) {
				j--
			}
			t := f.span(j, b.nameAt-1)
			if t != "void" {
				return t
			}
		}
	}
	return ""
}

// header is the first line of a new function.
func (f *File) header(name string, ps []xparam, result, self string, method, static, async bool) string {
	p := f.P
	var list []string
	if self != "" {
		list = append(list, self)
	}
	for _, x := range ps {
		switch {
		case x.typ == "":
			list = append(list, x.name)
		case p.Params == TypeName:
			list = append(list, x.typ+" "+x.name)
		case p.ID == "Swift":
			list = append(list, "_ "+x.name+": "+x.typ)
		default:
			list = append(list, x.name+": "+x.typ)
		}
	}
	params := "(" + strings.Join(list, ", ") + ")"
	vis := ""
	if method {
		vis = "private "
	}
	if static {
		vis += "static "
	}
	as := ""
	if async {
		as = "async "
	}
	switch p.ID {
	case "Python":
		h := "def " + name + params
		if async {
			h = "async " + h
		}
		if result != "" && result != "Any" {
			h += " -> " + result
		}
		if method && self == "" {
			h = "@staticmethod\n" + "" + h
		}
		return h + ":"
	case "Ruby":
		if len(list) == 0 {
			return "def " + name
		}
		return "def " + name + params
	case "Lua":
		return "local function " + name + params
	case "JavaScript", "react":
		if method {
			return as + name + params + " {"
		}
		return as + "function " + name + params + " {"
	case "TypeScript", "TSX":
		r := ""
		if result != "" {
			r = ": " + result
		}
		if method {
			return vis + as + name + params + r + " {"
		}
		return as + "function " + name + params + r + " {"
	case "Rust":
		r := ""
		if result != "" {
			r = " -> " + result
		}
		if async {
			return "async fn " + name + params + r + " {"
		}
		return "fn " + name + params + r + " {"
	case "Kotlin":
		r := ""
		if result != "" {
			r = ": " + result
		}
		if async {
			vis += "suspend "
		}
		return vis + "fun " + name + params + r + " {"
	case "Swift":
		r := ""
		if result != "" {
			r = " -> " + result
		}
		if async {
			r = " async" + r
		}
		return vis + "func " + name + params + r + " {"
	case "Scala":
		r := ""
		if result != "" {
			r = ": " + result
		}
		return vis + "def " + name + params + r + " = {"
	case "PHP":
		if method {
			return vis + "function " + name + params + " {"
		}
		return "function " + name + params + " {"
	case "Groovy":
		return vis + "def " + name + params + " {"
	}
	// C, C++, Java, C#, Dart: the result type first.
	r := result
	if r == "" {
		r = p.Void
	}
	if p.ID == "C#" && async {
		vis += "async "
		if r == "void" {
			r = "Task"
		} else {
			r = "Task<" + r + ">"
		}
	}
	if p.ID == "Dart" && async {
		r = "Future<" + r + ">"
		return r + " " + name + params + " async {"
	}
	if p.ID == "C" || p.ID == "C++" && !method || p.ID == "Dart" {
		vis = strings.TrimPrefix(vis, "private ")
		if p.ID == "C" {
			vis = "static "
		}
	}
	return vis + r + " " + name + params + " {"
}

func (f *File) footer(indent string) string {
	switch f.P.Blocks {
	case Indent:
		return ""
	case KeywordEnd:
		return indent + "end\n"
	}
	return indent + "}\n"
}

// returnLine returns v.
func (f *File) returnLine(v string) string {
	switch f.P.ID {
	case "Ruby", "Rust", "Scala":
		return v
	}
	if f.P.Semi {
		return "return " + v + ";"
	}
	return "return " + v
}

func tupleType(p *Profile, ts []string) string {
	if ts[0] == "" {
		return ""
	}
	switch p.Tuple {
	case "tuple", "cstuple", "record":
		if p.ID == "Python" {
			return "tuple[" + strings.Join(ts, ", ") + "]"
		}
		return "(" + strings.Join(ts, ", ") + ")"
	case "array":
		if p.Unknown != "" {
			return "[" + strings.Join(ts, ", ") + "]"
		}
	case "pair":
		if len(ts) == 2 {
			return "Pair<" + strings.Join(ts, ", ") + ">"
		}
		return "Triple<" + strings.Join(ts, ", ") + ">"
	case "cpptuple":
		return "std::tuple<" + strings.Join(ts, ", ") + ">"
	}
	return ""
}

func tupleValue(p *Profile, names []string) string {
	list := strings.Join(names, ", ")
	switch p.Tuple {
	case "array":
		return "[" + list + "]"
	case "tuple":
		if p.ID == "Python" {
			return list
		}
		return "(" + list + ")"
	case "multi":
		return list
	case "pair":
		if len(names) == 2 {
			return "Pair(" + list + ")"
		}
		return "Triple(" + list + ")"
	case "cpptuple":
		return "{" + list + "}"
	}
	return "(" + list + ")"
}

func tupleReceive(p *Profile, names []string, declare bool, call string) string {
	list := strings.Join(names, ", ")
	switch p.ID {
	case "Python", "Ruby":
		return list + " = " + call
	case "Lua":
		return "local " + list + " = " + call
	case "PHP":
		return "[" + list + "] = " + call
	case "JavaScript", "react", "TypeScript", "TSX":
		if declare {
			return "const [" + list + "] = " + call
		}
		return "[" + list + "] = " + call
	case "Rust":
		if declare {
			return "let (" + list + ") = " + call
		}
		return "(" + list + ") = " + call
	case "Swift":
		if declare {
			return "let (" + list + ") = " + call
		}
		return "(" + list + ") = " + call
	case "Kotlin", "Scala":
		return "val (" + list + ") = " + call
	case "C++":
		if declare {
			return "auto [" + list + "] = " + call
		}
		return "std::tie(" + list + ") = " + call
	case "C#":
		if declare {
			return "var (" + list + ") = " + call
		}
		return "(" + list + ") = " + call
	case "Dart":
		return "final (" + list + ") = " + call
	}
	return list + " = " + call
}
