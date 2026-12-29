package requestpath

import (
	"fmt"
	"net/url"
	"strings"
)

const doubleSlash = "/" + "/"

func Check(p string, resolved bool) error {
	after := ""
	if resolved {
		after = " after inserting saved values"
	}
	switch {
	case !strings.HasPrefix(p, "/"):
		return fmt.Errorf("path %q must start with /%s", p, after)
	case strings.HasPrefix(p, doubleSlash):
		return fmt.Errorf("path %q starts with %s%s, which names a host; start it with a single /", p, doubleSlash, after)
	case strings.ContainsAny(p, "?#\\"):
		return fmt.Errorf("path %q contains ?, # or \\%s; put query parameters in query", p, after)
	}
	for _, r := range p {
		if r <= ' ' || r == 0x7f {
			return fmt.Errorf("path %q contains a space or control character%s; remove it, or percent-encode it, such as %%20 for a space", p, after)
		}
	}
	if !resolved {
		lower := strings.ToLower(p)
		if strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") {
			return fmt.Errorf("path %q contains a percent-encoded / or \\; write each segment between plain / characters", p)
		}
	}
	for seg := range strings.SplitSeq(p[1:], "/") {
		dec, err := url.PathUnescape(seg)
		if err != nil {
			return fmt.Errorf("path %q: %v; write a literal %% as %%25", p, err)
		}
		if dec == "." || dec == ".." {
			return fmt.Errorf("path %q contains a . or .. segment%s; write the path it stands for without them", p, after)
		}
	}
	return nil
}
