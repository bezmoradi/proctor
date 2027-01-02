package integrity

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"proctor/internal/model"
)

const (
	maxScriptFiles = 64
	maxScriptFile  = 1 << 20
)

var (
	scriptFeatures = []struct {
		pattern *regexp.Regexp
		feature string
	}{
		{regexp.MustCompile(`\bPROCTOR_SHARED_DIR\b`), "environment.shared_dir"},
		{regexp.MustCompile(`\bPROCTOR_RUN_DIR\b`), "environment.run_dir"},
		{regexp.MustCompile(`\bPROCTOR_CHECKOUT\b`), "environment.checkout"},
		{regexp.MustCompile(`\bproctor-spy\b`), "spy"},
		{regexp.MustCompile(`\bPROCTOR_SPY_FILE\b`), "spy.jsonl"},
		{regexp.MustCompile(`\bproctor-sim["']?[\s,]+["']?(?:http|ws|grpc|oidc|mail|ses|otel)\b`), "sim.modes"},
	}
	scriptName = regexp.MustCompile(`[A-Za-z0-9._/-]+\.(?:sh|bash)\b`)
)

func (r *Report) noteFileUse(feature, where string) {
	if r.fileUses == nil {
		r.fileUses = map[string]string{}
	}
	if _, ok := r.fileUses[feature]; !ok {
		r.fileUses[feature] = where
	}
}

func (r *Report) scanScripts(src Source, c *model.Config) {
	if r.ProtectedRoot == "" {
		return
	}
	var queue []string
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] && len(seen) < maxScriptFiles && strings.HasPrefix(p, r.ProtectedRoot+"/") && checkRelPath(p) == nil {
			seen[p] = true
			queue = append(queue, p)
		}
	}
	var seeds []string
	if e := c.Environment; e != nil {
		seeds = append(seeds, e.Prepare, e.Up, e.Down)
	}
	for _, s := range seeds {
		if s != "" && checkRelPath(s) == nil {
			add(r.ProtectedRoot + "/" + s)
		}
	}
	for i := 0; i < len(queue); i++ {
		p := queue[i]
		data, ok, err := src.ReadFile(p)
		if err != nil || !ok || len(data) > maxScriptFile {
			continue
		}
		for _, sf := range scriptFeatures {
			if m := sf.pattern.Find(data); m != nil {
				r.noteFileUse(sf.feature, fmt.Sprintf("%s (%s)", p, m))
			}
		}
		for _, tok := range scriptName.FindAll(data, -1) {
			name := strings.TrimPrefix(string(tok), "./")
			if strings.HasPrefix(name, "/") {
				name = strings.TrimLeft(name, "/")
			}
			add(path.Join(path.Dir(p), name))
			add(path.Clean(name))
		}
	}
}
