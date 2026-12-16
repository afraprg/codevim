package textref

// Checks over real code, for finding what the text engine gets wrong. They
// run only when SAMPLES names a folder of source files (as name.ext.actual
// files, the layout of Chroma's lexers/testdata):
//
//	SAMPLES=dir go test -run 'OnSamples' ./internal/textref
//
// TestRobustOnSamples runs every refactoring all over each file and fails
// on a panic. TestValidateOnSamples applies each one that succeeds and has
// the language's own parser (python3, node, ruby) check the result.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"codevim/internal/complete"
)

func TestRobustOnSamples(t *testing.T) {
	dir := os.Getenv("SAMPLES")
	if dir == "" {
		t.Skip()
	}
	ext := map[string]string{"javascript": "js", "typescript": "ts", "python": "py", "ruby": "rb", "rust": "rs", "java": "java",
		"c": "c", "cpp": "cpp", "csharp": "cs", "kotlin": "kt", "swift": "swift", "php": "php", "lua": "lua", "dart": "dart", "scala": "scala", "groovy": "groovy"}
	var files []string
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(p, ".actual") {
			files = append(files, p)
		}
		return nil
	})
	ctx := context.Background()
	for _, p := range files {
		base := strings.TrimSuffix(filepath.Base(p), ".actual")
		lang := strings.SplitN(base, ".", 2)[0]
		x, ok := ext[lang]
		if !ok {
			x = filepath.Ext(base)
			x = strings.TrimPrefix(x, ".")
			ok = false
			for _, v := range ext {
				ok = ok || v == x
			}
			if !ok {
				continue
			}
		}
		b, _ := os.ReadFile(p)
		src := string(b)
		name := "/x/sample." + x
		start := time.Now()
		calls, errs := 0, 0
		for off := 0; off < len(src); off += step(len(src)) {
			run := func(what string, fn func() error) {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("%s %s at %d (%q): panic %v\n%s", base, what, off, short(src[off:min(len(src), off+30)], 30), r, debug.Stack())
					}
				}()
				calls++
				if fn() != nil {
					errs++
				}
			}
			r := complete.GoRequest{Filename: name, Src: src, Offset: off}
			e := New("", nil, nil)
			run("expressions", func() error { _, err := e.Expressions(ctx, r, off); return err })
			run("inline", func() error { _, err := e.Inline(ctx, r, complete.InlineAll); return err })
			run("safedelete", func() error { _, err := e.SafeDelete(ctx, r); return err })
			run("signature", func() error {
				info, err := e.FuncSignature(ctx, r)
				if err != nil {
					return err
				}
				_, err = e.ChangeSignature(ctx, r, complete.SigChange{Name: info.Name + "2", Params: info.Params, Results: info.Results})
				return err
			})
			end := strings.IndexByte(src[off:], '\n')
			if end > 0 {
				run("extractvar", func() error { _, err := e.ExtractVariable(ctx, r, off, off+end, "v", true); return err })
				run("extract", func() error { _, err := e.Extract(ctx, r, off, off+end, "g"); return err })
			}
		}
		fmt.Printf("%-14s %6d bytes %6d calls %6d errors %v\n", base, len(src), calls, errs, time.Since(start).Round(time.Millisecond))
	}
}

func step(n int) int {
	if n > 8000 {
		return n / 1200
	}
	return 7
}

func checker(ext string) []string {
	switch ext {
	case "py":
		return []string{"python3", "-c", "import ast,sys\nfor p in sys.argv[1:]:\n  try: ast.parse(open(p).read())\n  except SyntaxError as e: print('BAD', p, e)"}
	case "js":
		return []string{"node", "--check"}
	case "rb":
		return []string{"ruby", "-c"}
	}
	return nil
}

func syntaxOK(t *testing.T, ext string, files []string) map[string]bool {
	bad := map[string]bool{}
	c := checker(ext)
	if ext == "py" {
		out, _ := exec.Command(c[0], append(c[1:], files...)...).CombinedOutput()
		for _, l := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(l, "BAD ") {
				bad[strings.Fields(l)[1]] = true
			}
		}
		return bad
	}
	for _, f := range files {
		if err := exec.Command(c[0], append(c[1:], f)...).Run(); err != nil {
			bad[f] = true
		}
	}
	return bad
}

func TestValidateOnSamples(t *testing.T) {
	dir := os.Getenv("SAMPLES")
	if dir == "" {
		t.Skip()
	}
	out := t.TempDir()
	ctx := context.Background()
	paths, _ := filepath.Glob(filepath.Join(dir, "*.actual"))
	type variant struct{ op, file, desc string }
	results := map[string][2]int{}
	var shown int
	for _, p := range paths {
		base := strings.TrimSuffix(filepath.Base(p), ".actual")
		ext := strings.TrimPrefix(filepath.Ext(base), ".")
		if checker(ext) == nil {
			continue
		}
		b, _ := os.ReadFile(p)
		src := string(b)
		orig := filepath.Join(out, "orig_"+base)
		os.WriteFile(orig, b, 0o644)
		if syntaxOK(t, ext, []string{orig})[orig] {
			continue
		}
		name := filepath.Join("/x", "f."+ext)
		f, err := Parse(name, src, "")
		if err != nil {
			continue
		}
		var vs []variant
		n := 0
		add := func(op string, eds []complete.TextEdit, desc string) {
			if len(eds) == 0 {
				return
			}
			n++
			fp := filepath.Join(out, fmt.Sprintf("%s_%s_%d.%s", base, op, n, ext))
			os.WriteFile(fp, []byte(apply(src, eds)), 0o644)
			vs = append(vs, variant{op, fp, desc})
		}
		count := map[string]int{}
		for _, b := range f.all {
			if b.kind != bFunc {
				continue
			}
			for _, s := range f.stmts(b) {
				r := complete.GoRequest{Filename: name, Src: src, Offset: f.start(s)}
				e := New("", nil, nil)
				if count["extract"] < 60 {
					if p, err := e.Extract(ctx, r, f.start(s), f.end(s), "extracted_fn"); err == nil {
						count["extract"]++
						add("extract", p.Edits, short(f.Src[f.start(s):f.end(s)], 50))
					}
				}
				if count["extractvar"] < 60 {
					for k := s.first; k <= s.last && k < s.first+12; k++ {
						ch, err := e.Expressions(ctx, r, f.toks[k].s)
						if err != nil || len(ch) == 0 {
							continue
						}
						c := ch[len(ch)/2]
						if p, err := e.ExtractVariable(ctx, r, c.Start, c.End, "extracted_v", true); err == nil {
							count["extractvar"]++
							add("extractvar", p.Edits, c.Text)
						}
						break
					}
				}
				if count["inline"] < 60 {
					for k := s.first; k <= s.last; k++ {
						if f.name(k) && (f.declaredAt(k) || f.is(k+1, "=") && f.toks[k].nl) {
							r.Offset = f.toks[k].s
							if p, err := e.Inline(ctx, r, complete.InlineAll); err == nil {
								count["inline"]++
								add("inline", p.Edits[name], f.t(k))
							}
							break
						}
					}
				}
			}
			if b.nameAt >= 0 && count["delete"] < 40 {
				r := complete.GoRequest{Filename: name, Src: src, Offset: f.toks[b.nameAt].s}
				e := New("", nil, nil)
				if p, err := e.SafeDelete(ctx, r); err == nil && len(p.Usages) == 0 {
					count["delete"]++
					add("delete", p.Edits[name], b.name)
				}
				if info, err := e.FuncSignature(ctx, r); err == nil && count["signature"] < 40 {
					ps := append([]complete.SigParam(nil), info.Params...)
					for i, j := 0, len(ps)-1; i < j; i, j = i+1, j-1 {
						ps[i], ps[j] = ps[j], ps[i]
					}
					ps = append(ps, complete.SigParam{Name: "added_p", From: -1, Default: "0"})
					if p, err := e.ChangeSignature(ctx, r, complete.SigChange{Name: info.Name + "_2", Params: ps, Results: info.Results}); err == nil {
						count["signature"]++
						add("signature", p.Edits[name], b.name)
					}
				}
			}
		}
		var files []string
		for _, v := range vs {
			files = append(files, v.file)
		}
		bad := syntaxOK(t, ext, files)
		for _, v := range vs {
			k := ext + " " + v.op
			r := results[k]
			r[0]++
			if bad[v.file] {
				r[1]++
				if shown < 14 && (os.Getenv("SHOW") == "" || os.Getenv("SHOW") == ext+" "+v.op || os.Getenv("SHOW") == ext) {
					shown++
					diff, _ := exec.Command("diff", orig, v.file).CombinedOutput()
					t.Logf("BROKEN %s %s (%s):\n%s", ext, v.op, v.desc, short2(string(diff), 900))
				}
			}
			results[k] = r
		}
	}
	for k, r := range results {
		fmt.Printf("%-16s %4d tried %4d broken\n", k, r[0], r[1])
	}
}

func short2(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
