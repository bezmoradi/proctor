package protdiff

import (
	"bytes"
	"regexp"
	"strings"

	"proctor/internal/gitrepo"
)

var (
	flagToken  = regexp.MustCompile(`(?:^|[\s"'=(\[,])(--[a-z][a-z0-9-]*)`)
	seriesLine = regexp.MustCompile(`(?i)^\s*(?:-\s+)?["']?(PROCTOR_[A-Z0-9_]+|proctor[-_]version|version)["']?\s*[:=]\s*["']?([^"'#]*[^"'#\s])`)
)

func workflowFlags(repo Source, bt, ht map[string]gitrepo.Entry, p string) ([]string, error) {
	was, err := blobOf(repo, bt, p)
	if err != nil {
		return nil, err
	}
	now, err := blobOf(repo, ht, p)
	if err != nil {
		return nil, err
	}
	if !bytes.Contains(was, []byte("proctor")) || now == nil {
		return nil, nil
	}
	var out []string
	before, after := flagCounts(was), flagCounts(now)
	for _, f := range unionKeys(before, after) {
		switch b, h := before[f], after[f]; {
		case h == 0:
			out = append(out, f+" is no longer given")
		case h < b:
			out = append(out, f+" is given in fewer places")
		case b == 0:
			out = append(out, f+" is now given")
		}
	}
	settingsWas, settingsNow := workflowSettings(was), workflowSettings(now)
	for _, name := range unionKeys(settingsWas, settingsNow) {
		if b, h := settingsWas[name], settingsNow[name]; b != h {
			out = append(out, name+" "+orNone(b)+" became "+orNone(h))
		}
	}
	return out, nil
}

func flagCounts(text []byte) map[string]int {
	out := map[string]int{}
	eachLine(text, func(_ int, l []byte) {
		if strings.HasPrefix(strings.TrimSpace(string(l)), "#") {
			return
		}
		for _, m := range flagToken.FindAllSubmatch(l, -1) {
			out[string(m[1])]++
		}
	})
	return out
}

func workflowSettings(text []byte) map[string]string {
	out := map[string]string{}
	eachLine(text, func(_ int, l []byte) {
		m := seriesLine.FindSubmatch(l)
		if m == nil {
			return
		}
		name, value := string(m[1]), string(m[2])
		if had, ok := out[name]; ok && had != value {
			value = had + ", " + value
		}
		out[name] = value
	})
	return out
}
