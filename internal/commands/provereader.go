package commands

import (
	"context"
	"path/filepath"
	"sync"

	"proctor/internal/golang"
	"proctor/internal/integrity"
	"proctor/internal/language"
	"proctor/internal/model"
	"proctor/internal/proof"
	"proctor/internal/runner"
)

type proofReader struct {
	*golang.Reader
	turn      sync.Mutex
	started   map[string]*runner.Program
	languages map[string]*language.Program
	assumed   map[string]string
}

func isGo(function string) bool {
	_, _, other := integrity.LanguageOf(function)
	return !other
}

func newProofReader(rep *integrity.Report, proofs []model.Proof, root string) (*proofReader, error) {
	r := &proofReader{Reader: &golang.Reader{}, started: map[string]*runner.Program{}, languages: map[string]*language.Program{}, assumed: map[string]string{}}
	goes := false
	for _, p := range proofs {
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
		r.started[name] = started
		r.languages[name] = language.NewProgram(name, filepath.ToSlash(up), started.Call)
	}
	if goes {
		reader, err := golang.NewReader(root, &r.turn)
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
	r.turn.Lock()
	defer r.turn.Unlock()
	f, err := r.languages[name].Function(ctx, rest)
	if err != nil {
		return proof.Function{}, r.failed(name, err)
	}
	r.assumed[function] = f.Assumes
	return f.Function, nil
}

func (r *proofReader) Run(ctx context.Context, function string, cases []proof.Case) ([]proof.Outcome, error) {
	name, rest, other := integrity.LanguageOf(function)
	if !other {
		return r.Reader.Run(ctx, function, cases)
	}
	r.turn.Lock()
	defer r.turn.Unlock()
	outcomes, err := r.languages[name].Run(ctx, rest, cases)
	return outcomes, r.failed(name, err)
}

func (r *proofReader) failed(name string, err error) error {
	if err = proof.MarkScarcity(err); proof.IsScarcity(err) {
		r.started[name].Close()
	}
	return err
}

func (r *proofReader) assumes(function string) string {
	if isGo(function) {
		return ""
	}
	r.turn.Lock()
	defer r.turn.Unlock()
	return r.assumed[function]
}

func (r *proofReader) Close() error {
	for _, p := range r.started {
		p.Close()
	}
	return r.Reader.Close()
}
