package compose

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	maxTimeout      = 10 * time.Minute
	defaultGrace    = 2 * time.Second
	maxGrace        = time.Minute
	defaultLogLevel = "INFO"
	maxStartGrace   = 5 * time.Second
	maxOutputs      = 16
)

var (
	jobName     = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	serviceName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$`)
	projectName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	envName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	targetName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/-]{0,254}$`)
	levelName   = regexp.MustCompile(`^[A-Za-z]{1,16}$`)
	digest      = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	hostVars    = []string{"PATH", "HOME", "TMPDIR"}
	hostPrefix  = []string{"DOCKER_", "COMPOSE_", "BUILDKIT_", "LD_", "DYLD_"}
)

type job struct {
	Name        string   `json:"-"`
	Service     string   `json:"service"`
	Args        []string `json:"args"`
	Kind        string   `json:"kind"`
	Targets     []string `json:"targets"`
	Destructive bool     `json:"destructive"`
	ExtraArgs   int      `json:"extra_args"`
	Timeout     string   `json:"timeout"`
	Grace       *string  `json:"grace"`
	LogLevel    string   `json:"log_level"`
	Start       bool     `json:"start"`
	Outputs     []string `json:"outputs"`
	limit       time.Duration
	grace       time.Duration
}

type connection struct {
	project string
	files   []string
	dir     string
	env     map[string]string
	images  map[string]string
	appLog  string
	outputs string
}

func parsePolicy(raw any) (map[string]*job, error) {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "policy: "+fmt.Sprintf(format, args...))
	}
	pol, isObject := raw.(map[string]any)
	switch {
	case raw == nil:
		bad("is required: the compose driver runs only the jobs its policy declares, as jobs: { <name>: { service, kind: act, targets } }")
		return nil, ruleError(msgs, policyRule)
	case !isObject:
		bad("must be an object with jobs, not %s", show(raw))
		return nil, ruleError(msgs, policyRule)
	}
	for _, k := range sortedKeys(pol) {
		if k != "jobs" {
			bad("unknown key %q; the compose driver's policy has only jobs", k)
		}
	}
	list, isMap := pol["jobs"].(map[string]any)
	switch {
	case !isMap:
		bad("jobs must be an object of named jobs, not %s", show(pol["jobs"]))
	case len(list) == 0:
		bad("jobs is empty; declare at least one job")
	case len(list) > maxJobs:
		bad("jobs declares %d jobs; at most %d are allowed", len(list), maxJobs)
	}
	var started []string
	out := map[string]*job{}
	for _, name := range sortedKeys(list) {
		at := "jobs." + name
		if !jobName.MatchString(name) {
			bad("%s: the name must match %s", at, jobName.String())
			continue
		}
		j := &job{Name: name}
		if err := protocol.Decode(list[name], j); err != nil {
			bad("%s: %v", at, err)
			continue
		}
		for _, m := range j.check() {
			bad("%s: %s", at, m)
		}
		for _, m := range j.checkStart() {
			started = append(started, fmt.Sprintf("policy: %s: %s", at, m))
		}
		out[name] = j
	}
	switch {
	case len(msgs) > 0 && len(started) > 0:
		return nil, fmt.Errorf("%v; %v", ruleError(msgs, policyRule), ruleError(started, processRule))
	case len(msgs) > 0:
		return nil, ruleError(msgs, policyRule)
	case len(started) > 0:
		return nil, ruleError(started, processRule)
	}
	return out, nil
}

func (j *job) checkStart() []string {
	if !j.Start || j.grace <= maxStartGrace {
		return nil
	}
	return []string{fmt.Sprintf("grace %s is longer than %s, the most a job a step starts may have, since the driver waits for it when the scenario ends and Proctor waits at most 11 s for that close", j.grace, maxStartGrace)}
}

func (j *job) check() []string {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, fmt.Sprintf(format, args...))
	}
	if !serviceName.MatchString(j.Service) {
		bad("service %s must be the name of a service in the environment's Compose files, matching %s", show(j.Service), serviceName.String())
	}
	switch j.Kind {
	case protocol.KindAct:
		if len(j.Targets) == 0 {
			bad("targets is required: name what the job changes, such as targets: [invoices], so a later step can check that state (EXE-07)")
		}
	case protocol.KindObserve:
		bad("kind must be act: a job runs the tested image, so what it reports about the application is no check of it; read what the job changed with another driver, such as a database read")
	default:
		bad("kind must be act, not %s", show(j.Kind))
	}
	if len(j.Args) > maxArgs {
		bad("args has %d arguments; at most %d are allowed", len(j.Args), maxArgs)
	}
	for i, a := range j.Args {
		switch {
		case badText(a):
			bad("args[%d] can't hold a NUL or a control character other than tab, line feed and carriage return", i)
		case refs.Has(a):
			bad("args[%d] can't hold ${...}: the policy's args are fixed; a step passes its own after them, up to extra_args", i)
		}
	}
	if j.ExtraArgs < 0 || j.ExtraArgs > maxExtra {
		bad("extra_args must be 0 to %d", maxExtra)
	}
	if len(j.Args)+j.ExtraArgs > maxArgs {
		bad("args and extra_args allow %d arguments together; at most %d are allowed", len(j.Args)+j.ExtraArgs, maxArgs)
	}
	if len(j.Targets) > maxTargets {
		bad("targets lists %d targets; at most %d are allowed", len(j.Targets), maxTargets)
	}
	seen := map[string]bool{}
	for i, t := range j.Targets {
		switch {
		case !targetName.MatchString(t):
			bad("targets[%d] %q must match %s", i, t, targetName.String())
		case seen[t]:
			bad("targets[%d] repeats %q", i, t)
		}
		seen[t] = true
	}
	if j.Timeout != "" {
		d, err := duration.Parse(j.Timeout)
		switch {
		case err != nil:
			bad("timeout %q isn't a duration with a unit (ms, s, m or h), such as 30s", j.Timeout)
		case d <= 0 || d > maxTimeout:
			bad("timeout must be above 0 and at most %s", maxTimeout)
		default:
			j.limit = d
		}
	}
	j.grace = defaultGrace
	if j.Grace != nil {
		d, err := duration.Parse(*j.Grace)
		switch {
		case err != nil:
			bad("grace %q isn't a duration with a unit (ms, s, m or h), such as 5s", *j.Grace)
		case d < 0 || d > maxGrace:
			bad("grace must be 0s to %s", maxGrace)
		case j.limit > 0 && d > j.limit/2:
			bad("grace %s is more than half of timeout %s; the job must have at least half its timeout before its stop signal, so shorten grace or raise timeout", d, j.limit)
		default:
			j.grace = d
		}
	}
	if j.LogLevel == "" {
		j.LogLevel = defaultLogLevel
	} else if !levelName.MatchString(j.LogLevel) {
		bad("log_level %s must be letters, such as INFO or ERROR", show(j.LogLevel))
	}
	if len(j.Outputs) > maxOutputs {
		bad("outputs lists %d paths; at most %d are allowed", len(j.Outputs), maxOutputs)
	}
	for i, p := range j.Outputs {
		if err := cleanAbs(p); err != nil {
			bad("outputs[%d]: %v, a file or folder in the job's container", i, err)
			continue
		}
		if p == "/" {
			bad("outputs[%d] is /, the whole container; name the file or folder the job writes, such as /out", i)
			continue
		}
		for _, q := range j.Outputs[:i] {
			if p == q || strings.HasPrefix(p, q+"/") || strings.HasPrefix(q, p+"/") {
				bad("outputs[%d] %s is %s or inside it, or holds it; list each file or folder once", i, p, q)
				break
			}
		}
	}
	return msgs
}

func parseConnection(raw any, secrets protocol.Secrets, jobs map[string]*job) (*connection, error) {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "connection: "+fmt.Sprintf(format, args...))
	}
	var in struct {
		Project          string            `json:"project"`
		Files            []string          `json:"files"`
		ProjectDirectory string            `json:"project_directory"`
		Values           map[string]string `json:"values"`
		Images           map[string]string `json:"images"`
		AppLog           string            `json:"app_log"`
		OutputsDir       string            `json:"outputs_dir"`
	}
	if err := protocol.Decode(raw, &in); err != nil {
		bad("%v; the compose binding has project, files, project_directory, values, <NAME>_env and outputs_dir keys only", err)
		return nil, ruleError(msgs, connectionRule)
	}
	c := &connection{project: in.Project, dir: in.ProjectDirectory, env: map[string]string{}, images: map[string]string{}, appLog: in.AppLog, outputs: in.OutputsDir}
	if !projectName.MatchString(in.Project) {
		bad("project %s must be the name of the instance's Compose project, lower-case letters, digits, _ and -, such as $PROCTOR_INSTANCE_NAME in the environment's up script", show(in.Project))
	}
	if len(in.Files) == 0 {
		bad("files is required: the Compose files the environment's up script started the project with, as absolute paths")
	}
	seen := map[string]bool{}
	for i, f := range in.Files {
		if err := regularFile(f); err != nil {
			bad("files[%d]: %v", i, err)
			continue
		}
		if seen[f] {
			bad("files[%d] repeats %s", i, f)
		}
		seen[f] = true
		c.files = append(c.files, f)
	}
	switch {
	case c.dir == "" && len(c.files) > 0:
		c.dir = filepath.Dir(c.files[0])
	case c.dir != "":
		if err := cleanAbs(c.dir); err != nil {
			bad("project_directory: %v", err)
		} else if fi, err := os.Stat(c.dir); err != nil || !fi.IsDir() {
			bad("project_directory %s isn't a folder; give the folder the Compose files' relative paths start from", c.dir)
		}
	}
	for _, name := range sortedKeys(in.Values) {
		if m := checkVariable(name); m != "" {
			bad("values.%s: %s", name, m)
			continue
		}
		if strings.ContainsRune(in.Values[name], 0) {
			bad("values.%s contains a NUL character", name)
			continue
		}
		c.env[name] = in.Values[name]
	}
	for _, name := range sortedKeys(secrets) {
		_, plain := in.Values[name]
		switch m := checkVariable(name); {
		case m != "":
			bad("%s_env: %s", name, m)
		case plain:
			bad("%s has both values.%s and %s_env; give it once: values.%s for a value the report shows, %s_env for a secret Proctor scrubs", name, name, name, name, name)
		case strings.ContainsRune(secrets[name], 0):
			bad("the value of %s_env contains a NUL character", name)
		default:
			c.env[name] = secrets[name]
		}
	}
	for _, svc := range sortedKeys(in.Images) {
		if !digest.MatchString(in.Images[svc]) {
			bad("images.%s must be sha256: and 64 lower-case hex digits, the image ID", svc)
			continue
		}
		c.images[svc] = in.Images[svc]
	}
	if c.appLog != "" {
		if err := cleanAbs(c.appLog); err != nil {
			bad("app_log: %v", err)
		}
	}
	var want []string
	for _, name := range sortedKeys(jobs) {
		if len(jobs[name].Outputs) > 0 {
			want = append(want, name)
		}
	}
	switch {
	case c.outputs != "":
		if err := outputsFolder(c.outputs); err != nil {
			bad("outputs_dir: %v", err)
		}
	case len(want) > 0:
		bad("outputs_dir is required: jobs %s list outputs, which the driver copies into a folder of this instance that the binding names, such as one under $PROCTOR_INSTANCE_DIR", strings.Join(want, ", "))
	}
	if len(msgs) > 0 {
		return nil, ruleError(msgs, connectionRule)
	}
	return c, nil
}

func outputsFolder(p string) error {
	if err := cleanAbs(p); err != nil {
		return err
	}
	fi, err := os.Lstat(p)
	switch {
	case err != nil:
		return fmt.Errorf("%s isn't a folder: %v", p, err)
	case fi.Mode()&fs.ModeSymlink != 0:
		return fmt.Errorf("%s is a symbolic link; give the folder it points to", p)
	case !fi.IsDir():
		return fmt.Errorf("%s isn't a folder", p)
	}
	return nil
}

func checkVariable(name string) string {
	switch {
	case !envName.MatchString(name):
		return "isn't a variable name"
	case slices.Contains(hostVars, name):
		return "is set by the driver, which runs docker with its own PATH, HOME and TMPDIR"
	}
	for _, p := range hostPrefix {
		if strings.HasPrefix(name, p) {
			return fmt.Sprintf("a %s variable would change how docker or Compose runs on the host, not what the files say; Compose reads only the files and the variables they interpolate", p)
		}
	}
	return ""
}

func cleanAbs(p string) error {
	switch {
	case !filepath.IsAbs(p):
		return fmt.Errorf("%q must be an absolute path", p)
	case filepath.Clean(p) != p:
		return fmt.Errorf("%q must be a clean path, with no .., . or repeated /", p)
	case strings.ContainsFunc(p, unicode.IsControl):
		return fmt.Errorf("%q can't hold a control character", p)
	}
	return nil
}

func regularFile(p string) error {
	if err := cleanAbs(p); err != nil {
		return err
	}
	fi, err := os.Lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s doesn't exist; give the path of a file that is there", p)
	case err != nil:
		return err
	case fi.Mode()&fs.ModeSymlink != 0:
		return fmt.Errorf("%s is a symbolic link; give the file it points to", p)
	case !fi.Mode().IsRegular():
		return fmt.Errorf("%s isn't a regular file; give the path of the file itself", p)
	}
	return nil
}

func ruleError(msgs []string, rule string) error {
	return fmt.Errorf("%s (%s)", strings.Join(msgs, "; "), rule)
}

func badText(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r'
	})
}

func show(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}
