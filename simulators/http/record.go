package simhttp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"proctor/simulators/simyaml"
)

const (
	MinBodyKept   = 64 << 10
	MaxBodyKeep   = 8 << 20
	MaxHashPaths  = 32
	MaxBodyHashes = 10000
	wholeBody     = "$"
)

var recordKeys = []string{"body_kept", "sha256"}

type hashPath struct {
	src   string
	segs  []jsonpath.Segment
	many  bool
	names []string
}

type recordSpec struct {
	kept  int
	paths []hashPath
}

func (r *Route) buildRecord(n *yaml.Node) error {
	if n.Kind == 0 {
		return nil
	}
	if n.Kind != yaml.MappingNode || len(n.Content) == 0 {
		return simyaml.NodeErrAt(n, "route %s: record must be a mapping with body_kept, sha256 or both", r.ID)
	}
	rec := &recordSpec{kept: MaxBodyKept}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		switch k.Value {
		case "body_kept":
			var kept int
			if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!int" || v.Decode(&kept) != nil || kept < MinBodyKept || kept > MaxBodyKeep {
				return simyaml.NodeErrAt(v, "route %s: record.body_kept must be a whole number of bytes from %d (64 KiB) to %d (8 MiB)", r.ID, MinBodyKept, MaxBodyKeep)
			}
			rec.kept = kept
		case "sha256":
			paths, err := r.hashPaths(v)
			if err != nil {
				return err
			}
			rec.paths = paths
		default:
			return simyaml.NodeErrAt(k, "route %s: record: unknown key %q (allowed: %s)", r.ID, k.Value, strings.Join(recordKeys, ", "))
		}
	}
	r.record = rec
	return nil
}

func (r *Route) hashPaths(n *yaml.Node) ([]hashPath, error) {
	if n.Kind != yaml.SequenceNode || len(n.Content) == 0 || len(n.Content) > MaxHashPaths {
		return nil, simyaml.NodeErrAt(n, "route %s: record.sha256 must list 1 to %d JSON paths, such as $ for the whole body or $.messages[*]", r.ID, MaxHashPaths)
	}
	var out []hashPath
	seen := map[string]bool{}
	for _, v := range n.Content {
		if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!str" {
			return nil, simyaml.NodeErrAt(v, "route %s: record.sha256: each entry is a JSON path, as text", r.ID)
		}
		segs, err := jsonpath.ParsePattern(v.Value)
		if err != nil {
			return nil, simyaml.NodeErrAt(v, "route %s: record.sha256: %v", r.ID, err)
		}
		if seen[v.Value] {
			return nil, simyaml.NodeErrAt(v, "route %s: record.sha256 lists %s twice", r.ID, v.Value)
		}
		seen[v.Value] = true
		p := hashPath{src: v.Value, segs: segs}
		for _, s := range segs {
			switch {
			case s.Wildcard:
				p.many = true
			case !s.IsIndex:
				p.names = append(p.names, s.Name)
			}
		}
		out = append(out, p)
	}
	return out, nil
}

func (rs *Routes) checkRecord(r *Route, n *yaml.Node) error {
	if r.record == nil {
		return nil
	}
	for _, p := range r.record.paths {
		if p.src == wholeBody {
			continue
		}
		for _, red := range rs.redactPaths {
			if hasPrefix(p.names, red) || hasPrefix(red, p.names) {
				return simyaml.NodeErrAt(n, "route %s: record.sha256 path %s holds, or lies inside, redact.json_paths %s, whose value the sim hides; a hash of it would give it away", r.ID, p.src, strings.Join(red, "."))
			}
		}
	}
	return nil
}

func hasPrefix(list, prefix []string) bool {
	return len(prefix) <= len(list) && slices.Equal(list[:len(prefix)], prefix)
}

func (rec *recordSpec) hashes(body capture, redacted bool) (map[string]any, bool) {
	out := map[string]any{}
	left := MaxBodyHashes
	for _, p := range rec.paths {
		if p.src == wholeBody {
			if !redacted && body.total > 0 {
				out[wholeBody] = hex.EncodeToString(body.sum[:])
				left--
			}
			continue
		}
		if !body.json {
			continue
		}
		var spans [][]byte
		full := spanAt(body.raw, skipSpace(body.raw, 0), p.segs, &spans, left)
		left -= len(spans)
		sums := make([]string, len(spans))
		for i, s := range spans {
			sum := sha256.Sum256(s)
			sums[i] = hex.EncodeToString(sum[:])
		}
		switch {
		case p.many:
			out[p.src] = sums
		case len(sums) == 1:
			out[p.src] = sums[0]
		}
		if full {
			return out, true
		}
	}
	return out, false
}

func spanAt(b []byte, at int, segs []jsonpath.Segment, out *[][]byte, left int) bool {
	if len(segs) == 0 {
		if len(*out) >= left {
			return true
		}
		*out = append(*out, b[at:valueEnd(b, at)])
		return false
	}
	seg := segs[0]
	switch {
	case b[at] == '{' && !seg.IsIndex && !seg.Wildcard:
		i := skipSpace(b, at+1)
		for b[i] != '}' {
			end := stringEnd(b, i)
			var name string
			if json.Unmarshal(b[i:end], &name) != nil {
				return false
			}
			i = skipSpace(b, skipSpace(b, end)+1)
			if name == seg.Name {
				return spanAt(b, i, segs[1:], out, left)
			}
			i = skipSpace(b, valueEnd(b, i))
			if b[i] == ',' {
				i = skipSpace(b, i+1)
			}
		}
	case b[at] == '[' && (seg.IsIndex || seg.Wildcard):
		i := skipSpace(b, at+1)
		for n := 0; b[i] != ']'; n++ {
			if seg.Wildcard || n == seg.Index {
				if spanAt(b, i, segs[1:], out, left) {
					return true
				}
				if !seg.Wildcard {
					return false
				}
			}
			i = skipSpace(b, valueEnd(b, i))
			if b[i] == ',' {
				i = skipSpace(b, i+1)
			}
		}
	}
	return false
}

func skipSpace(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

func stringEnd(b []byte, i int) int {
	for j := i + 1; j < len(b); j++ {
		switch b[j] {
		case '\\':
			j++
		case '"':
			return j + 1
		}
	}
	return len(b)
}

func valueEnd(b []byte, i int) int {
	switch b[i] {
	case '"':
		return stringEnd(b, i)
	case '{', '[':
		depth := 0
		for j := i; j < len(b); j++ {
			switch b[j] {
			case '"':
				j = stringEnd(b, j) - 1
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					return j + 1
				}
			}
		}
		return len(b)
	}
	j := i
	for j < len(b) && !strings.ContainsRune(",]} \t\r\n", rune(b[j])) {
		j++
	}
	return j
}
