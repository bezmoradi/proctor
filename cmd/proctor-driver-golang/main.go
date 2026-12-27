package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/bezmoradi/proctor/protocol"
	"proctor/internal/golang"
	"proctor/internal/language"
)

type driver struct {
	reader *golang.Reader
	root   string
}

func (d *driver) Hello(context.Context, protocol.HelloParams) (protocol.HelloResult, error) {
	var operations []protocol.Operation
	for _, name := range language.Operations {
		object := map[string]any{"type": "object"}
		operations = append(operations, protocol.Operation{Name: name, Kind: protocol.KindObserve, ArgsSchema: object, FactSchema: object, Credential: protocol.CredentialNone})
	}
	return protocol.HelloResult{Name: "golang", Version: "0.0.0", Protocol: protocol.Version, Operations: operations}, nil
}

func (d *driver) Configure(context.Context, protocol.ConfigureParams) error { return nil }

func (d *driver) PolicyEntries() []protocol.PolicyEntry { return nil }

func (d *driver) Validate(context.Context, protocol.ValidateParams) (protocol.ValidateResult, error) {
	return protocol.ValidateResult{Kind: protocol.KindObserve}, nil
}

func (d *driver) Prove(context.Context) (protocol.ProveResult, error) {
	return protocol.ProveResult{}, nil
}

func (d *driver) Ready(context.Context) (protocol.ReadyResult, error) {
	return protocol.ReadyResult{Ready: true}, nil
}

func (d *driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	args, err := json.Marshal(p.Args)
	if err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: %v", p.Op, err)
	}
	fact, err := language.Answer(ctx, p.Op, args, "int and uint count as 64 bits wide", d.at)
	if err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseQueryError, "%v", err)
	}
	return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{Summary: p.Op}}, nil
}

func (d *driver) Close(context.Context, protocol.CloseParams) error { return nil }

func (d *driver) at(root string) (language.Source, error) {
	top, err := filepath.Abs(root)
	if err != nil || d.reader != nil && d.root == top {
		return d.reader, err
	}
	if err := d.end(); err != nil {
		return nil, err
	}
	d.reader, err = golang.NewReader(top, &sync.Mutex{})
	d.root = top
	return d.reader, err
}

func (d *driver) end() error {
	if d.reader == nil {
		return nil
	}
	return d.reader.Close()
}

func main() {
	d := &driver{}
	err := protocol.Serve(d)
	if ended := d.end(); err == nil {
		err = ended
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
