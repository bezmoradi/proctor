package commands

import (
	"context"
	"path/filepath"

	"proctor/internal/golang"
	"proctor/internal/integrity"
	"proctor/internal/language"
	"proctor/internal/model"
	"proctor/internal/proof"
	"proctor/internal/runner"
)

type proofReader struct {
	*golang.Reader
	started   []*runner.Program
	languages map[string]*language.Program
	assumed   map[string]string
}

func isGo(function string) bool {
	_, _, other := integrity.LanguageOf(function)
	return !other
}

func newProofReader(rep *integrity.Report, root string) (*proofReader, error) {
	r := &proofReader{Reader: &golang.Reader{}, languages: map[string]*language.Program{}, assumed: map[string]string{}}
	goes := false
	for _, p := range rep.Proofs {
		name, _, other := integrity.LanguageOf(p.Function)
		if !other {
			goes = true
			continue
		}
		if r.languages[name] != nil {
			continue
		}
		up, err := filepath.Rel(filepath.FromSlash(model.DriverFolder(rep.ProtectedRoot, name)), ".")
		if err != nil {
			return nil, err
		}
		started, err := runner.NewProgram(rep.Config, name, runner.Options{RepoDir: root, ProtectedRoot: rep.ProtectedRoot})
		if err != nil {
			return nil, err
		}
		r.started = append(r.started, started)
		r.languages[name] = language.NewProgram(name, filepath.ToSlash(up), started.Call)
	}
	if goes {
		reader, err := golang.NewReader(root)
		if err != nil {
			return nil, err
		}
		r.Reader = reader
	}
	return r, nil
}

func (r *proofReader) Function(ctx context.Context, function string) (proof.Function, error) {
	name, rest, other := integrity.LanguageOf(function)
	if !other {
		return r.Reader.Function(ctx, function)
	}
	f, err := r.languages[name].Function(ctx, rest)
	if err != nil {
		return proof.Function{}, err
	}
	r.assumed[function] = f.Assumes
	return f.Function, nil
}

func (r *proofReader) Run(ctx context.Context, function string, cases []proof.Case) ([]proof.Outcome, error) {
	name, rest, other := integrity.LanguageOf(function)
	if !other {
		return r.Reader.Run(ctx, function, cases)
	}
	return r.languages[name].Run(ctx, rest, cases)
}

func (r *proofReader) assumes(function string) string { return r.assumed[function] }

func (r *proofReader) Close() error {
	for _, p := range r.started {
		p.Close()
	}
	return r.Reader.Close()
}
