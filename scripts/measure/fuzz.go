package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	hangLimit      = 60 * time.Second
	shrinkLimit    = 10 * time.Second
	shrinkTime     = 2 * time.Minute
	manyProcessors = 8
	z3Source       = "internal/commands/z3.go"
)

var (
	panicText = regexp.MustCompile(`(?m)^panic: .*|^fatal error: .*|panic: runtime error.*|failed internally.*|goroutine [0-9]+ \[.*`)
	noise     = regexp.MustCompile(`0x[0-9a-f]+|[0-9]+`)
	unsteady  = map[string]bool{
		"started_at": true, "finished_at": true, "at": true, "started_ms": true, "start_ms": true, "duration_ms": true, "cpus": true,
	}
	runID = regexp.MustCompile(`"run_id": "([0-9a-f]+)"`)
	took  = regexp.MustCompile(`[0-9.]+ ?(ms|µs|s)\b`)
)

type finding struct {
	class, says string
}

type outcome struct {
	ended    ended
	out, err []byte
}

type seen struct {
	times int
	first string
}

type fuzzer struct {
	keep, bin, real string
	corpus          corpus
	goSettings      []string

	mu       sync.Mutex
	next     uint64
	left     int
	until    time.Time
	exits    map[string]map[string]int
	findings map[string]*seen
}

type lane struct {
	*fuzzer
	folder string
	limit  time.Duration
}

func fuzz(ctx context.Context, args []string) (int, error) {
	chosen, seed, count, during, lanes, keep := "", uint64(1), 0, time.Duration(0), max(1, runtime.NumCPU()/2), ""
	args, err := parse("fuzz", args, func(f *flag.FlagSet) {
		f.StringVar(&chosen, "kind", chosen, "")
		f.Uint64Var(&seed, "seed", seed, "")
		f.IntVar(&count, "count", count, "")
		f.DurationVar(&during, "for", during, "")
		f.IntVar(&lanes, "lanes", lanes, "")
		f.StringVar(&keep, "keep", keep, "")
	})
	if err != nil {
		return 0, err
	}
	wanted := slices.Sorted(maps.Keys(kinds))
	if chosen != "" {
		wanted = strings.Split(chosen, ",")
	}
	for _, name := range wanted {
		if _, ok := kinds[name]; !ok {
			return 0, fmt.Errorf("-kind %s: the kinds are %s", name, strings.Join(slices.Sorted(maps.Keys(kinds)), ", "))
		}
	}
	if keep == "" || len(args) > 0 || lanes < 1 || (count > 0) == (during > 0) {
		return 0, errUsage
	}
	if err := changedSince(ctx); err != nil {
		return 0, err
	}
	if keep, err = newFolder(keep); err != nil {
		return 0, err
	}
	tmp, remove, err := temporary()
	if err != nil {
		return 0, err
	}
	defer remove()
	f := &fuzzer{keep: keep, bin: filepath.Join(tmp, "bin"), next: seed, exits: map[string]map[string]int{}, findings: map[string]*seen{}}
	source := filepath.Join(tmp, "src")
	if err := f.build(ctx, source); err != nil {
		return 0, err
	}
	var all []*lane
	for n := range lanes {
		l := &lane{fuzzer: f, folder: filepath.Join(tmp, "lane-"+strconv.Itoa(n)), limit: hangLimit}
		if err := l.prepare(ctx, source); err != nil {
			return 0, err
		}
		all = append(all, l)
	}
	if f.corpus, err = readCorpus(all[0].folder); err != nil {
		return 0, err
	}
	for _, name := range wanted {
		if err := all[0].checkUnchanged(ctx, name); err != nil {
			return 0, err
		}
	}
	originals := filepath.Join(tmp, "originals")
	for _, folder := range []string{fixtureRoot, fuzzedSuite} {
		if err := os.CopyFS(filepath.Join(originals, folder), os.DirFS(filepath.Join(all[0].folder, folder))); err != nil {
			return 0, err
		}
	}
	f.corpus.root = originals
	f.left, f.until = count, time.Now().Add(during)
	caught := make(chan error, lanes)
	var wg sync.WaitGroup
	for _, l := range all {
		wg.Go(func() {
			for ctx.Err() == nil {
				seed, ok := f.take(during > 0)
				if !ok {
					return
				}
				if err := l.try(ctx, wanted[seed%uint64(len(wanted))], seed); err != nil {
					caught <- err
					return
				}
			}
		})
	}
	wg.Wait()
	close(caught)
	for err := range caught {
		if !errors.Is(err, context.Canceled) {
			return 0, err
		}
	}
	return f.report(seed), nil
}

func (f *fuzzer) take(timed bool) (uint64, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if timed && time.Now().After(f.until) || !timed && f.left == 0 {
		return 0, false
	}
	f.left--
	f.next++
	return f.next - 1, true
}

func (f *fuzzer) build(ctx context.Context, source string) error {
	if err := copyOf(ctx, "HEAD", source); err != nil {
		return err
	}
	if err := buildCopy(ctx, source, f.bin, ""); err != nil {
		return err
	}
	if _, err := output(ctx, source, "sh", "scripts/place-z3.sh", f.bin); err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	solver := filepath.Join(f.bin, solverName)
	sums := map[string]string{}
	for _, path := range []string{solver, self} {
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sums[path] = fmt.Sprintf("%x", sha256.Sum256(text))
	}
	if err := errors.Join(os.Rename(solver, filepath.Join(f.bin, realSolver)), copyProgram(self, solver), copyProgram(self, filepath.Join(f.bin, driverName))); err != nil {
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
	if err := buildCopy(ctx, source, f.bin, ""); err != nil {
		return err
	}
	for _, name := range []string{"GOCACHE", "GOMODCACHE", "GOENV"} {
		value, err := output(ctx, source, "go", "env", name)
		if err != nil {
			return err
		}
		f.goSettings = append(f.goSettings, name+"="+value)
	}
	program, err := exec.LookPath("go")
	f.real = filepath.Dir(program)
	return err
}

func (l *lane) prepare(ctx context.Context, source string) error {
	if err := os.CopyFS(filepath.Join(l.folder, fixtureRoot, fixtures), os.DirFS(filepath.Join(source, fixtures))); err != nil {
		return err
	}
	if err := newRepository(ctx, filepath.Join(l.folder, fuzzedSuite), fuzzedFiles()); err != nil {
		return err
	}
	return errors.Join(os.Mkdir(filepath.Join(l.folder, "home"), 0o755), os.Mkdir(filepath.Join(l.folder, "tmp"), 0o755))
}

func (l *lane) checkUnchanged(ctx context.Context, name string) error {
	in := input{kind: name, folder: fuzzedSuite, config: configName, file: "home/unused"}
	found, run, err := l.compared(ctx, in)
	if err != nil {
		return err
	}
	expected := 0
	if kinds[name].command[0] == "prove" {
		expected = 1
	}
	if found != nil || run.ended.code != expected {
		return fmt.Errorf("the unchanged input of %s ended with %s, not exit %d, so nothing can be learned from changing it (%+v):\n%s%s", name, run.ended, expected, found, tail(run.out), tail(run.err))
	}
	return nil
}

func (l *lane) try(ctx context.Context, name string, seed uint64) error {
	in := kinds[name].generate(rand.New(rand.NewPCG(seed, 0)), l.corpus)
	in.kind = name
	found, run, err := l.compared(ctx, in)
	if err != nil {
		return err
	}
	l.mu.Lock()
	if l.exits[name] == nil {
		l.exits[name] = map[string]int{}
	}
	l.exits[name][run.ended.String()]++
	known := false
	if found != nil {
		key := found.class + ": " + noise.ReplaceAllString(found.says, "N")
		if known = l.findings[key] != nil; !known {
			l.findings[key] = &seen{first: fmt.Sprintf("-kind %s -seed %d", name, seed)}
		}
		l.findings[key].times++
	}
	l.mu.Unlock()
	if found == nil || known {
		return nil
	}
	again, _, err := l.compared(ctx, in)
	if err != nil {
		return err
	}
	folder := filepath.Join(l.keep, fmt.Sprintf("%s-%d", name, seed))
	small := in
	if again != nil && again.class == found.class {
		if small, err = l.shrink(ctx, in, found.class); err != nil {
			return err
		}
		if same, _, err := l.compared(ctx, small); err != nil {
			return err
		} else if same == nil || same.class != found.class {
			small = in
		}
	}
	return l.save(ctx, folder, in, small, seed, *found, again != nil)
}

func (l *lane) compared(ctx context.Context, in input) (*finding, outcome, error) {
	found, many, err := l.judge(ctx, in, manyProcessors)
	if found != nil || err != nil {
		return found, many, err
	}
	found, one, err := l.judge(ctx, in, 1)
	if found != nil || err != nil {
		return found, one, err
	}
	if many.ended.code != one.ended.code {
		return &finding{"differs", fmt.Sprintf("%s with 1 processor, %s with %d", one.ended, many.ended, manyProcessors)}, many, nil
	}
	a, _ := steady(one.out)
	b, _ := steady(many.out)
	if where, same := difference("$", a, b); !same {
		return &finding{"differs", fmt.Sprintf("the result with 1 and with %d processors differs at %s", manyProcessors, where)}, many, nil
	}
	return nil, many, nil
}

func (l *lane) judge(ctx context.Context, in input, processors int) (*finding, outcome, error) {
	path := filepath.Join(l.folder, in.file)
	before, readErr := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(in.text), 0o644); err != nil {
		return nil, outcome{}, err
	}
	run, err := l.start(ctx, in, processors)
	if readErr == nil {
		err = errors.Join(err, os.WriteFile(path, before, 0o644))
	} else {
		err = errors.Join(err, os.Remove(path))
	}
	if err != nil {
		return nil, run, err
	}
	said := panicText.Find(slices.Concat(run.err, []byte("\n"), run.out))
	switch _, readable := steady(run.out); {
	case run.ended.overLimit:
		return &finding{"hang", fmt.Sprintf("no end after %s", l.limit)}, run, nil
	case said != nil:
		return &finding{"panic", string(said[:min(len(said), 300)])}, run, nil
	case run.ended.signal != 0:
		return &finding{"crash", run.ended.String()}, run, nil
	case !slices.Contains(kinds[in.kind].exits, run.ended.code):
		return &finding{"exit code", run.ended.String() + ", which docs/reference/cli.md doesn't list"}, run, nil
	case readable != nil:
		return &finding{"report", "--json printed what isn't one JSON value: " + readable.Error()}, run, nil
	}
	return nil, run, nil
}

func (l *lane) start(ctx context.Context, in input, processors int) (outcome, error) {
	scratch := filepath.Join(l.folder, "tmp")
	command := append(slices.Clone(kinds[in.kind].command), "--json", "-c", in.config)
	p := program{
		args:  append([]string{filepath.Join(l.bin, "proctor")}, command...),
		dir:   filepath.Join(l.folder, in.folder),
		limit: l.limit,
		out:   filepath.Join(l.folder, "out"),
		err:   filepath.Join(l.folder, "err"),
		env: append([]string{
			"PATH=" + l.bin + ":" + l.real + ":/usr/bin:/bin", "PROCTOR_NO_UPDATE_CHECK=1", "HOME=" + filepath.Join(l.folder, "home"),
			"TMPDIR=" + scratch, "GOMAXPROCS=" + strconv.Itoa(processors),
		}, l.goSettings...),
	}
	e, err := p.run(ctx)
	if err != nil {
		return outcome{}, err
	}
	run := outcome{ended: e}
	var outErr, errErr error
	run.out, outErr = os.ReadFile(p.out)
	run.err, errErr = os.ReadFile(p.err)
	left, err := filepath.Glob(filepath.Join(scratch, "*"))
	for _, path := range left {
		err = errors.Join(err, os.RemoveAll(path))
	}
	return run, errors.Join(err, outErr, errErr)
}

func steady(text []byte) (any, error) {
	if id := runID.FindSubmatch(text); id != nil {
		text = bytes.ReplaceAll(text, id[1], []byte("RUN"))
	}
	in := json.NewDecoder(bytes.NewReader(text))
	in.UseNumber()
	var v any
	if err := in.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := in.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("something follows the value")
	}
	return v, nil
}

func difference(at string, a, b any) (string, bool) {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok {
			return at, false
		}
		names := maps.Clone(x)
		maps.Copy(names, y)
		for _, name := range slices.Sorted(maps.Keys(names)) {
			if unsteady[name] {
				continue
			}
			if where, same := difference(at+"."+name, x[name], y[name]); !same {
				return where, false
			}
		}
		return "", true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return at, false
		}
		for i := range x {
			if where, same := difference(at+"["+strconv.Itoa(i)+"]", x[i], y[i]); !same {
				return where, false
			}
		}
		return "", true
	}
	if x, ok := a.(string); ok {
		if y, ok := b.(string); ok && took.ReplaceAllString(x, "TIME") == took.ReplaceAllString(y, "TIME") {
			return "", true
		}
	}
	if a == b {
		return "", true
	}
	return fmt.Sprintf("%s: %.300v, %.300v", at, a, b), false
}

func (l *lane) shrink(ctx context.Context, in input, class string) (input, error) {
	until := time.Now().Add(shrinkTime)
	l.limit = shrinkLimit
	defer func() { l.limit = hangLimit }()
	still := func(text string) (bool, error) {
		if in.kind == "config" && !onlyStarts(l.corpus.read(in.file), text) {
			return false, nil
		}
		smaller := in
		smaller.text = text
		found, _, err := l.compared(ctx, smaller)
		return found != nil && found.class == class, err
	}
	units := []string{"\n", ""}
	if filepath.Base(in.file) == editsName {
		units = units[:1]
	}
	for _, unit := range units {
		parts := strings.SplitAfter(in.text, unit)
		for size := max(1, len(parts)/2); time.Now().Before(until); {
			removed := false
			for at := 0; at < len(parts) && time.Now().Before(until); {
				fewer := slices.Concat(parts[:at], parts[min(len(parts), at+size):])
				ok, err := still(strings.Join(fewer, ""))
				if err != nil {
					return in, err
				}
				if ok {
					parts, removed = fewer, true
				} else {
					at += size
				}
			}
			if size == 1 && !removed {
				break
			}
			size = max(1, size/2)
		}
		in.text = strings.Join(parts, "")
	}
	return in, nil
}

func (l *lane) save(ctx context.Context, folder string, in, small input, seed uint64, found finding, repeats bool) error {
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	files := map[string][]byte{"input": []byte(in.text), "smallest": []byte(small.text)}
	for _, processors := range []int{1, manyProcessors} {
		_, run, err := l.judge(ctx, small, processors)
		if err != nil {
			return err
		}
		files[fmt.Sprintf("out-%d", processors)], files[fmt.Sprintf("err-%d", processors)] = run.out, run.err
	}
	again := "it happened again when it was tried again"
	if !repeats {
		again = "it did NOT happen again when it was tried again, so smallest is the whole input"
	}
	text := fmt.Sprintf("%s: %s\n%s\nthe input is %s of %s, and the command proctor %s --json -c %s\nrepeat: go run ./scripts/measure fuzz -kind %s -seed %d -count 1 -keep DIR\n",
		found.class, found.says, again, in.file, in.folder, strings.Join(kinds[in.kind].command, " "), in.config, in.kind, seed)
	files["finding"] = []byte(text)
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(folder, name), content, 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("%s: %s", folder, text)
	return nil
}

func (f *fuzzer) report(seed uint64) int {
	fmt.Printf("seeds %d to %d\n", seed, f.next-1)
	for _, name := range slices.Sorted(maps.Keys(f.exits)) {
		total := 0
		var ends []string
		for _, end := range slices.Sorted(maps.Keys(f.exits[name])) {
			total += f.exits[name][end]
			ends = append(ends, fmt.Sprintf("%s %d", end, f.exits[name][end]))
		}
		fmt.Printf("  %-9s %6d inputs, each with 1 and with %d processors: %s\n", name, total, manyProcessors, strings.Join(ends, ", "))
	}
	if len(f.findings) == 0 {
		fmt.Println("No finding.")
		return exitClean
	}
	all := slices.SortedFunc(maps.Keys(f.findings), func(a, b string) int {
		return cmp.Or(cmp.Compare(f.findings[b].times, f.findings[a].times), cmp.Compare(a, b))
	})
	fmt.Printf("%d findings, the first of each kept in %s:\n", len(all), f.keep)
	for _, key := range all {
		fmt.Printf("  %d times, first with %s: %s\n", f.findings[key].times, f.findings[key].first, key)
	}
	return exitFindings
}
