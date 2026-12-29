package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	fixtures    = "proctor/environments/selfcheck"
	fuzzedSuite = "fuzzed"
	fixtureRoot = "project"
	configName  = "proctor/proctor.yaml"
	ruleFile    = "proctor/proofs/rules.yaml"
	specFile    = "proctor/specs/items.yaml"
	deepNesting = 10_000
	longText    = 100_000
	mostChanges = 4
	mostWhere   = 1_000_000_000
	ownShare    = 3
	redraws     = 50
	textChanges = 3
	z3Source    = "internal/commands/z3.go"
)

var nasty = []string{
	"", " ", "~", "null", "true", "0", "-1", "00", "1e309", "-0.0", ".nan", ".inf", "9223372036854775808", "0x7fffffffffffffff", "1_000",
	"${", "${}", "$${run.id}", "${run.id}", "${uuid.a}", "${secret.x}", "${fill(9999999999)}", "${a${b}}", "$.a[", "$.a[*]", "$[99999999999999999999]", "$..", "$",
	"../../x", "/", ".", "a/../b", "\x00", "\u202e", "é", "e\u0301", "\ufeff", "\xff", "1h", "-5s", "0s", "99999999h", "1ns",
	"(?:a*)*$", "(", "[", "a{1000}{1000}", "!!binary x", "!!int x", "&a [*a]", "*a", "<<: *a", "---", "{", "}", "[]", "{}", "\t", "|", "- - -",
}

var (
	proctorInputs = breaking{
		program:  "proctor",
		build:    buildWithStandIns,
		prepare:  prepareProjects,
		kinds:    proctorKinds,
		result:   steadyReport,
		standIns: map[string]func() error{driverName: serveDriver, solverName: serveSolver},
	}
	unsteady = map[string]bool{
		"started_at": true, "finished_at": true, "at": true, "started_ms": true, "start_ms": true, "duration_ms": true, "cpus": true,
	}
	runID         = regexp.MustCompile(`"run_id": "([0-9a-f]+)"`)
	took          = regexp.MustCompile(`[0-9.]+ ?(ms|µs|s)\b`)
	internalError = regexp.MustCompile(`failed internally.*`)
)

func proctorKinds(originals string) (map[string]kind, error) {
	c, err := readCorpus(originals)
	if err != nil {
		return nil, err
	}
	validated, ran := []int{0, 2, 3, 4}, []int{0, 1, 2, 3, 4}
	validate, prove := []string{"validate"}, []string{"prove"}
	anyChange := func(input) bool { return true }
	sameStarts := func(in input) bool { return onlyStarts(c.read(in.file), in.text) }
	validateOwn, runOwn, proveOwn := ownSuite(validate), ownSuite(runCommand), ownSuite(prove)
	return map[string]kind{
		"config":   {unchanged: validateOwn, generate: c.fromFixture(validate, func(f fixture) []string { return []string{f.config} }), exits: validated, safe: sameStarts},
		"manifest": {unchanged: validateOwn, generate: c.fromFixture(validate, func(f fixture) []string { return []string{f.manifest} }), exits: validated, safe: anyChange},
		"spec":     {unchanged: validateOwn, generate: c.fromFixture(validate, func(f fixture) []string { return f.others }), exits: validated, safe: anyChange},
		"run":      {unchanged: runOwn, generate: c.fromSuite(runCommand, specFile), exits: ran, safe: anyChange},
		"proof":    {unchanged: proveOwn, exit: 1, generate: c.fromSuite(prove, ruleFile), exits: ran, safe: anyChange},
		"driver":   {unchanged: runOwn, generate: editsOf(runCommand, driverAnswers, driverEdits, "home"), exits: ran, safe: anyChange, byLine: true},
		"solver":   {unchanged: proveOwn, exit: 1, generate: editsOf(prove, solverAnswers, solverEdits, fuzzedSuite), exits: ran, safe: anyChange, byLine: true},
	}, nil
}

func ownSuite(command []string) input {
	return input{args: proctorArguments(command, configName), folder: fuzzedSuite}
}

func proctorArguments(command []string, config string) []string {
	return slices.Concat(command, []string{"--json", "-c", config})
}

func prepareProjects(ctx context.Context, source, folder string) error {
	if err := os.CopyFS(filepath.Join(folder, fixtureRoot, fixtures), os.DirFS(filepath.Join(source, fixtures))); err != nil {
		return err
	}
	return newRepository(ctx, filepath.Join(folder, fuzzedSuite), fuzzedFiles())
}

func buildWithStandIns(ctx context.Context, source, bin string) error {
	if err := build(ctx, source, "", bin); err != nil {
		return err
	}
	if err := placeSolver(ctx, source, bin); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	solver := filepath.Join(bin, solverName)
	sums := map[string]string{}
	for _, path := range []string{solver, self} {
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sums[path] = fmt.Sprintf("%x", sha256.Sum256(text))
	}
	if err := errors.Join(os.Rename(solver, filepath.Join(bin, realSolver)), copyProgram(self, solver), copyProgram(self, filepath.Join(bin, driverName))); err != nil {
		return err
	}
	pins := filepath.Join(source, z3Source)
	text, err := os.ReadFile(pins)
	if err != nil {
		return err
	}
	pinned := bytes.ReplaceAll(text, []byte(sums[solver]), []byte(sums[self]))
	if bytes.Equal(pinned, text) {
		return fmt.Errorf("%s doesn't pin the solver scripts/place-z3.sh placed", z3Source)
	}
	if err := os.WriteFile(pins, pinned, 0o644); err != nil {
		return err
	}
	return build(ctx, source, "", bin)
}

func steadyReport(out, stderr []byte) (value any, problem string) {
	if said := internalError.Find(slices.Concat(stderr, []byte("\n"), out)); said != nil {
		return nil, string(said)
	}
	if id := runID.FindSubmatch(out); id != nil {
		out = bytes.ReplaceAll(out, id[1], []byte("RUN"))
	}
	in := json.NewDecoder(bytes.NewReader(out))
	in.UseNumber()
	var v any
	err := in.Decode(&v)
	if err == nil {
		if _, err = in.Token(); errors.Is(err, io.EOF) {
			return steadied(v), ""
		}
		err = errors.New("something follows the value")
	}
	return nil, "--json printed what isn't one JSON value: " + err.Error()
}

func steadied(v any) any {
	switch in := v.(type) {
	case map[string]any:
		for name, value := range in {
			if unsteady[name] {
				delete(in, name)
			} else {
				in[name] = steadied(value)
			}
		}
	case []any:
		for i, value := range in {
			in[i] = steadied(value)
		}
	case string:
		return took.ReplaceAllString(in, "TIME")
	}
	return v
}

var runCommand = []string{"run", "--no-progress", "--instances", "1", "--start-timeout", "10s"}

type fixture struct {
	folder, config, manifest string
	others                   []string
}

type corpus struct {
	root     string
	fixtures []fixture
}

func readCorpus(root string) (corpus, error) {
	c := corpus{root: root}
	own := filepath.Join(root, fuzzedSuite, configName)
	configs, err := filepath.Glob(filepath.Join(root, fixtureRoot, fixtures, "*", "proctor.yaml"))
	if err != nil {
		return c, err
	}
	for _, path := range append(configs, own) {
		text, err := os.ReadFile(path)
		if err != nil {
			return c, err
		}
		if starts, ok := startsOf(string(text)); path != own && (!ok || len(starts) > 0) {
			continue
		}
		f := fixture{folder: fixtureRoot, config: relative(root, path), manifest: relative(root, filepath.Join(filepath.Dir(path), "manifest.yaml"))}
		if path == own {
			f.folder = fuzzedSuite
		}
		if _, err := os.Stat(filepath.Join(root, f.manifest)); err != nil {
			continue
		}
		for _, folder := range []string{"", "specs", "proofs"} {
			found, err := filepath.Glob(filepath.Join(filepath.Dir(path), folder, "*.yaml"))
			if err != nil {
				return c, err
			}
			for _, other := range found {
				if other = relative(root, other); other != f.config && other != f.manifest {
					f.others = append(f.others, other)
				}
			}
		}
		if len(f.others) > 0 {
			c.fixtures = append(c.fixtures, f)
		}
	}
	if len(c.fixtures) < 2 {
		return c, fmt.Errorf("%s holds no projects to start from", filepath.Join(root, fixtureRoot, fixtures))
	}
	return c, nil
}

func relative(root, path string) string { return strings.TrimPrefix(path, root+"/") }

func startsOf(config string) (starts []string, ok bool) {
	var top struct {
		Drivers map[string]map[string]any `yaml:"drivers"`
	}
	if yaml.Unmarshal([]byte(config), &top) != nil {
		return nil, false
	}
	for _, driver := range top.Drivers {
		for _, key := range []string{"command", "image"} {
			if value, found := driver[key]; found {
				starts = append(starts, fmt.Sprint(value))
			}
		}
	}
	slices.Sort(starts)
	return starts, true
}

func onlyStarts(before, after string) bool {
	allowed, _ := startsOf(before)
	starts, ok := startsOf(after)
	if !ok {
		var anything yaml.Node
		return yaml.Unmarshal([]byte(after), &anything) != nil || !strings.Contains(after, "command") && !strings.Contains(after, "image")
	}
	for _, s := range starts {
		if !slices.Contains(allowed, s) {
			return false
		}
	}
	return true
}

func (c corpus) fromFixture(command []string, files func(fixture) []string) func(*rand.Rand) input {
	return func(r *rand.Rand) input {
		f := pick(r, c.fixtures)
		if r.IntN(ownShare) == 0 {
			f = c.fixtures[len(c.fixtures)-1]
		}
		file := pick(r, files(f))
		before := c.read(file)
		other := pick(r, c.fixtures)
		in := input{args: proctorArguments(command, relative(f.folder, f.config)), folder: f.folder, file: file, text: before}
		for range redraws {
			text := change(r, before, c.read(pick(r, files(other))))
			if file != f.config || onlyStarts(before, text) {
				in.text = text
				break
			}
		}
		return in
	}
}

func (c corpus) fromSuite(command []string, file string) func(*rand.Rand) input {
	return func(r *rand.Rand) input {
		before := c.read(fuzzedSuite + "/" + file)
		in := ownSuite(command)
		in.file, in.text = fuzzedSuite+"/"+file, change(r, before, before)
		return in
	}
}

func editsOf(command, on, do []string, folder string) func(*rand.Rand) input {
	return func(r *rand.Rand) input {
		var text strings.Builder
		for range 1 + r.IntN(mostChanges) {
			fmt.Fprintln(&text, edit{pick(r, on), pick(r, do), r.IntN(mostWhere), r.IntN(256)})
		}
		in := ownSuite(command)
		in.file, in.text = folder+"/"+editsName, text.String()
		return in
	}
}

func (c corpus) read(file string) string {
	text, err := os.ReadFile(filepath.Join(c.root, file))
	if err != nil {
		panic(err)
	}
	return string(text)
}

func pick[T any](r *rand.Rand, from []T) T { return from[r.IntN(len(from))] }

func change(r *rand.Rand, text, other string) string {
	var tree, donor yaml.Node
	readable := yaml.Unmarshal([]byte(text), &tree) == nil && len(tree.Content) > 0
	if yaml.Unmarshal([]byte(other), &donor) != nil {
		donor = tree
	}
	if readable && r.IntN(4) > 0 {
		for range 1 + r.IntN(mostChanges) {
			changeTree(r, &tree, &donor)
		}
		if changed, err := yaml.Marshal(&tree); err == nil {
			return string(changed)
		}
	}
	for range 1 + r.IntN(textChanges) {
		text = changeText(r, text)
	}
	return text
}

func changeText(r *rand.Rand, text string) string {
	from := r.IntN(len(text) + 1)
	to := min(len(text), from+r.IntN(40))
	lines := strings.SplitAfter(text, "\n")
	n := r.IntN(len(lines))
	switch r.IntN(6) {
	case 0:
		return text[:from] + text[to:]
	case 1:
		return text[:from] + pick(r, nasty) + text[from:]
	case 2:
		return text[:from] + pick(r, nasty) + text[to:]
	case 3:
		return strings.Join(slices.Insert(lines, r.IntN(len(lines)), lines[n]), "")
	case 4:
		return strings.Join(slices.Delete(lines, n, n+1), "")
	}
	return text[:from]
}

func nodesOf(n *yaml.Node) []*yaml.Node {
	found := []*yaml.Node{n}
	for _, child := range n.Content {
		found = append(found, nodesOf(child)...)
	}
	return found
}

func changeTree(r *rand.Rand, tree, donor *yaml.Node) {
	all := nodesOf(tree)
	n := pick(r, all)
	switch r.IntN(8) {
	case 0:
		*n = yaml.Node{Kind: yaml.ScalarNode, Value: pick(r, nasty), Style: pick(r, []yaml.Style{0, yaml.DoubleQuotedStyle})}
	case 1:
		*n = clone(pick(r, nodesOf(donor)))
	case 2:
		if step := entry(n); step > 0 && len(n.Content) >= step {
			at := step * r.IntN(len(n.Content)/step)
			n.Content = slices.Delete(n.Content, at, at+step)
		}
	case 3:
		if step := entry(n); step > 0 && len(n.Content) >= step {
			at := step * r.IntN(len(n.Content)/step)
			var again []*yaml.Node
			for _, child := range n.Content[at : at+step] {
				same := clone(child)
				again = append(again, &same)
			}
			n.Content = append(n.Content, again...)
		}
	case 4:
		inner := clone(n)
		*n = yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{&inner}}
	case 5:
		inner := clone(n)
		*n = yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{{Kind: yaml.ScalarNode, Value: pick(r, nasty)}, &inner}}
	case 6:
		if n.Kind == yaml.ScalarNode {
			n.Value += pick(r, nasty)
		}
	case 7:
		if r.IntN(10) == 0 {
			*n = yaml.Node{Kind: yaml.ScalarNode, Value: strings.Repeat("a", longText)}
		} else if r.IntN(10) == 0 {
			deep := yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
			for range r.IntN(deepNesting) {
				inner := deep
				deep = yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle, Content: []*yaml.Node{&inner}}
			}
			*n = deep
		}
	}
}

func entry(n *yaml.Node) int {
	switch n.Kind {
	case yaml.SequenceNode:
		return 1
	case yaml.MappingNode:
		return 2
	}
	return 0
}

func clone(n *yaml.Node) yaml.Node {
	if n.Kind == yaml.DocumentNode && len(n.Content) == 1 {
		return clone(n.Content[0])
	}
	same := *n
	same.Content = nil
	for _, child := range n.Content {
		inner := clone(child)
		same.Content = append(same.Content, &inner)
	}
	return same
}

func fuzzedFiles() map[string]string {
	return map[string]string{
		"go.mod":              "module example.invalid/fuzzed\n\ngo 1.24\n",
		"proctor/env/up.sh":   "#!/bin/sh\nset -eu\nprintf 'environment: local\\n' >\"$PROCTOR_INSTANCE_DIR/binding.yaml\"\n",
		"proctor/env/down.sh": "#!/bin/sh\nexit 0\n",
		configName: `project: fuzzed
manifest: manifest.yaml
time_limits: { max_window: 2s, max_call: 1s }
drivers:
  store:
    command: [` + driverName + `]
    operations: { put: act, get: observe, watch: observe, seen: observe }
    policy: { area: items }
environment: { up: env/up.sh, down: env/down.sh }
`,
		"proctor/drivers/store/README": "The program is on PATH.\n",
		"proctor/manifest.yaml":        "specifications:\n  - { id: items, path: specs/items.yaml }\nproofs:\n  - { id: rules, path: proofs/rules.yaml }\n",
		specFile: `scenarios:
  - id: ITEM-1
    name: an item that was put can be read
    steps:
      - id: before
        do: store.get
        with: { key: "a-${run.id}" }
        expect: { equal: { $.found: false, $.value: null } }
      - id: put
        do: store.put
        with: { key: "a-${run.id}", value: "one ${run.id}" }
        expect: { equal: { $.stored: true } }
      - id: after
        do: store.get
        with: { key: "a-${run.id}" }
        expect:
          equal: { $.found: true, $.value: "one ${run.id}" }
          matches: { $.value: "^one [0-9a-f]+-ITEM-1$" }
        eventually: { within: 1s, every: 100ms }
        save: { value: $.value }
      - id: again
        do: store.get
        with: { key: "a-${run.id}" }
        expect: { equal: { $.found: true, $.value: "${value}" } }
        consistently: { for: 300ms, every: 100ms }
  - id: ITEM-2
    name: a watcher sees what is put
    steps:
      - id: watch
        do: store.watch
        as: watcher
        with: { key: "b-${run.id}" }
        expect: { equal: { $.open: true } }
      - id: put
        do: store.put
        with: { key: "b-${run.id}", value: "two ${run.id}" }
        expect: { equal: { $.stored: true } }
      - id: seen
        do: store.seen
        on: watcher
        with: { key: "b-${run.id}" }
        expect:
          any: { $.events: { value: "two ${run.id}" } }
        eventually: { within: 1s, every: 100ms }
      - id: read
        do: store.get
        with: { key: "b-${run.id}" }
        expect: { equal: { $.found: true, $.value: "two ${run.id}" } }
`,
		ruleFile: `proofs:
  - { id: SUM-1, name: a sum stays in its range, function: calc.Sum, requires: ["a >= 0", "a <= 1000", "b >= 0", "b <= 1000"], ensures: ["result >= a", "result == a + b"], refuses: ["a == 1 && b == 2 && result == 4"] }
  - { id: MOST-1, name: the largest item is no smaller than any, function: calc.Most, requires: ["len(items) <= 3"], ensures: ["every(i, 0, len(items), items[i] <= result)"], refuses: ["len(items) == 2 && items[0] == 1 && items[1] == 2 && result == 7"] }
  - { id: BAD-1, name: a wrong rule, function: calc.Sum, requires: ["a >= 0", "b >= 0", "a < 9", "b < 9"], ensures: ["result < 12"] }
`,
		"calc/calc.go": `package calc

func Sum(a, b int) int { return a + b }

func Most(items []int) int {
	most := 0
	for i, item := range items {
		if i == 0 || item > most {
			most = item
		}
	}
	return most
}
`,
	}
}
