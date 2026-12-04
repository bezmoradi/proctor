package main

import (
	"context"
	"fmt"
	"os"

	"github.com/bezmoradi/proctor/protocol"
)

var Version = "0.0.0-dev"

const (
	driverName    = "notebook"
	opReceived    = "received"
	target        = "messages"
	policyRule    = "NOTEBOOK-01"
	bindingRule   = "NOTEBOOK-02"
	fileRule      = "NOTEBOOK-03"
	lineRule      = "NOTEBOOK-04"
	maxLine       = 1 << 20
	maxKept       = 100
	answerBudget  = 12 << 20
	scopeBudget   = 256 << 20
	maxTo         = 4096
	maxRedact     = 32
	redactedValue = "[redacted]"
)

var (
	text     = map[string]any{"type": "string"}
	flag     = map[string]any{"type": "boolean"}
	count    = map[string]any{"type": "integer", "minimum": 0}
	textList = map[string]any{"type": "array", "items": text}
)

var argsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"to":            text,
		"to_matches":    text,
		"from":          text,
		"text_contains": text,
		"after":         map[string]any{"type": []string{"integer", "string"}, "minimum": 0},
	},
	"additionalProperties": false,
}

var messageSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"seq":         map[string]any{"type": "integer", "minimum": 1},
		"at":          text,
		"from":        text,
		"to":          text,
		"headers":     map[string]any{"type": "object", "additionalProperties": textList},
		"body":        true,
		"body_base64": text,
		"meta":        map[string]any{"type": "object"},
		"too_large":   flag,
		"bytes":       count,
	},
	"required":             []string{"seq"},
	"additionalProperties": false,
}

var factSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"count":           count,
		"messages":        map[string]any{"type": "array", "items": messageSchema},
		"last_seq":        count,
		"partial_bytes":   count,
		"overflow":        flag,
		"overflow_reason": text,
	},
	"required":             []string{"count", "messages", "last_seq", "partial_bytes", "overflow"},
	"additionalProperties": false,
}

var policySchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"redact": textList,
	},
	"additionalProperties": false,
}

var connectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"file": text,
		"repository": map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"root": text},
			"required":             []string{"root"},
			"additionalProperties": false,
		},
	},
	"required":             []string{"file", "repository"},
	"additionalProperties": false,
}

type driver struct {
	redact []redaction
	book   *book
	broken map[uint64]string
}

func (d *driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	return protocol.HelloResult{
		Name:     driverName,
		Version:  Version,
		Protocol: protocol.Version,
		Operations: []protocol.Operation{{
			Name:        opReceived,
			Kind:        protocol.KindObserve,
			ArgsSchema:  argsSchema,
			FactSchema:  factSchema,
			Credential:  protocol.CredentialNone,
			Accumulates: true,
			Scan:        []string{"$.messages[*].from", "$.messages[*].to", "$.messages[*].headers", "$.messages[*].body", "$.messages[*].meta"},
		}},
		PolicySchema:     policySchema,
		ConnectionSchema: connectionSchema,
	}, nil
}

func (d *driver) Configure(ctx context.Context, p protocol.ConfigureParams) error {
	redact, err := parsePolicy(p.Policy)
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%v", err)
	}
	d.redact = redact
	if len(p.Secrets) > 0 {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: the notebook driver takes no secrets; remove each <NAME>_env key from its binding (%s)", bindingRule)
	}
	if p.Connection == nil {
		return nil
	}
	b, err := parseConnection(p.Connection)
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%v", err)
	}
	d.book = b
	return nil
}

func (d *driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	if d.book == nil || d.book.real == "" {
		return protocol.ProveResult{Proofs: []protocol.Proof{}}, nil
	}
	return protocol.ProveResult{Proofs: []protocol.Proof{{
		Name:   "rooted_reads",
		Status: protocol.ProofProven,
		Detail: fmt.Sprintf("the driver only reads, and only the notebook %s, outside the repository: every read walks from the file system's root to the notebook's folder one name at a time, as it was when the driver became ready, refuses every symbolic link on the way and at the notebook, and reads only a regular file with one link (%s)", d.book.real, fileRule),
	}}}, nil
}

func (d *driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.book == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the notebook driver has no connection")
	}
	if err := d.book.settle(); err != nil {
		return protocol.ReadyResult{Detail: err.Error(), Lasting: true}, nil
	}
	return protocol.ReadyResult{Ready: true, Detail: "notebook " + d.book.real + ", outside the repository"}, nil
}

func (d *driver) Close(ctx context.Context, p protocol.CloseParams) error {
	return protocol.Errorf(protocol.CauseInvalidRequest, "the notebook driver opens no handles")
}

func main() {
	if err := protocol.Serve(&driver{broken: map[uint64]string{}}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
