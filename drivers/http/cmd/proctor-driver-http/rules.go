package main

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol/refs"
)

var (
	fillRE      = regexp.MustCompile(`^fill\(([1-9][0-9]{0,7})\)$`)
	secretRE    = regexp.MustCompile(`^secret\.[A-Za-z_][A-Za-z0-9_]*$`)
	savedNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

const (
	maxFill     = 16 << 20
	doubleSlash = "/" + "/"
)

func knownMethod(m string) bool {
	return slices.Contains(methods, m)
}

func observes(m string) bool {
	return m == "GET" || m == "HEAD" || m == "OPTIONS"
}

func destructive(m string) bool {
	return m == "PUT" || m == "PATCH" || m == "DELETE"
}

func checkRequestPath(p string) error {
	switch {
	case !strings.HasPrefix(p, "/"):
		return fmt.Errorf("path %q must start with /", p)
	case strings.HasPrefix(p, doubleSlash):
		return fmt.Errorf("path %q starts with %s, which names a host; start it with a single /", p, doubleSlash)
	case strings.ContainsAny(p, "?#\\"):
		return fmt.Errorf("path %q contains ?, # or \\; put query parameters in query", p)
	}
	for _, r := range p {
		if r <= ' ' || r == 0x7f {
			return fmt.Errorf("path %q contains a space or control character; percent-encode it, such as %%20 for a space", p)
		}
	}
	lower := strings.ToLower(p)
	if strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") {
		return fmt.Errorf("path %q contains a percent-encoded / or \\; write each segment between plain / characters", p)
	}
	for seg := range strings.SplitSeq(p[1:], "/") {
		dec, err := url.PathUnescape(seg)
		if err != nil {
			return fmt.Errorf("path %q: %v; write a literal %% as %%25", p, err)
		}
		if dec == "." || dec == ".." {
			return fmt.Errorf("path %q contains a . or .. segment; write the path it stands for without them", p)
		}
	}
	return nil
}

func checkResolvedPath(p string) error {
	switch {
	case !strings.HasPrefix(p, "/"):
		return fmt.Errorf("path %q must start with / after inserting saved values (HTTP-05)", p)
	case strings.HasPrefix(p, doubleSlash):
		return fmt.Errorf("path %q starts with %s after inserting saved values, which names a host; insert a value that doesn't start with / (HTTP-05)", p, doubleSlash)
	case strings.ContainsAny(p, "?#\\"):
		return fmt.Errorf("path %q contains ?, # or \\ after inserting saved values; insert a value without them, and put query parameters in query (HTTP-05)", p)
	}
	for _, r := range p {
		if r <= ' ' || r == 0x7f {
			return fmt.Errorf("path %q contains a space or control character after inserting saved values; insert a value without them (HTTP-05)", p)
		}
	}
	for seg := range strings.SplitSeq(p[1:], "/") {
		dec, err := url.PathUnescape(seg)
		if err != nil {
			return fmt.Errorf("path %q: %v; insert a value whose %% escapes are valid (HTTP-05)", p, err)
		}
		if seg == "." || seg == ".." || dec == "." || dec == ".." {
			return fmt.Errorf("path %q has a . or .. segment after inserting saved values; insert a value that isn't . or .. (HTTP-05)", p)
		}
	}
	return nil
}

func forbiddenHeader(name string) (rule, why string) {
	switch strings.ToLower(name) {
	case "host":
		return "HTTP-05", "the target comes from the binding"
	case "user-agent":
		return "HTTP-04", "the User-Agent comes from the binding"
	case "authorization", "proxy-authorization", "cookie":
		return "AUTH-02", "credentials come from identities, never from specifications: remove it, and send the credential through the step's identity, and cookies through its cookie jar"
	case "content-length":
		return "EXE-01", "the HTTP client sets it to the body's true length, so remove it; chunked: true sends the body without one"
	case "transfer-encoding":
		return "EXE-01", "the HTTP client sets it, so remove it; chunked: true sends the body in chunks"
	}
	return "", ""
}

func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

func isFill(name string) bool {
	m := fillRE.FindStringSubmatch(name)
	if m == nil {
		return false
	}
	n, _ := strconv.Atoi(m[1])
	return n <= maxFill
}

func isSecret(name string) bool {
	return secretRE.MatchString(name)
}

func refNames(v any) []string {
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			names, _ := refs.Names(x)
			out = append(out, names...)
		case map[string]any:
			for _, k := range sortedKeys(x) {
				walk(k)
				walk(x[k])
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(v)
	return out
}

func uniqueSorted(names []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
