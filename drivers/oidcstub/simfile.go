package oidcstub

import (
	"context"
	"fmt"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	simFileKey   = "config"
	simFileConn  = "sim_file"
	simFileProof = "sim_file"
	simFileRule  = "SIM-01"
	simFileWhat  = "configuration"
)

var PolicySchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		simFileKey: map[string]any{"type": "string", "minLength": 1},
	},
	"additionalProperties": false,
}

var simFileSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"path":   map[string]any{"type": "string", "minLength": 1},
		"sha256": map[string]any{"type": "string", "pattern": "^[0-9a-f]{64}$"},
		"files":  map[string]any{"type": "object", "additionalProperties": false},
	},
	"required":             []string{"path", "sha256"},
	"additionalProperties": false,
}

type simFile struct {
	Path   string            `json:"path"`
	SHA256 string            `json:"sha256"`
	Files  map[string]string `json:"files"`
}

func parsePolicy(raw any) (string, error) {
	if raw == nil {
		return "", nil
	}
	if msgs := schema.Check(PolicySchema, raw); len(msgs) > 0 {
		return "", protocol.Lastingf(protocol.CauseInvalidRequest, "policy: %s; the policy has only %s, the sim's %s relative to proctor/ (%s)", strings.Join(msgs, "; "), simFileKey, simFileWhat, simFileRule)
	}
	var p map[string]string
	if err := protocol.Decode(raw, &p); err != nil {
		return "", protocol.Lastingf(protocol.CauseInvalidRequest, "policy: %v", err)
	}
	return p[simFileKey], nil
}

func checkSimFile(named string, have *simFile) error {
	switch {
	case named != "" && have == nil:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %s is missing: Proctor sets it from the file policy %s names, so start this driver through proctor run (%s)", simFileConn, simFileKey, simFileRule)
	case named == "" && have != nil:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %s is set, and policy %s names no file; Proctor sets it only for the file the policy names (%s)", simFileConn, simFileKey, simFileRule)
	}
	return nil
}

func simFileProofOf(want *simFile, gotSHA string) protocol.Proof {
	if want == nil {
		return protocol.Proof{Name: simFileProof, Status: protocol.ProofUnproven,
			Detail: fmt.Sprintf("policy %s names no file, so nothing shows that the sim serves the %s a code owner reviewed", simFileKey, simFileWhat)}
	}
	if gotSHA != want.SHA256 {
		return protocol.Proof{Name: simFileProof, Status: protocol.ProofFailed,
			Detail: fmt.Sprintf("the sim serves a %s with sha256 %s, and %s, which policy %s names, has sha256 %s; start the sim with that file, unchanged (%s)", simFileWhat, orNone(gotSHA), want.Path, simFileKey, want.SHA256, simFileRule)}
	}
	return protocol.Proof{Name: simFileProof, Status: protocol.ProofProven, Detail: fmt.Sprintf("the sim serves %s, sha256 %s", want.Path, want.SHA256)}
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func proveSimFile(ctx context.Context, want *simFile, read func(context.Context) (string, error)) (protocol.ProveResult, error) {
	if want == nil {
		return protocol.ProveResult{Proofs: []protocol.Proof{simFileProofOf(nil, "")}}, nil
	}
	sha, err := read(ctx)
	if err != nil {
		return protocol.ProveResult{}, err
	}
	return protocol.ProveResult{Proofs: []protocol.Proof{simFileProofOf(want, sha)}}, nil
}
