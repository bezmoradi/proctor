package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
)

var Version = "0.0.0-dev"

const (
	driverName   = "fs"
	opTree       = "tree"
	opRead       = "read"
	maxRoots     = 16
	maxDepth     = 64
	maxEntries   = 10000
	maxExclude   = 32
	maxPath      = 4096
	keepBytes    = 1 << 20
	answerBudget = 12 << 20
)

const (
	formatText   = "text"
	formatLines  = "lines"
	formatJSON   = "json"
	formatYAML   = "yaml"
	formatDotenv = "dotenv"
)

var formats = []string{formatText, formatLines, formatJSON, formatYAML, formatDotenv}

const (
	typeFile    = "file"
	typeDir     = "dir"
	typeSymlink = "symlink"
	typeOther   = "other"
)

var (
	text     = map[string]any{"type": "string"}
	flag     = map[string]any{"type": "boolean"}
	count    = map[string]any{"type": "integer", "minimum": 0}
	textList = map[string]any{"type": "array", "items": text}
	rootName = map[string]any{"type": "string", "pattern": `^[a-z][a-z0-9_-]{0,63}$`}
	types    = map[string]any{"type": "string", "enum": []string{typeFile, typeDir, typeSymlink, typeOther}}
)

var treeArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"root":    rootName,
		"path":    text,
		"depth":   map[string]any{"type": "integer", "minimum": 1, "maximum": maxDepth},
		"sha256":  flag,
		"exclude": textList,
		"after":   text,
	},
	"required":             []string{"root"},
	"additionalProperties": false,
}

var readArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"root":   rootName,
		"path":   text,
		"format": map[string]any{"type": "string", "enum": formats},
	},
	"required":             []string{"root", "path"},
	"additionalProperties": false,
}

var entrySchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"path":   text,
		"type":   types,
		"size":   count,
		"mode":   text,
		"links":  count,
		"target": text,
		"sha256": text,
	},
	"required":             []string{"path", "type"},
	"additionalProperties": false,
}

var treeFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"root":            text,
		"path":            text,
		"exists":          flag,
		"type":            types,
		"mode":            text,
		"target":          text,
		"entries":         map[string]any{"type": "array", "items": entrySchema},
		"count":           count,
		"last_path":       text,
		"overflow":        flag,
		"overflow_reason": text,
	},
	"required":             []string{"root", "path", "exists", "overflow"},
	"additionalProperties": false,
}

var readFactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"root":            text,
		"path":            text,
		"exists":          flag,
		"type":            types,
		"size":            count,
		"mode":            text,
		"links":           count,
		"target":          text,
		"sha256":          text,
		"format":          text,
		"text":            text,
		"text_truncated":  flag,
		"lines":           textList,
		"json":            true,
		"yaml":            true,
		"dotenv":          map[string]any{"type": "object", "additionalProperties": text},
		"parse_error":     text,
		"overflow":        flag,
		"overflow_reason": text,
	},
	"required":             []string{"root", "path", "exists", "overflow"},
	"additionalProperties": false,
}

var policySchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"roots": map[string]any{"type": "array", "items": rootName},
	},
	"required":             []string{"roots"},
	"additionalProperties": false,
}

var connectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"roots": map[string]any{"type": "object", "additionalProperties": text},
		"repository": map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"root": text},
			"required":             []string{"root"},
			"additionalProperties": false,
		},
	},
	"required":             []string{"roots", "repository"},
	"additionalProperties": false,
}

type driver struct {
	roots map[string]*root
	repo  *location
}

func (d *driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	return protocol.HelloResult{
		Name:     driverName,
		Version:  Version,
		Protocol: protocol.Version,
		Operations: []protocol.Operation{{
			Name:       opTree,
			Kind:       protocol.KindObserve,
			ArgsSchema: treeArgsSchema,
			FactSchema: treeFactSchema,
			Credential: protocol.CredentialNone,
		}, {
			Name:       opRead,
			Kind:       protocol.KindObserve,
			ArgsSchema: readArgsSchema,
			FactSchema: readFactSchema,
			Credential: protocol.CredentialNone,
		}},
		PolicySchema:     policySchema,
		ConnectionSchema: connectionSchema,
	}, nil
}

func (d *driver) Configure(ctx context.Context, p protocol.ConfigureParams) error {
	roots, err := parsePolicy(p.Policy)
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%v", err)
	}
	d.roots = roots
	if len(p.Secrets) > 0 {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: the fs driver takes no secrets; remove each <NAME>_env key from its binding (%s)", bindingRule)
	}
	if p.Connection == nil {
		return nil
	}
	repo, err := parseConnection(p.Connection, roots)
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%v", err)
	}
	d.repo = repo
	return nil
}

func (d *driver) PolicyEntries() []protocol.PolicyEntry {
	out := make([]protocol.PolicyEntry, 0, len(d.roots))
	for _, name := range sortedKeys(d.roots) {
		out = append(out, protocol.PolicyEntry{Key: entryKey(name), Rule: policyRule, Use: fmt.Sprintf("a step that reads it, fs.tree or fs.read with root: %s", name)})
	}
	return out
}

func entryKey(name string) string {
	return "roots." + name
}

func (d *driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	var where []string
	for _, name := range sortedKeys(d.roots) {
		where = append(where, fmt.Sprintf("%s (%s)", name, d.roots[name].real))
	}
	return protocol.ProveResult{Proofs: []protocol.Proof{{
		Name:   "rooted_reads",
		Status: protocol.ProofProven,
		Detail: fmt.Sprintf("the driver only reads, and only inside its roots %s, each at the real path it had when the driver became ready: every read walks from the file system's root to the file one name at a time, refuses .., absolute paths and every symbolic link on the way, reports a symbolic link it is asked for as a link without following it, and reads the content only of a regular file with one link (%s)", strings.Join(where, ", "), readRule),
	}}}, nil
}

func (d *driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.repo == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the fs driver has no connection")
	}
	var shown []string
	for _, name := range sortedKeys(d.roots) {
		r := d.roots[name]
		if err := r.settle(d.repo); err != nil {
			return protocol.ReadyResult{Detail: fmt.Sprintf("root %s: %v", name, err), Lasting: true}, nil
		}
		shown = append(shown, fmt.Sprintf("%s (%s)", name, r.real))
	}
	return protocol.ReadyResult{Ready: true, Detail: "roots, each a folder outside the repository: " + strings.Join(shown, ", ")}, nil
}

func (d *driver) Close(ctx context.Context, p protocol.CloseParams) error {
	return protocol.Errorf(protocol.CauseInvalidRequest, "the fs driver opens no handles")
}

func main() {
	if err := protocol.Serve(&driver{}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
