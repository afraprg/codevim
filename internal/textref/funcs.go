package textref

import (
	"context"
	"errors"
	"fmt"
)

// fnRef is a declared function and what refers to it.
type fnRef struct {
	f      *File
	b      *block
	name   string
	class  *block // the class it is a method of, or nil
	calls  []call
	values []ref // other uses: passed as a value, imported...
	others int   // other functions declared with the same name
}

type call struct {
	f      *File
	name   int // the name's token
	recv   int // the receiver's first token ("a" of a.b.f()); -1 when none
	lp, rp int
}

type ref struct {
	f   *File
	tok int
}

func (r *fnRef) kind() string {
	if r.class != nil {
		return "method"
	}
	return "function"
}

// declOf finds the function block named by token i of f.
func (f *File) declOf(i int) *block {
	for _, b := range f.all {
		if b.kind == bFunc && b.nameAt == i {
			return b
		}
	}
	return nil
}

// function finds the function whose name or call is at token i of f.
func (e *Engine) function(ctx context.Context, f *File, i int) (*fnRef, error) {
	if !f.ident(i) {
		return nil, errors.New("put the caret on a function's name")
	}
	name := f.t(i)
	b := f.declOf(i)
	df := f
	if b == nil {
		if !f.is(i+1, "(") {
			return nil, fmt.Errorf("%s isn't a function declared here or a call", name)
		}
		member := connectors[f.t(i-1)]
		self := member && f.is(i-2, "this", "self", "$this")
		// Here first: the caller's class, then the file, then the project.
		cls := (*block)(nil)
		if fn := f.funcAt(f.toks[i].s); fn != nil {
			cls = f.classOf(fn)
		}
		var cands []*block
		for _, x := range f.all {
			if x.kind == bFunc && x.name == name && x.nameAt >= 0 && f.declOf(x.nameAt) == x {
				cands = append(cands, x)
			}
		}
		for _, x := range cands {
			if c := f.classOf(x); c == cls && (cls != nil || !member) || self && c == cls {
				b = x
			}
		}
		if b == nil {
			for _, x := range cands {
				if (f.classOf(x) != nil) == member {
					b = x
					break
				}
			}
		}
		if b == nil {
			for _, g := range e.related(ctx, f, name)[1:] {
				for _, x := range g.all {
					if x.kind == bFunc && x.name == name && (g.classOf(x) != nil) == member {
						b, df = x, g
						break
					}
				}
				if b != nil {
					break
				}
			}
		}
		if b == nil {
			return nil, fmt.Errorf("the declaration of %s wasn't found in the project", name)
		}
	}
	if k := b.nameAt; k > 0 && df.is(k-1, "get", "set") && !df.toks[k].nl && !df.is(k+1, ".", "=") && (df.P.ID == "JavaScript" || df.P.ID == "react" || df.P.ID == "TypeScript" || df.P.ID == "TSX" || df.P.ID == "Dart") {
		return nil, fmt.Errorf("%s is a %ster: a property read without a call, not a function", name, df.t(k-1))
	}
	r := &fnRef{f: df, b: b, name: name, class: df.classOf(b)}
	if r.class != nil && r.class.kind != bClass {
		r.class = nil
	}
	e.refs(ctx, r)
	return r, nil
}

// refs finds the calls and other uses of a function.
func (e *Engine) refs(ctx context.Context, r *fnRef) {
	for _, g := range e.related(ctx, r.f, r.name) {
		for k := range g.toks {
			if g.t(k) != r.name || g.toks[k].k != tIdent {
				continue
			}
			if g == r.f && k == r.b.nameAt {
				continue
			}
			if d := g.declOf(k); d != nil {
				r.others++
				continue
			}
			if g.declaredAt(k) || g.is(k+1, ":") && g.is(k-1, "{", ",") && !g.inArgs(k) {
				continue
			}
			member := connectors[g.t(k-1)]
			if g.P.ID == "Ruby" && !member && g.rubyLocal(k) {
				continue // a local variable of the same name
			}
			if r.class != nil {
				if !member {
					fn := g.funcAt(g.toks[k].s)
					if g != r.f || fn == nil || g.classOf(fn) != r.class {
						continue
					}
				}
			} else if member && g.P.ID != "Lua" {
				continue
			}
			if g.is(k+1, "(") && !g.toks[k+1].nl {
				c := call{f: g, name: k, recv: -1, lp: k + 1, rp: g.match(k + 1)}
				if c.rp < 0 {
					continue
				}
				if member {
					c.recv = g.chainStart(k - 2)
				}
				r.calls = append(r.calls, c)
				continue
			}
			r.values = append(r.values, ref{g, k})
		}
	}
}

// chainStart is the first token of the operand chain ending at token k:
// a of a.b(c)[0].
func (f *File) chainStart(k int) int {
	for k >= 0 {
		switch {
		case f.is(k, ")", "]"):
			k = f.matchBack(k)
			if k < 0 {
				return 0
			}
			if f.ident(k-1) && !f.P.reserved(f.t(k-1)) || f.is(k-1, ")", "]") {
				k--
				continue
			}
			return k
		case f.ident(k) || f.toks[k].k == tStr || f.toks[k].k == tNum:
			if connectors[f.t(k-1)] {
				k -= 2
				continue
			}
			if f.is(k-1, "new") {
				return k - 1
			}
			return k
		default:
			return k + 1
		}
	}
	return 0
}

// callStmt finds the statement a call is in and whether the call is all
// of it.
func (c call) stmt() (*block, stmt, bool, bool) {
	f := c.f
	off := f.toks[c.name].s
	bs := f.blocksAt(off)
	var b *block
	if len(bs) > 0 {
		b = bs[0]
	}
	s, ok := f.stmtAt(b, off)
	if !ok {
		return b, s, false, false
	}
	first := c.name
	if c.recv >= 0 {
		first = c.recv
	}
	last := s.last
	if f.is(last, ";") {
		last--
	}
	return b, s, true, s.first == first && last == c.rp
}

// rubyLocal reports whether the name at k is a local variable where it is:
// assigned in its method (name = ...) or a block's parameter.
func (f *File) rubyLocal(k int) bool {
	fn := f.funcAt(f.toks[k].s)
	if fn == nil || fn.open < 0 {
		return false
	}
	name := f.t(k)
	for _, p := range f.params(fn) {
		if p.name == name {
			return true
		}
	}
	hi := fn.close
	if hi < 0 {
		hi = len(f.toks) - 1
	}
	for j := fn.open; j <= hi; j++ {
		if f.t(j) != name || f.toks[j].k != tIdent || connectors[f.t(j-1)] {
			continue
		}
		if f.is(j+1, "=", "||=", "+=", "-=", "<<=") && !f.is(j+2, "=", "~") || f.is(j-1, "|", ",") && f.pipeParam(j) {
			return true
		}
	}
	return false
}

// parenless reports whether the Ruby name at k is called with arguments
// and no parentheses: name a, b.
func (f *File) parenless(k int) bool {
	n := k + 1
	if n >= len(f.toks) || f.toks[n].nl || f.toks[n].s == f.toks[k].e {
		return false
	}
	switch f.toks[n].k {
	case tStr, tNum:
		return true
	case tIdent:
		return !binWords[f.t(n)] && !f.P.has([]string{"if", "unless", "while", "until", "do", "then", "and", "or", "rescue", "end"}, f.t(n))
	}
	return f.is(n, ":", "@", "[", "*", "&", "::") && f.toks[n+1].s == f.toks[n].e
}
