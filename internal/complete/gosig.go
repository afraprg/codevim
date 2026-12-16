package complete

import (
	"context"
	"go/types"
	"strings"
)

// Signature is what parameter info shows for a call.
type Signature struct {
	Name     string
	Params   []string // "format string", "v ...any"
	Results  string   // "error", "(int, error)"; "" for none
	Variadic bool     // the last parameter takes any number of arguments
}

// Active returns the parameter that argument number arg (0-based) fills, or
// -1 when there is none.
func (s Signature) Active(arg int) int {
	switch {
	case arg < len(s.Params):
		return arg
	case s.Variadic && len(s.Params) > 0:
		return len(s.Params) - 1
	}
	return -1
}

// Signature returns the signature of the function whose name is at
// req.Offset, for parameter info. caret is the caret's offset: a call that
// is not closed yet is read as if a ")" followed the caret.
func (e *GoEngine) Signature(ctx context.Context, req GoRequest, caret int) (Signature, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	defer e.endRequest()
	chk, obj, _ := e.resolve(ctx, req)
	if obj == nil && caret >= 0 && caret <= len(req.Src) && ctx.Err() == nil {
		closed := req
		closed.Src = req.Src[:caret] + ")" + req.Src[caret:]
		chk, obj, _ = e.resolve(ctx, closed)
	}
	if obj == nil {
		return Signature{}, false
	}
	return signatureOf(obj, chk)
}

func signatureOf(obj types.Object, chk *checked) (Signature, bool) {
	sig := Signature{Name: obj.Name()}
	if b, ok := obj.(*types.Builtin); ok {
		params := strings.TrimSuffix(strings.TrimPrefix(builtinParams[b.Name()], "("), ")")
		sig.Params = SplitParams(params)
		sig.Variadic = len(sig.Params) > 0 && strings.Contains(sig.Params[len(sig.Params)-1], "...")
		sig.Results = builtinResults[b.Name()]
		return sig, true
	}
	if _, ok := obj.(*types.TypeName); ok {
		return Signature{}, false // a conversion
	}
	fn, ok := obj.Type().Underlying().(*types.Signature)
	if !ok {
		return Signature{}, false
	}
	qf := func(p *types.Package) string {
		if p == nil || p == chk.pkg {
			return ""
		}
		return p.Name()
	}
	ps := fn.Params()
	for i := 0; i < ps.Len(); i++ {
		p := ps.At(i)
		t := types.TypeString(p.Type(), qf)
		if fn.Variadic() && i == ps.Len()-1 {
			if s, ok := p.Type().(*types.Slice); ok {
				t = "..." + types.TypeString(s.Elem(), qf)
			}
		}
		if p.Name() != "" && p.Name() != "_" {
			t = p.Name() + " " + t
		}
		sig.Params = append(sig.Params, t)
	}
	sig.Variadic = fn.Variadic()
	_, sig.Results = splitSignature(fn, qf)
	return sig, true
}

// SplitParams splits a parameter list at its top-level commas, trimming
// each parameter and dropping empty ones.
func SplitParams(s string) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	add := func(p string) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '(' || c == '[' || c == '{' || c == '<':
			depth++
		case c == ')' || c == ']' || c == '}' || c == '>' && i > 0 && s[i-1] != '=' && s[i-1] != '-':
			depth = max(0, depth-1)
		case c == ',' && depth == 0:
			add(s[start:i])
			start = i + 1
		}
	}
	add(s[start:])
	return out
}
