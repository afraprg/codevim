package app

import (
	"context"

	"codevim/internal/complete"
	"codevim/internal/textref"
)

// refactorer is what the refactoring commands need from an engine: Go's
// type checker for Go files, and the text engine (which reads the code of
// other languages from its text) for the rest. Both take the same requests
// and return the same plans.
type refactorer interface {
	Expressions(ctx context.Context, req complete.GoRequest, offset int) ([]complete.ExprChoice, error)
	ExtractVariable(ctx context.Context, req complete.GoRequest, start, end int, name string, all bool) (complete.VariablePlan, error)
	Extract(ctx context.Context, req complete.GoRequest, start, end int, name string) (complete.ExtractPlan, error)
	Inline(ctx context.Context, req complete.GoRequest, scope complete.InlineScope) (complete.InlinePlan, error)
	FuncSignature(ctx context.Context, req complete.GoRequest) (complete.SigInfo, error)
	ChangeSignature(ctx context.Context, req complete.GoRequest, ch complete.SigChange) (complete.EditPlan, error)
	SafeDelete(ctx context.Context, req complete.GoRequest) (complete.DeletePlan, error)
}

var (
	_ refactorer = (*complete.GoEngine)(nil)
	_ refactorer = (*textref.Engine)(nil)
)

// refactorerFor returns the engine for ds's language; when there is none
// it says so (what is the command's name) and returns nil.
func (a *App) refactorerFor(ds *docState, what string) refactorer {
	if ds.doc.Path == "" {
		a.infof("%s works in saved files", what)
		return nil
	}
	if a.useGoEngine(ds) {
		return a.goEng()
	}
	id, name := "", ""
	if ds.lang != nil {
		id, name = ds.lang.ID, ds.lang.Name
	}
	if !textref.Supported(id) {
		a.infof("%s", textref.Unsupported(what, name))
		return nil
	}
	var files []string // nil: the engine walks the project itself
	if a.filesLoaded && !a.filesStale {
		files = a.files
	} else {
		a.loadFiles(nil)
	}
	overlay := map[string]string{}
	for _, o := range a.docs {
		if o.doc.Path != "" && o.doc.Dirty() {
			overlay[o.doc.Path] = o.doc.Text()
		}
	}
	e := textref.New(a.root, files, overlay)
	e.Lang = id
	return e
}

// checkName says what is wrong with name in ds's language.
func (a *App) checkName(ds *docState, name string, variable bool) error {
	if a.isGo(ds) || ds.lang == nil {
		return validIdent(name)
	}
	return textref.CheckName(ds.lang.ID, name, variable)
}
