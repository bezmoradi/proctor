package mailstub

import (
	"context"
	"fmt"
	"sort"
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
		"files":  map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string", "pattern": "^[0-9a-f]{64}$"}},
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

func simFileProofOf(want *simFile, gotSHA string, gotFiles map[string]string, filesReported bool) protocol.Proof {
	if want == nil {
		return protocol.Proof{Name: simFileProof, Status: protocol.ProofUnproven,
			Detail: fmt.Sprintf("policy %s names no file, so nothing shows that the sim serves the %s a code owner reviewed", simFileKey, simFileWhat)}
	}
	var wrong []string
	if gotSHA != want.SHA256 {
		wrong = append(wrong, fmt.Sprintf("the sim serves a %s with sha256 %s, and %s, which policy %s names, has sha256 %s; start the sim with that file, unchanged", simFileWhat, orNone(gotSHA), want.Path, simFileKey, want.SHA256))
	}
	if len(want.Files) > 0 && !filesReported {
		wrong = append(wrong, "the sim doesn't report the sha256 of the files its routes answer with; start the proctor-sim-http of this release")
	}
	if filesReported {
		names := map[string]bool{}
		for n := range want.Files {
			names[n] = true
		}
		for n := range gotFiles {
			names[n] = true
		}
		sorted := make([]string, 0, len(names))
		for n := range names {
			sorted = append(sorted, n)
		}
		sort.Strings(sorted)
		for _, n := range sorted {
			if want.Files[n] != gotFiles[n] {
				wrong = append(wrong, fmt.Sprintf("answer file %s: the sim read sha256 %s, and the one beside %s has sha256 %s; start the sim with the files beside it, unchanged", n, orNone(gotFiles[n]), want.Path, orNone(want.Files[n])))
			}
		}
	}
	if len(wrong) > 0 {
		return protocol.Proof{Name: simFileProof, Status: protocol.ProofFailed, Detail: strings.Join(wrong, "; ") + " (" + simFileRule + ")"}
	}
	detail := fmt.Sprintf("the sim serves %s, sha256 %s", want.Path, want.SHA256)
	if len(want.Files) > 0 {
		detail += fmt.Sprintf(", and the %d answer files beside it", len(want.Files))
	}
	return protocol.Proof{Name: simFileProof, Status: protocol.ProofProven, Detail: detail}
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func proveSimFile(ctx context.Context, want *simFile, read func(context.Context) (string, map[string]string, bool, error)) (protocol.ProveResult, error) {
	if want == nil {
		return protocol.ProveResult{Proofs: []protocol.Proof{simFileProofOf(nil, "", nil, false)}}, nil
	}
	sha, files, reported, err := read(ctx)
	if err != nil {
		return protocol.ProveResult{}, err
	}
	return protocol.ProveResult{Proofs: []protocol.Proof{simFileProofOf(want, sha, files, reported)}}, nil
}
