package refs

import (
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/bezmoradi/proctor/protocol/jsonpath"
)

const FillRefusal = "${%s} can't stand in %s: ${fill(N)} may stand only in an http request's body or headers, a ws.connect's headers, a ws.send's json or text, or a browser.fill value"

func SecretRefusal(driver string) string {
	return "${%s} can't stand in %s: the " + driver + ` driver takes a secret in no argument; a declared secret may stand only in an argument that takes one, as the key of ${hmac...}, and in excludes and differs (Proctor's docs/reference/specifications.md, "Where a secret may stand")`
}

var fillRE = regexp.MustCompile(`^fill\([0-9]+\)$`)

func IsFill(name string) bool { return fillRE.MatchString(name) }

func RefuseFill(add func(rule, path, format string, args ...any), at string, value any, place string) {
	switch x := value.(type) {
	case string:
		for _, n := range NamesIn(x) {
			if IsFill(n) {
				add("HTTP-02", at, FillRefusal, n, place)
			}
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			RefuseFill(add, jsonpath.Child(at, k), k, place)
			RefuseFill(add, jsonpath.Child(at, k), x[k], place)
		}
	case []any:
		for i, e := range x {
			RefuseFill(add, fmt.Sprintf("%s[%d]", at, i), e, place)
		}
	}
}
