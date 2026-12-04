package integrity

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"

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
		{regexp.MustCompile(`PROCTOR_KIT_DIR|proctor-env\.sh`), "environment.kit"},
		{regexp.MustCompile(`\bPROCTOR_SHARED_DIR\b`), "environment.shared_dir"},
		{regexp.MustCompile(`\bPROCTOR_CHECKOUT\b`), "environment.checkout"},
		{regexp.MustCompile(`\bproctor_cassandra_reader\b`), "environment.kit_cassandra_reader"},
		{regexp.MustCompile(`\bproctor_compose_logs\b`), "environment.kit_compose_logs"},
		{regexp.MustCompile(`\bproctor_compose_run_logged\b`), "environment.kit_compose_run_logged"},
		{regexp.MustCompile(`\bproctor_extra_hosts\b`), "environment.kit_extra_hosts"},
		{regexp.MustCompile(`\bproctor_fake_subnet\b`), "environment.kit_fake_subnet"},
		{regexp.MustCompile(`\bproctor_kafka_up\b`), "environment.kit_kafka"},
		{regexp.MustCompile(`\bproctor_mongo_reader\b`), "environment.kit_mongo_reader"},
		{regexp.MustCompile(`\bproctor_mysql_reader\b`), "environment.kit_mysql_reader"},
		{regexp.MustCompile(`\bproctor_need\b`), "environment.kit_need"},
		{regexp.MustCompile(`\bproctor_pg_reader\b`), "environment.kit_pg_reader"},
		{regexp.MustCompile(`\bproctor_redis_up\b`), "environment.kit_redis_password"},
		{regexp.MustCompile(`\bproctor_wait_cmd\b`), "environment.kit_wait_cmd"},
		{regexp.MustCompile(`\bproctor_wait_file\b`), "environment.kit_wait_file"},
		{regexp.MustCompile(`\bproctor_wait_log\b`), "environment.kit_wait_log"},
		{regexp.MustCompile(`\bproctor-spy\b`), "spy"},
		{regexp.MustCompile(`\bproctor-sim-grpc\b`), "sim_grpc"},
		{regexp.MustCompile(`\bproctor-sim-mail\b`), "sim_mail"},
		{regexp.MustCompile(`\bproctor-sim-oidc\b`), "sim_oidc"},
		{regexp.MustCompile(`\bproctor-sim-ws\b`), "sim_ws"},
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
	if m := c.Mutation; m != nil {
		seeds = append(seeds, m.Up, m.Down)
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

var simHTTPKeys = []struct {
	at      []string
	feature string
}{
	{[]string{"cors"}, "sim_http.cors"},
	{[]string{"headers"}, "sim_http.headers"},
	{[]string{"intercept"}, "sim_http.intercept"},
	{[]string{"redact", "form"}, "sim_http.form"},
	{[]string{"routes", "*", "match", "anthropic"}, "sim_http.anthropic"},
	{[]string{"routes", "*", "respond", "anthropic"}, "sim_http.anthropic"},
	{[]string{"routes", "*", "match", "openai"}, "sim_http.openai"},
	{[]string{"routes", "*", "respond", "openai"}, "sim_http.openai"},
	{[]string{"routes", "*", "match", "body_paths"}, "sim_http.body_paths"},
	{[]string{"routes", "*", "match", "form"}, "sim_http.form"},
	{[]string{"routes", "*", "match", "host"}, "sim_http.match_host"},
}

func (r *Report) scanRouteFile(full string, data []byte) {
	var doc any
	if yaml.Unmarshal(data, &doc) != nil {
		return
	}
	for _, k := range simHTTPKeys {
		if hasKey(doc, k.at) {
			r.noteFileUse(k.feature, full+" ("+strings.Join(k.at, ".")+")")
		}
	}
	text := string(data)
	if strings.Contains(text, "{{body.") {
		r.noteFileUse("sim_http.body_echo", full+" ({{body.)")
	}
	if strings.Contains(text, `{{"{{"}}`) {
		r.noteFileUse("sim_http.braces", full+` ({{"{{"}})`)
	}
}

func hasKey(v any, at []string) bool {
	if len(at) == 0 {
		return true
	}
	switch x := v.(type) {
	case map[string]any:
		next, ok := x[at[0]]
		return ok && hasKey(next, at[1:])
	case []any:
		if at[0] != "*" {
			return false
		}
		for _, e := range x {
			if hasKey(e, at[1:]) {
				return true
			}
		}
	}
	return false
}
