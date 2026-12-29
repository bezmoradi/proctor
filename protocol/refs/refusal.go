package refs

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol/jsonpath"
)

const FillRefusal = "${%s} can't stand in %s: ${fill(N)} may stand only in an http request's body or headers, a ws.connect's headers, a ws.send's json or text, a browser.fill value, a kafka.produce's key, value or header values, a rabbitmq.publish's body or header values, an sqs.send's body or attribute values, a grpc.call's message, messages or metadata values, a lambda.invoke's event, or a lambda.url's headers, body or body_text"

func SecretRefusal(driver string) string {
	return "${%s} can't stand in %s: the " + driver + ` driver takes a secret in no argument; a declared secret may stand only in an argument that takes one, as the key of ${hmac...}, and in excludes and differs (Proctor's docs/reference/specifications.md, "Where a secret may stand")`
}

const MaxFill = 16 << 20

var (
	fillRE   = regexp.MustCompile(`^fill\(([1-9][0-9]{0,7})\)$`)
	secretRE = regexp.MustCompile(`^secret\.([A-Za-z_][A-Za-z0-9_]*)$`)
)

func FillSize(name string) (int, bool) {
	m := fillRE.FindStringSubmatch(name)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil && n <= MaxFill
}

func IsFill(name string) bool { return strings.HasPrefix(name, "fill(") }

func ValidFill(name string) bool {
	_, ok := FillSize(name)
	return ok
}

func IsSecret(name string) bool { return strings.HasPrefix(name, "secret.") }

func ValidSecret(name string) bool { return secretRE.MatchString(name) }

func SecretName(name string) string { return secretRE.FindStringSubmatch(name)[1] }

func RefuseFill(add func(rule, path, format string, args ...any), at string, value any, place string, allowed ...string) {
	switch x := value.(type) {
	case string:
		if slices.ContainsFunc(allowed, func(root string) bool { return within(at, root) }) {
			return
		}
		for _, n := range NamesIn(x) {
			if IsFill(n) {
				add("HTTP-02", at, FillRefusal, n, place)
			}
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			RefuseFill(add, jsonpath.Child(at, k), k, place)
			RefuseFill(add, jsonpath.Child(at, k), x[k], place, allowed...)
		}
	case []any:
		for i, e := range x {
			RefuseFill(add, fmt.Sprintf("%s[%d]", at, i), e, place, allowed...)
		}
	}
}

func within(at, root string) bool {
	return at == root || strings.HasPrefix(at, root+".") || strings.HasPrefix(at, root+"[")
}
