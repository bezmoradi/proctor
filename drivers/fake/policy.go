package fake

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	maxRedact     = 32
	redactedValue = "[redacted]"
	simFileProof  = "sim_file"
)

type redaction struct {
	written string
	segs    []jsonpath.Segment
}

type policy struct {
	mode   string
	file   string
	redact []redaction
}

func parsePolicy(raw any) (policy, error) {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "policy: "+fmt.Sprintf(format, args...))
	}
	done := func(p policy) (policy, error) {
		if len(msgs) > 0 {
			return policy{}, fmt.Errorf("%s (%s)", strings.Join(msgs, "; "), RuleArgs)
		}
		return p, nil
	}
	pol, isObject := raw.(map[string]any)
	if !isObject {
		bad("mode is required, one of %s, such as { mode: http, file: environments/sims/payments.yaml }", strings.Join(Modes, ", "))
		return done(policy{})
	}
	var p policy
	mode, isText := pol["mode"].(string)
	switch {
	case pol["mode"] == nil:
		bad("mode is required, one of %s", strings.Join(Modes, ", "))
	case !isText || !slices.Contains(Modes, mode):
		bad("mode %s is not one of %s", show(pol["mode"]), strings.Join(Modes, ", "))
	default:
		p.mode = mode
	}
	for _, k := range slices.Sorted(maps.Keys(pol)) {
		if k != "mode" && k != "file" && k != "redact" {
			bad("unknown key %q; the fake driver's policy has mode, file (modes http, ws, grpc, oidc, mail and mcp) and redact (modes custom and spy)", k)
		}
	}
	if p.mode == "" {
		return done(p)
	}
	spec := modes[p.mode]
	if v, has := pol["file"]; has {
		s, isText := v.(string)
		switch {
		case !spec.settings:
			bad("file names the settings file the sim serves, and mode %s has none; remove it", p.mode)
		case !isText || s == "":
			bad("file must be the sim's settings file relative to proctor/, such as environments/sims/payments.yaml (%s)", RuleSimFile)
		default:
			p.file = s
		}
	}
	if r, has := pol["redact"]; has {
		if spec.sim {
			bad("redact is for modes custom and spy; a sim hides what its settings file's redact lists, before it records anything")
		} else {
			p.redact = parseRedact(spec, p.mode, r, bad)
		}
	}
	return done(p)
}

func parseRedact(spec modeSpec, mode string, r any, bad func(string, ...any)) []redaction {
	list, isList := r.([]any)
	switch {
	case !isList:
		bad("redact must be a list of paths in an entry, such as [$.headers.x-vendor-key, $.body.card.number], not %s", show(r))
		return nil
	case len(list) == 0:
		bad("redact is empty; leave it out, or list the paths in an entry the driver hides")
	case len(list) > maxRedact:
		bad("redact lists %d paths; at most %d are allowed", len(list), maxRedact)
	}
	var out []redaction
	seen := map[string]bool{}
	for i, e := range list {
		s, isText := e.(string)
		if !isText {
			bad("redact[%d] %s must be a path, such as $.body.password", i, show(e))
			continue
		}
		segs, err := checkRedact(spec, mode, s)
		switch {
		case err != nil:
			bad("redact[%d] %q %v", i, s, err)
		case seen[jsonpath.String(segs)]:
			bad("redact[%d] repeats %q", i, s)
		default:
			seen[jsonpath.String(segs)] = true
			out = append(out, redaction{written: s, segs: segs})
		}
	}
	return out
}

func checkRedact(spec modeSpec, mode, s string) ([]jsonpath.Segment, error) {
	if refs.Has(s) {
		return nil, errors.New("must be written out; it can't hold ${...}")
	}
	segs, err := jsonpath.ParsePattern(s)
	if err != nil {
		return nil, err
	}
	roots := redactRoots(spec)
	if len(segs) == 0 || segs[0].IsIndex || segs[0].Wildcard || segs[0].Filter != nil || !slices.Contains(roots, segs[0].Name) {
		return nil, fmt.Errorf("must start with one of %s, the keys of a mode %s entry that hold what the application sent", "$."+strings.Join(roots, ", $."), mode)
	}
	return segs, nil
}

func redactRoots(spec modeSpec) []string {
	return slices.Sorted(maps.Keys(spec.fields))
}

func redactAt(v any, segs []jsonpath.Segment) any {
	if len(segs) == 0 {
		return redactedValue
	}
	sg := segs[0]
	switch x := v.(type) {
	case map[string]any:
		switch {
		case sg.Wildcard:
			for k := range x {
				x[k] = redactAt(x[k], segs[1:])
			}
		case !sg.IsIndex:
			if child, has := x[sg.Name]; has {
				x[sg.Name] = redactAt(child, segs[1:])
			}
		}
	case []any:
		switch {
		case sg.Wildcard:
			for i := range x {
				x[i] = redactAt(x[i], segs[1:])
			}
		case sg.IsIndex:
			i := sg.Index
			if i < 0 {
				i += len(x)
			}
			if i >= 0 && i < len(x) {
				x[i] = redactAt(x[i], segs[1:])
			}
		}
	}
	return v
}

func show(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

type simFile struct {
	Path   string            `json:"path"`
	SHA256 string            `json:"sha256"`
	Files  map[string]string `json:"files"`
}

func checkSimFile(named string, settings bool, have *simFile) error {
	switch {
	case !settings && have != nil:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: sim_file is set, and this mode's sim has no settings file; Proctor sets it only for the file policy file names (%s)", RuleSimFile)
	case named != "" && have == nil:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: sim_file is missing: Proctor sets it from the file policy file names, so start this driver through proctor run (%s)", RuleSimFile)
	case named == "" && have != nil:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: sim_file is set, and policy file names no file; Proctor sets it only for the file the policy names (%s)", RuleSimFile)
	}
	return nil
}

func simFileProofOf(want *simFile, gotSHA string, gotFiles map[string]string, filesReported bool) protocol.Proof {
	if want == nil {
		return protocol.Proof{Name: simFileProof, Status: protocol.ProofUnproven,
			Detail: "policy file names no file, so nothing shows that the sim serves the settings file a code owner reviewed"}
	}
	var wrong []string
	if gotSHA != want.SHA256 {
		wrong = append(wrong, fmt.Sprintf("the sim serves a settings file with sha256 %s, and %s, which policy file names, has sha256 %s; start the sim with that file, unchanged", orNone(gotSHA), want.Path, want.SHA256))
	}
	if len(want.Files) > 0 && !filesReported {
		wrong = append(wrong, "the sim doesn't report the sha256 of the files beside its settings file; start the proctor-sim of this release")
	}
	if filesReported {
		names := map[string]bool{}
		for n := range want.Files {
			names[n] = true
		}
		for n := range gotFiles {
			names[n] = true
		}
		for _, n := range slices.Sorted(maps.Keys(names)) {
			if want.Files[n] != gotFiles[n] {
				wrong = append(wrong, fmt.Sprintf("file %s: the sim read sha256 %s, and the one beside %s has sha256 %s; start the sim with the files beside it, unchanged", n, orNone(gotFiles[n]), want.Path, orNone(want.Files[n])))
			}
		}
	}
	if len(wrong) > 0 {
		return protocol.Proof{Name: simFileProof, Status: protocol.ProofFailed, Detail: strings.Join(wrong, "; ") + " (" + RuleSimFile + ")"}
	}
	detail := fmt.Sprintf("the sim serves %s, sha256 %s", want.Path, want.SHA256)
	if len(want.Files) > 0 {
		if len(want.Files) == 1 {
			detail += ", and the file beside it"
		} else {
			detail += fmt.Sprintf(", and the %d files beside it", len(want.Files))
		}
	}
	return protocol.Proof{Name: simFileProof, Status: protocol.ProofProven, Detail: detail}
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func proveSimFile(ctx context.Context, named string, want *simFile, read func(context.Context) (string, map[string]string, bool, error)) (protocol.ProveResult, error) {
	if want == nil || named == "" {
		return protocol.ProveResult{Proofs: []protocol.Proof{simFileProofOf(nil, "", nil, false)}}, nil
	}
	sha, files, reported, err := read(ctx)
	if err != nil {
		return protocol.ProveResult{}, err
	}
	return protocol.ProveResult{Proofs: []protocol.Proof{simFileProofOf(want, sha, files, reported)}}, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
