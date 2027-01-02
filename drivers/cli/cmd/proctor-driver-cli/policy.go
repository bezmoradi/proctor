package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/clipolicy"
	"github.com/bezmoradi/proctor/protocol/duration"
)

const (
	policyRule     = "CLI-01"
	connectionRule = "CLI-02"
	argsRule       = "CLI-03"
	locationRule   = "CLI-04"
	expectRule     = "CLI-05"
	networkRule    = "CLI-06"
	networkNone    = "none"
	maxTimeout     = 10 * time.Minute
	defaultGrace   = 2 * time.Second
	maxGrace       = time.Minute
)

var (
	commandName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
	envName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	targetName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/-]{0,254}$`)
	passedEnv   = []string{"PATH", "HOME", "TMPDIR"}
	loaderEnv   = []string{"LD_", "DYLD_"}
)

const instanceDirRef = "${instance.dir}"

type settings struct {
	Dir      string            `json:"dir"`
	Env      []string          `json:"env"`
	FixedEnv map[string]string `json:"fixed_env"`
	Timeout  string            `json:"timeout"`
	Grace    *string           `json:"grace"`
}

type command struct {
	Name        string   `json:"-"`
	Program     string   `json:"program"`
	Args        []string `json:"args"`
	Kind        string   `json:"kind"`
	Targets     []string `json:"targets"`
	Destructive bool     `json:"destructive"`
	ExtraArgs   int      `json:"extra_args"`
	settings
	StepEnv  []string `json:"step_env"`
	FileArgs *[]int   `json:"file_args"`
	Network  string   `json:"network"`
	Start    bool     `json:"start"`
	Terminal bool     `json:"terminal"`
	RPC      string   `json:"rpc"`
	from     map[string]string
	limit    time.Duration
	grace    time.Duration
}

func (c *command) reported() []string {
	if len(c.Targets) > 0 {
		return c.Targets
	}
	return []string{"command/" + c.Name}
}

func (c *command) place(key string) string {
	if p := c.from[key]; p != "" {
		return p
	}
	return clipolicy.CommandPlace(c.Name, key)
}

func (c *command) timeoutFrom() string {
	if c.inherits(clipolicy.Timeout) {
		return fmt.Sprintf("command %s's timeout, from the cli policy's defaults.timeout", c.Name)
	}
	return fmt.Sprintf("command %s's timeout", c.Name)
}

func (c *command) owner(key string) string {
	if c.inherits(key) {
		return clipolicy.DefaultsKey
	}
	return clipolicy.CommandsKey + "." + c.Name
}

func (c *command) inherits(key string) bool {
	return strings.HasPrefix(c.from[key], clipolicy.DefaultsKey+".")
}

func parsePolicy(raw any) (map[string]*command, error) {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "policy: "+fmt.Sprintf(format, args...))
	}
	expanded, err := clipolicy.Expand(raw)
	var probs clipolicy.Problems
	switch {
	case errors.As(err, &probs):
		for _, m := range probs {
			bad("%s", m)
		}
	case err != nil:
		bad("%v", err)
	}
	pol, _ := raw.(map[string]any)
	list, _ := pol[clipolicy.CommandsKey].(map[string]any)
	if len(list) > clipolicy.MaxCommands {
		bad("commands declares %d commands; at most %d are allowed, so declare the rest under a second driver with official: cli", len(list), clipolicy.MaxCommands)
	}
	if d, isObject := pol[clipolicy.DefaultsKey].(map[string]any); isObject {
		var s settings
		if protocol.Decode(d, &s) == nil {
			for _, m := range s.checkDefaults() {
				bad("defaults: %s", m)
			}
		}
	}
	var started []string
	out := map[string]*command{}
	for _, name := range slices.Sorted(maps.Keys(expanded)) {
		at := "commands." + name
		if !commandName.MatchString(name) {
			bad("%s: the name must match %s", at, commandName.String())
			continue
		}
		own := &command{Name: name}
		if err := protocol.Decode(list[name], own); err != nil {
			bad("%s: %v", at, err)
			continue
		}
		for _, m := range own.check() {
			bad("%s: %s", at, m)
		}
		c := &command{Name: name, from: expanded[name].From}
		if err := protocol.Decode(expanded[name].Fields, c); err != nil {
			if len(msgs) == 0 {
				bad("%s: %v", at, err)
			}
			continue
		}
		for _, m := range c.checkMerged() {
			bad("%s: %s", at, m)
		}
		for _, m := range c.checkStart() {
			started = append(started, "policy: "+at+": "+m)
		}
		out[name] = c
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

func (c *command) checkStart() []string {
	var msgs []string
	if c.RPC != "" && c.RPC != rpcLines {
		msgs = append(msgs, fmt.Sprintf("rpc must be lines, JSON-RPC 2.0 messages one per line, not %s", show(c.RPC)))
	}
	if !c.Start {
		if c.Terminal {
			msgs = append(msgs, "terminal is only for a command a step starts: add start: true, since a step types into the program and reads its screen while it runs")
		}
		if c.RPC != "" {
			msgs = append(msgs, "rpc is only for a command a step starts: add start: true, since a step sends the program messages with cli.rpc and reads what it sends with cli.messages while it runs")
		}
		return msgs
	}
	if c.RPC != "" && c.Terminal {
		msgs = append(msgs, "rpc and terminal can't go together: a program that speaks JSON-RPC reads its messages from a pipe on stdin and writes them to one on stdout, not a terminal; give the command one of them")
	}
	if c.Terminal && !canTerminal {
		msgs = append(msgs, "terminal needs a pseudo-terminal, which the driver opens only on Linux and macOS; run a command with terminal: true there")
	}
	if c.Kind == protocol.KindObserve {
		msgs = append(msgs, "start is only for an act command: a process a step starts runs on after the step, so it changes what later steps see, and a later step checks it (EXE-07)")
	}
	if c.grace > maxStartGrace {
		msgs = append(msgs, fmt.Sprintf("grace %s (%s) is longer than %s, the most a command a step starts may have, since the driver waits for it when the scenario ends and Proctor waits at most 11 s for that close; shorten grace", duration.Format(c.grace), c.place(clipolicy.Grace), duration.Format(maxStartGrace)))
	}
	if !canStop {
		msgs = append(msgs, "start needs process groups, which only Unix systems have, so the driver could not stop what a started command leaves running; run a command with start: true on Linux or macOS")
	}
	return msgs
}

func (c *command) check() []string {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, fmt.Sprintf(format, args...))
	}
	if err := checkProgram(c.Program); err != nil {
		bad("program: %v", err)
	}
	switch c.Kind {
	case protocol.KindAct:
		if len(c.Targets) == 0 {
			bad("targets is required for an act command: name what it changes, such as targets: [users], so a later step can check that state (EXE-07)")
		}
	case protocol.KindObserve:
		if c.Destructive {
			bad("destructive is only for an act command")
		}
	default:
		bad("kind must be act or observe, not %s", show(c.Kind))
	}
	if len(c.Args) > maxArgs {
		bad("args has %d arguments; at most %d are allowed", len(c.Args), maxArgs)
	}
	for i, a := range c.Args {
		if strings.ContainsRune(a, 0) {
			bad("args[%d] contains a NUL character", i)
		}
	}
	if c.ExtraArgs < 0 || c.ExtraArgs > maxExtra {
		bad("extra_args must be 0 to %d", maxExtra)
	}
	if len(c.Args)+c.ExtraArgs > maxArgs {
		bad("args and extra_args allow %d arguments together; at most %d are allowed", len(c.Args)+c.ExtraArgs, maxArgs)
	}
	if len(c.Targets) > maxTargets {
		bad("targets lists %d targets; at most %d are allowed", len(c.Targets), maxTargets)
	}
	seen := map[string]bool{}
	for i, t := range c.Targets {
		switch {
		case !targetName.MatchString(t):
			bad("targets[%d] %q must match %s", i, t, targetName.String())
		case strings.HasPrefix(t, "command/"):
			bad("targets[%d] %q can't start with command/, which the driver reports for an observe command without targets", i, t)
		case seen[t]:
			bad("targets[%d] repeats %q", i, t)
		}
		seen[t] = true
	}
	msgs = append(msgs, c.settings.check(c.StepEnv)...)
	if c.FileArgs != nil {
		total := len(c.Args) + c.ExtraArgs
		posSeen := map[int]bool{}
		for i, n := range *c.FileArgs {
			switch {
			case n < 1 || n > total:
				bad("file_args[%d] is %d; it names an argument by its position, 1 to %d (args, then the step's extra_args)", i, n, total)
			case posSeen[n]:
				bad("file_args[%d] repeats %d", i, n)
			}
			posSeen[n] = true
		}
	}
	if c.Network != "" && c.Network != networkNone {
		bad("network must be none, which runs the command without network, or be left out, which gives it the machine's network; not %s", show(c.Network))
	}
	return msgs
}

func (s *settings) check(stepEnv []string) []string {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, fmt.Sprintf(format, args...))
	}
	if s.Dir != "" {
		if err := checkDir(s.Dir); err != nil {
			bad("dir: %v", err)
		}
	}
	envSeen := map[string]string{}
	for i, e := range s.Env {
		switch {
		case !envName.MatchString(e):
			bad("env[%d] %q isn't a variable name", i, e)
		case slices.Contains(passedEnv, e):
			bad("env[%d] %s is always passed, from Proctor's own environment; leave it out, or give it a fixed value in fixed_env", i, e)
		case envSeen[e] != "":
			bad("env[%d] repeats %s", i, e)
		}
		envSeen[e] = "env"
	}
	for _, e := range slices.Sorted(maps.Keys(s.FixedEnv)) {
		v := s.FixedEnv[e]
		switch {
		case !envName.MatchString(e):
			bad("fixed_env %q isn't a variable name", e)
		case envSeen[e] != "":
			bad("fixed_env.%s is also in %s; give each variable once: env for a value from the binding, fixed_env for a value fixed here, step_env for one a step sets", e, envSeen[e])
		case badText(v):
			bad("fixed_env.%s can't hold a NUL or a control character other than tab, line feed and carriage return", e)
		}
		envSeen[e] = "fixed_env"
	}
	for i, e := range stepEnv {
		switch {
		case !envName.MatchString(e):
			bad("step_env[%d] %q isn't a variable name", i, e)
		case slices.Contains(passedEnv, e) || loaderName(e):
			bad("step_env[%d] %s can't be set by a step: it changes which programs and libraries run or which files they read, so a specification could make the command run code or read files it chose; give it a fixed value in fixed_env instead", i, e)
		case envSeen[e] == "step_env":
			bad("step_env[%d] repeats %s", i, e)
		case envSeen[e] != "":
			bad("step_env[%d] %s is also in %s; give each variable once: env for a value from the binding, fixed_env for a value fixed here, step_env for one a step sets", i, e, envSeen[e])
		}
		envSeen[e] = "step_env"
	}
	if s.Timeout != "" {
		if _, err := parseTimeout(s.Timeout); err != nil {
			bad("%v", err)
		}
	}
	if s.Grace != nil {
		if _, err := parseGrace(*s.Grace); err != nil {
			bad("%v", err)
		}
	}
	return msgs
}

func (s *settings) checkDefaults() []string {
	msgs := s.check(nil)
	if n := len(s.Env) + len(s.FixedEnv); n > maxEnv {
		msgs = append(msgs, fmt.Sprintf("env and fixed_env give %d variables together; at most %d are allowed", n, maxEnv))
	}
	limit, lerr := parseTimeout(s.Timeout)
	if s.Grace != nil && s.Timeout != "" && lerr == nil {
		if g, err := parseGrace(*s.Grace); err == nil && g > limit/2 {
			msgs = append(msgs, fmt.Sprintf("grace %s is more than half of timeout %s; a command must have at least half its timeout before SIGTERM, so shorten grace or raise timeout", duration.Format(g), duration.Format(limit)))
		}
	}
	return msgs
}

func (c *command) checkMerged() []string {
	var msgs []string
	inherited := 0
	for _, e := range c.Env {
		if c.inherits(clipolicy.Env + "." + e) {
			inherited++
		}
	}
	for e := range c.FixedEnv {
		if c.inherits(clipolicy.FixedEnv + "." + e) {
			inherited++
		}
	}
	switch n := len(c.Env) + len(c.FixedEnv) + len(c.StepEnv); {
	case n <= maxEnv || inherited > maxEnv:
	case inherited > 0:
		msgs = append(msgs, fmt.Sprintf("env, fixed_env and step_env give %d variables together, %d of them from defaults; at most %d are allowed", n, inherited, maxEnv))
	default:
		msgs = append(msgs, fmt.Sprintf("env, fixed_env and step_env give %d variables together; at most %d are allowed", n, maxEnv))
	}
	if c.Timeout != "" {
		if d, err := parseTimeout(c.Timeout); err == nil {
			c.limit = d
		}
	}
	c.grace = defaultGrace
	if c.Grace != nil {
		if d, err := parseGrace(*c.Grace); err == nil {
			c.grace = d
			bothDefaults := c.inherits(clipolicy.Grace) && c.inherits(clipolicy.Timeout)
			if c.limit > 0 && d > c.limit/2 && !bothDefaults {
				msgs = append(msgs, fmt.Sprintf("grace %s (%s) is more than half of timeout %s (%s); the command must have at least half its timeout before SIGTERM, so shorten grace or raise timeout", duration.Format(d), c.place(clipolicy.Grace), duration.Format(c.limit), c.place(clipolicy.Timeout)))
			}
		}
	}
	return msgs
}

func parseTimeout(s string) (time.Duration, error) {
	d, err := duration.Parse(s)
	switch {
	case err != nil:
		return 0, fmt.Errorf("timeout: %w", err)
	case d <= 0 || d > maxTimeout:
		return 0, fmt.Errorf("timeout must be above 0 and at most %s", duration.Format(maxTimeout))
	}
	return d, nil
}

func parseGrace(s string) (time.Duration, error) {
	d, err := duration.Parse(s)
	switch {
	case err != nil:
		return 0, fmt.Errorf("grace: %w", err)
	case d < 0 || d > maxGrace:
		return 0, fmt.Errorf("grace must be 0s to %s", duration.Format(maxGrace))
	}
	return d, nil
}

func checkProgram(p string) error {
	switch {
	case p == "":
		return fmt.Errorf("is required: a program on PATH, such as psql, an absolute path, a path from the repository root, such as bin/admin, or a path in the instance's folder, such as ${instance.dir}/bin/app")
	case strings.ContainsFunc(p, unicode.IsControl):
		return fmt.Errorf("can't hold a control character")
	case strings.ContainsAny(p, "\\"):
		return fmt.Errorf("can't hold a backslash")
	case strings.HasPrefix(p, instanceDirRef):
		if sub, ok := strings.CutPrefix(strings.TrimPrefix(p, instanceDirRef), "/"); ok && sub != "" && checkRelative(sub) == nil {
			return nil
		}
		return fmt.Errorf("%q must be %s/ followed by a clean relative path, such as %s/bin/app", p, instanceDirRef, instanceDirRef)
	case strings.Contains(p, instanceDirRef):
		return fmt.Errorf("%q can hold %s only at its start", p, instanceDirRef)
	case strings.HasPrefix(p, "/"):
		if path.Clean(p) != p {
			return fmt.Errorf("%q must be a clean path, with no .., . or repeated /", p)
		}
	case strings.Contains(p, "/"):
		return checkLocal(p)
	case p == "." || p == "..":
		return fmt.Errorf("%q isn't a program; name a program on PATH, an absolute path or a path from the repository root", p)
	}
	return nil
}

func checkDir(dir string) error {
	if rest, ok := strings.CutPrefix(dir, instanceDirRef); ok {
		if rest == "" {
			return nil
		}
		if sub, ok := strings.CutPrefix(rest, "/"); ok && sub != "" && checkRelative(sub) == nil {
			return nil
		}
		return fmt.Errorf("%q must be %s or %s/ followed by a clean relative path, with no .., . or repeated /", dir, instanceDirRef, instanceDirRef)
	}
	if !strings.HasPrefix(dir, "/") {
		if strings.Contains(dir, "${") {
			return fmt.Errorf("%q can hold ${...} only as %s at its start", dir, instanceDirRef)
		}
		return checkLocal(dir)
	}
	switch {
	case strings.ContainsFunc(dir, unicode.IsControl) || strings.ContainsAny(dir, "\\"):
		return fmt.Errorf("%q can't hold a backslash or a control character", dir)
	case strings.Contains(dir, "${"):
		return fmt.Errorf("%q can hold ${...} only as %s at its start", dir, instanceDirRef)
	case path.Clean(dir) != dir:
		return fmt.Errorf("%q must be a clean path, with no .., . or repeated /", dir)
	}
	return nil
}

func checkRelative(p string) error {
	if strings.Contains(p, "${") {
		return fmt.Errorf("%q can't hold ${...}", p)
	}
	return checkLocal(p)
}

func loaderName(name string) bool {
	for _, prefix := range loaderEnv {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func badText(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r'
	})
}

func checkLocal(p string) error {
	switch {
	case strings.ContainsFunc(p, unicode.IsControl) || strings.ContainsAny(p, "\\"):
		return fmt.Errorf("%q can't hold a backslash or a control character", p)
	case strings.HasPrefix(p, "/"):
		return fmt.Errorf("%q must be relative to the repository root", p)
	case path.Clean(p) != p || !filepath.IsLocal(filepath.FromSlash(p)):
		return fmt.Errorf("%q must be a clean path inside the repository, with no .., . or repeated /", p)
	}
	return nil
}

func parseConnection(raw any, secrets protocol.Secrets, commands map[string]*command) (*repository, map[string]string, *wrapper, *containerTarget, error) {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "connection: "+fmt.Sprintf(format, args...))
	}
	var conn struct {
		Repository *struct {
			Root           string   `json:"root"`
			ProtectedRoot  string   `json:"protected_root"`
			ProtectedPaths []string `json:"protected_paths"`
		} `json:"repository"`
		Programs  map[string]string `json:"programs"`
		Values    map[string]string `json:"values"`
		Wrapper   []string          `json:"wrapper"`
		Container map[string]any    `json:"container"`
	}
	if err := protocol.Decode(raw, &conn); err != nil {
		bad("%v; the cli binding has repository, programs, values, wrapper, container and <NAME>_env keys only", err)
		return nil, nil, nil, nil, ruleError(msgs, connectionRule)
	}
	if conn.Repository == nil {
		bad("repository is required: { root, protected_root, protected_paths }, the repository the commands run in and the folders a pull request can't change without review")
		return nil, nil, nil, nil, ruleError(msgs, connectionRule)
	}
	r := conn.Repository
	repo := &repository{root: r.Root, protectedRoot: r.ProtectedRoot}
	switch {
	case !filepath.IsAbs(r.Root) || filepath.Clean(r.Root) != r.Root:
		bad("repository.root %q must be a clean absolute path", r.Root)
	default:
		real, err := filepath.EvalSymlinks(r.Root)
		if err != nil {
			bad("repository.root %s can't be read: %v", r.Root, pathProblem(err))
		}
		repo.real = real
	}
	if err := checkLocal(r.ProtectedRoot); err != nil || r.ProtectedRoot == "" {
		bad("repository.protected_root %q must be a folder relative to the repository root, such as proctor", r.ProtectedRoot)
	}
	for _, name := range slices.Sorted(maps.Keys(conn.Programs)) {
		p := conn.Programs[name]
		if !filepath.IsAbs(p) || filepath.Clean(p) != p {
			bad("programs.%s %q must be a clean absolute path", name, p)
			continue
		}
		if repo.programs == nil {
			repo.programs = map[string]string{}
		}
		repo.programs[name] = p
	}
	for i, e := range r.ProtectedPaths {
		if err := checkLocal(strings.TrimSuffix(e, "/")); err != nil || e == "" || e == "/" {
			bad("repository.protected_paths[%d] %q must be a path relative to the repository root, ending in / for a folder", i, e)
			continue
		}
		repo.protectedPaths = append(repo.protectedPaths, e)
	}
	listed := map[string]bool{}
	for _, c := range commands {
		for _, e := range c.Env {
			listed[e] = true
		}
	}
	env := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(conn.Values)) {
		switch {
		case !listed[name]:
			bad("values.%s gives %s, which no command lists in env; remove it", name, name)
		case strings.ContainsRune(conn.Values[name], 0):
			bad("values.%s contains a NUL character", name)
		default:
			env[name] = conn.Values[name]
		}
	}
	for _, name := range slices.Sorted(maps.Keys(secrets)) {
		_, plain := conn.Values[name]
		switch {
		case !listed[name]:
			bad("%s_env gives %s, which no command lists in env; remove it", name, name)
		case plain:
			bad("%s has both values.%s and %s_env; give it once: values.%s for a value the report shows, %s_env for a secret Proctor scrubs", name, name, name, name, name)
		case strings.ContainsRune(secrets[name], 0):
			bad("the value of %s_env contains a NUL character", name)
		default:
			env[name] = secrets[name]
		}
	}
	for _, name := range slices.Sorted(maps.Keys(listed)) {
		_, plain := conn.Values[name]
		if _, ok := secrets[name]; !ok && !plain {
			bad("%s has no value: a command lists %s in env, so give it in the binding, as values: { %s: <value> } for a value the report shows, such as a path, or %s_env: <VARIABLE> for a secret, the environment variable that holds it, which Proctor scrubs from the report", name, name, name, name)
		}
	}
	var wrap *wrapper
	var target *containerTarget
	switch {
	case conn.Wrapper != nil && conn.Container != nil:
		bad("gives both wrapper and container; give container to run every command in a running container, or wrapper to run every command through a program on this machine, not both")
	case conn.Wrapper != nil:
		w, problems := parseWrapper(conn.Wrapper)
		for _, m := range problems {
			bad("wrapper: %s", m)
		}
		wrap = w
	case conn.Container != nil:
		target = parseContainer(conn.Container, bad)
	}
	if len(msgs) > 0 {
		return nil, nil, nil, nil, ruleError(msgs, connectionRule)
	}
	return repo, env, wrap, target, nil
}

func ruleError(msgs []string, rule string) error {
	return fmt.Errorf("%s (%s)", strings.Join(msgs, "; "), rule)
}

func show(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}
