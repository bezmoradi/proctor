package protdiff

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"

	"github.com/bezmoradi/proctor/protocol/plural"
)

const rootPath = "(policy)"

var plainKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

func jsonPaths(root string, was, now any) []string {
	var out []string
	diffJSON(root, was, now, &out)
	return out
}

func diffJSON(at string, was, now any, out *[]string) {
	if canonical(was) == canonical(now) {
		return
	}
	wm, wasObject := was.(map[string]any)
	nm, nowObject := now.(map[string]any)
	if was == nil && len(nm) > 0 {
		wm, wasObject = map[string]any{}, true
	}
	if now == nil && len(wm) > 0 {
		nm, nowObject = map[string]any{}, true
	}
	if wasObject && nowObject {
		seen := map[string]bool{}
		for k := range wm {
			seen[k] = true
		}
		for k := range nm {
			seen[k] = true
		}
		for _, k := range slices.Sorted(maps.Keys(seen)) {
			w, inWas := wm[k]
			n, inNow := nm[k]
			p := joinKey(at, k)
			switch {
			case !inWas:
				*out = append(*out, p+": + "+canonical(n))
			case !inNow:
				*out = append(*out, p+": - "+canonical(w))
			default:
				diffJSON(p, w, n, out)
			}
		}
		return
	}
	wl, wasList := was.([]any)
	nl, nowList := now.([]any)
	if wasList && nowList {
		if len(wl) == len(nl) {
			for i := range wl {
				diffJSON(fmt.Sprintf("%s[%d]", orRootPath(at), i), wl[i], nl[i], out)
			}
			return
		}
		removed, added := listDelta(wl, nl)
		for _, v := range removed {
			*out = append(*out, orRootPath(at)+": - "+v)
		}
		for _, v := range added {
			*out = append(*out, orRootPath(at)+": + "+v)
		}
		return
	}
	*out = append(*out, orRootPath(at)+": "+canonical(was)+" -> "+canonical(now))
}

func joinKey(at, k string) string {
	switch {
	case !plainKey.MatchString(k):
		return at + "[" + strconv.Quote(k) + "]"
	case at == "":
		return k
	}
	return at + "." + k
}

func unlessEmpty(v any) any {
	if m, isObject := v.(map[string]any); isObject && len(m) == 0 {
		return nil
	}
	return v
}

func orRootPath(at string) string {
	if at == "" {
		return rootPath
	}
	return at
}

func listDelta(was, now []any) ([]string, []string) {
	w := make([]string, len(was))
	for i, v := range was {
		w[i] = canonical(v)
	}
	n := make([]string, len(now))
	for i, v := range now {
		n[i] = canonical(v)
	}
	lcs := make([][]int, len(w)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(n)+1)
	}
	for i, v := range slices.Backward(w) {
		for j := len(n) - 1; j >= 0; j-- {
			if v == n[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var removed, added []string
	i, j := 0, 0
	for i < len(w) && j < len(n) {
		switch {
		case w[i] == n[j]:
			i++
			j++
		case lcs[i+1][j] >= lcs[i][j+1]:
			removed = append(removed, w[i])
			i++
		default:
			added = append(added, n[j])
			j++
		}
	}
	removed = append(removed, w[i:]...)
	added = append(added, n[j:]...)
	return removed, added
}

func policyChanged(name, why string, was, now any) Weakening {
	paths := jsonPaths("", unlessEmpty(was), unlessEmpty(now))
	detail := fmt.Sprintf("its policy changed at %s", plural.Count(len(paths), "path"))
	if len(paths) == 0 {
		detail = "its policy is unchanged"
	}
	if why != "" {
		detail = why + "; " + detail
	}
	return Weakening{Driver: name, Kind: "driver_policy_changed", Detail: detail + "; judge whether the driver may now touch more", Changes: paths}
}
