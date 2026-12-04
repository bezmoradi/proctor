package commands

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/runner"
)

const (
	instancesBase = "proctor-instances"
	maxSlots      = 64
	upMarker      = "up.started"
	recoverLog    = "recover.log"
	instancesRule = "ENV-02"
	checkoutsDir  = "checkouts"
	checkoutKey   = 16
	sharedDir     = "shared"
)

type instanceRun struct {
	Index          int        `json:"index"`
	Name           string     `json:"name"`
	Dir            string     `json:"dir"`
	Logs           string     `json:"logs"`
	Specifications []string   `json:"specifications"`
	Target         string     `json:"target,omitempty"`
	Recovered      *scriptRun `json:"recovered_down,omitempty"`
	Up             *scriptRun `json:"up,omitempty"`
	Down           *scriptRun `json:"down,omitempty"`
	LeftRunning    []string   `json:"left_running,omitempty"`
	Problem        string     `json:"problem,omitempty"`
	bound          bool
}

type instancesDoc struct {
	Prepare        *scriptRun    `json:"prepare,omitempty"`
	PrepareProblem string        `json:"prepare_problem,omitempty"`
	Runs           []instanceRun `json:"runs"`
}

type scriptRun struct {
	lifecycle.Script
	Log     string   `json:"log"`
	LogTail []string `json:"log_tail,omitempty"`
	raw     []string
	hide    []string
}

const (
	tailLines = 20
	tailBytes = 64 << 10
	tailWidth = 240
)

func runScript(ctx context.Context, g *lifecycle.Group, path, workDir, logPath string, timeout time.Duration, env []string) *scriptRun {
	return &scriptRun{Script: runLogged(ctx, g, path, workDir, logPath, timeout, env), Log: logPath}
}

func (s *scriptRun) failure(what string, hide []string) string {
	if s.OK() {
		return ""
	}
	s.raw, s.hide = logTail(s.Log), hide
	return "the " + what + " script " + s.Problem()
}

func (s *scriptRun) finish(sh *runner.SharedScrub) {
	if s == nil || s.raw == nil {
		return
	}
	s.LogTail = make([]string, len(s.raw))
	for i, line := range s.raw {
		s.LogTail[i] = cutLine(sh.CleanAlso(line, s.hide))
	}
	s.raw = nil
}

func logTail(path string) []string {
	f, err := os.OpenFile(path, os.O_RDONLY|noFollow, 0)
	if err != nil {
		return nil
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	from := max(fi.Size()-tailBytes, 0)
	buf := make([]byte, fi.Size()-from)
	n, _ := f.ReadAt(buf, from)
	text := strings.TrimRight(string(buf[:n]), "\r\n")
	if i := strings.IndexByte(text, '\n'); from > 0 && i >= 0 {
		text = text[i+1:]
	}
	if text == "" {
		return []string{}
	}
	lines := strings.Split(text, "\n")
	if len(lines) > tailLines {
		lines = lines[len(lines)-tailLines:]
	}
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], "\r")
	}
	return lines
}

func cutLine(t string) string {
	if len(t) <= tailWidth {
		return t
	}
	n := tailWidth
	for n > 0 && !utf8.RuneStart(t[n]) {
		n--
	}
	return t[:n] + " [cut]"
}

func sensitiveEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		if name, v, ok := strings.Cut(kv, "="); ok && runner.SensitiveName(name) {
			out = append(out, v)
		}
	}
	return out
}

func envFileValues(path string) []string {
	vars, err := lifecycle.ReadEnvFile(path)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(vars))
	for _, v := range vars {
		out = append(out, v)
	}
	return out
}

func instancesRefusal(rep *integrity.Report, o runOptions) string {
	env := rep.Config.Environment
	n := o.instances
	switch {
	case o.set("instances") && env == nil:
		return "--instances needs environment: { up, down } in " + rep.ConfigPath + ", so Proctor can start and stop each instance itself (" + instancesRule + ")"
	case n < 1:
		return "--instances must be at least 1 (" + instancesRule + ")"
	case n > env.MaxInstances():
		return fmt.Sprintf("--instances %d is more than environment.instances.max (%d) in %s (%s)", n, env.MaxInstances(), rep.ConfigPath, instancesRule)
	case n > 1 && !env.ParallelSafe:
		return fmt.Sprintf("--instances %d: %s doesn't declare environment.parallel_safe: true, so its instances may share state such as a working tree, a database or fixed host ports; run one instance, or make each instance's up script give it its own and declare parallel_safe (%s)", n, rep.ConfigPath, instancesRule)
	}
	if err := lifecycle.Supported(); err != nil {
		return err.Error()
	}
	return ""
}

func manifestEntries(rep *integrity.Report) map[string]model.ManifestEntry {
	entries := map[string]model.ManifestEntry{}
	if rep.Manifest != nil {
		for _, e := range rep.Manifest.Specifications {
			entries[rep.ProtectedRoot+"/"+e.Path] = e
		}
	}
	return entries
}

type planPiece struct {
	file    int
	indexes []int
	split   bool
	tables  []string
	id      string
}

func unitKey(sc model.Scenario) string {
	if sc.Case != nil {
		return "t\x00" + sc.Case.GroupKey
	}
	return "s\x00" + sc.ID
}

func splitUnits(spec *model.Spec) int {
	seen := map[string]bool{}
	for _, sc := range spec.Scenarios {
		seen[unitKey(sc)] = true
	}
	return len(seen)
}

func splitPieces(rep *integrity.Report, files []runner.SpecFile) ([]runner.SpecFile, []planPiece) {
	entries := manifestEntries(rep)
	var out []runner.SpecFile
	var pieces []planPiece
	for i, f := range files {
		e := entries[f.Path]
		if f.Spec == nil || e.Split != model.SplitScenarios || e.Place != "" || e.Group != "" {
			pp := planPiece{file: i}
			if f.Spec != nil {
				for k := range f.Spec.Scenarios {
					pp.indexes = append(pp.indexes, k)
				}
			}
			out, pieces = append(out, f), append(pieces, pp)
			continue
		}
		at := map[string]int{}
		var mine []planPiece
		for k, sc := range f.Spec.Scenarios {
			key := unitKey(sc)
			j, ok := at[key]
			if !ok {
				j = len(mine)
				at[key] = j
				mine = append(mine, planPiece{file: i, split: true, id: sc.ID})
			}
			pp := &mine[j]
			pp.indexes = append(pp.indexes, k)
			if sc.Case != nil && !slices.Contains(pp.tables, sc.Case.Label()) {
				pp.tables = append(pp.tables, sc.Case.Label())
			}
		}
		for _, pp := range mine {
			out, pieces = append(out, pieceFile(f, pp.indexes)), append(pieces, pp)
		}
	}
	return out, pieces
}

func pieceFile(f runner.SpecFile, indexes []int) runner.SpecFile {
	cp := *f.Spec
	cp.Scenarios = make([]model.Scenario, 0, len(indexes))
	for _, k := range indexes {
		cp.Scenarios = append(cp.Scenarios, f.Spec.Scenarios[k])
	}
	return runner.SpecFile{Path: f.Path, Spec: &cp}
}

func shareFiles(files []runner.SpecFile, pieces []planPiece, idx []int) []runner.SpecFile {
	var out []runner.SpecFile
	for k := 0; k < len(idx); {
		f := pieces[idx[k]].file
		var indexes []int
		whole := !pieces[idx[k]].split
		for ; k < len(idx) && pieces[idx[k]].file == f; k++ {
			indexes = append(indexes, pieces[idx[k]].indexes...)
		}
		if whole {
			out = append(out, files[f])
			continue
		}
		sort.Ints(indexes)
		out = append(out, pieceFile(files[f], indexes))
	}
	return out
}

func planFiles(rep *integrity.Report, files []runner.SpecFile, t timings) []lifecycle.PlanFile {
	entries := manifestEntries(rep)
	type guess struct {
		known   bool
		seconds float64
		steps   float64
	}
	guesses := make([][]guess, len(files))
	var knownSeconds, knownSteps float64
	for i, f := range files {
		if f.Spec == nil {
			continue
		}
		rows := map[string]int{}
		for _, sc := range f.Spec.Scenarios {
			if sc.Case != nil {
				rows[sc.Case.Key]++
			}
		}
		for _, sc := range f.Spec.Scenarios {
			g := guess{steps: float64(len(sc.Setup) + len(sc.Steps) + len(sc.Cleanup) + len(sc.Teardown))}
			table := ""
			if sc.Case != nil {
				table = sc.Case.Label()
				g.steps /= float64(rows[sc.Case.Key])
			}
			g.seconds, g.known = t.of(f.Path, table, sc.ID)
			if g.known {
				knownSeconds += g.seconds
				knownSteps += g.steps
			}
			guesses[i] = append(guesses[i], g)
		}
	}
	perStep := 1.0
	if knownSteps > 0 {
		perStep = knownSeconds / knownSteps
	}
	out := make([]lifecycle.PlanFile, len(files))
	for i, f := range files {
		e := entries[f.Path]
		pf := lifecycle.PlanFile{Path: f.Path, Group: e.Group, Place: e.Place, Scenarios: len(guesses[i])}
		for _, g := range guesses[i] {
			if g.known {
				pf.Weight += g.seconds
			} else {
				pf.Weight += g.steps * perStep
			}
		}
		out[i] = pf
	}
	return out
}

func instancesFolder(project, repoDir string) (string, error) {
	tmp, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		return "", err
	}
	base := filepath.Join(real, instancesBase, model.InstanceBase(project))
	root, err := repoRoot(repoDir)
	if err != nil {
		return "", err
	}
	if insideRepo(tmp, base, root) {
		return "", invalidPath("the temporary folder %s is inside the repository (%s); instance folders are kept outside it", base, root)
	}
	for _, p := range []string{filepath.Dir(base), base} {
		if err := privateFolder(p); err != nil {
			return "", err
		}
	}
	return base, nil
}

func checkoutFolder(base, repoDir string) (string, error) {
	root, err := repoRoot(repoDir)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(root))
	dir := filepath.Join(base, checkoutsDir)
	here := filepath.Join(dir, hex.EncodeToString(sum[:])[:checkoutKey])
	for _, p := range []string{dir, here} {
		if err := privateFolder(p); err != nil {
			return "", err
		}
	}
	return here, nil
}

func freshFolder(p string) error {
	fi, err := os.Lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir():
		return invalidPath("%s isn't a real folder; remove it, so Proctor can make the instance's folder there", p)
	default:
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	return privateFolder(p)
}

func leftUp(home string) bool {
	fi, err := os.Lstat(home)
	if err != nil || !fi.IsDir() {
		return false
	}
	m, err := os.Lstat(filepath.Join(home, upMarker))
	return err == nil && m.Mode().IsRegular()
}

func homeFolder(home, dir, kept string) error {
	if err := freshFolder(home); err != nil {
		return err
	}
	if kept != "" {
		if err := os.Rename(kept, filepath.Join(home, recoverLog)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return privateFolder(dir)
}

func writePlan(w io.Writer, rep *integrity.Report, files []runner.SpecFile, pieces []planPiece, weighed []lifecycle.PlanFile, plan lifecycle.Plan, insts []model.Instance, asked int, past timings, floor lifecycle.Floor) {
	name := func(f int) string {
		if id := rep.SpecIDs[files[f].Path]; id != "" {
			return id
		}
		return files[f].Path
	}
	scenarios := func(f int) int {
		if files[f].Spec == nil {
			return 0
		}
		return len(files[f].Spec.Scenarios)
	}
	names := func(idx []int) string {
		var parts []string
		for k := 0; k < len(idx); {
			f, n := pieces[idx[k]].file, 0
			for ; k < len(idx) && pieces[idx[k]].file == f; k++ {
				n += len(pieces[idx[k]].indexes)
			}
			part := name(f)
			if total := scenarios(f); n < total {
				part += fmt.Sprintf(" (%d of %d scenarios)", n, total)
			}
			parts = append(parts, part)
		}
		return strings.Join(parts, ", ")
	}
	weight := func(idx []int) float64 {
		sum := 0.0
		for _, i := range idx {
			sum += weighed[i].Weight
		}
		return sum
	}
	var held shareCounts
	lastGroup := ""
	for i, f := range weighed {
		if f.Scenarios == 0 || f.Place != "" {
			continue
		}
		switch {
		case pieces[i].split:
			held.split++
		case f.Group != "":
			if f.Group != lastGroup {
				held.groups++
			}
		default:
			held.files++
			held.couldSplit = held.couldSplit || splitUnits(files[pieces[i].file].Spec) > 1
		}
		lastGroup = f.Group
	}
	fmt.Fprintf(w, "proctor run: %s\n", instancesLine(len(insts), asked, plan, held))
	busiest := 0
	for k, in := range insts {
		n := 0
		for _, i := range plan.Shares[k] {
			n += len(pieces[i].indexes)
		}
		if plan.Weights[k] > plan.Weights[busiest] {
			busiest = k
		}
		fmt.Fprintf(w, "  instance %d (%s): %d scenario(s), weight %.1f: %s\n", in.Index, safe(in.Name), n, plan.Weights[k], safe(names(plan.Shares[k])))
	}
	if len(plan.First) > 0 {
		fmt.Fprintf(w, "  first on every instance, adding weight %.1f to each: %s\n", weight(plan.First), safe(names(plan.First)))
	}
	if len(plan.Last) > 0 {
		fmt.Fprintf(w, "  last on every instance, adding weight %.1f to each: %s\n", weight(plan.Last), safe(names(plan.Last)))
	}
	if env := rep.Config.Environment; len(floor.Files) > 0 && env.ParallelSafe && env.MaxInstances() > 1 {
		guess := "durations"
		if past.from == "" {
			guess = "step counts, not durations"
		}
		top := pieces[floor.Files[0]]
		heaviest, hint := "file, "+names(floor.Files)+",", ""
		switch g := weighed[floor.Files[0]].Group; {
		case top.split && len(top.tables) == 0:
			heaviest = fmt.Sprintf("scenario, %s in %s,", top.id, name(top.file))
		case top.split && len(top.tables) == 1:
			heaviest = fmt.Sprintf("table, %s in %s,", top.tables[0], name(top.file))
		case top.split:
			heaviest = fmt.Sprintf("tables that share one setup, %s in %s,", andList(top.tables), name(top.file))
		case len(floor.Files) > 1 || g != "":
			heaviest = fmt.Sprintf("group, %s (%s),", g, names(floor.Files))
		case splitUnits(files[top.file].Spec) > 1:
			hint = fmt.Sprintf("; if no scenario of %s relies on another of its scenarios having run before it, split: %s on its manifest entry lets them run on different instances", name(top.file), model.SplitScenarios)
		}
		most := plan.Weights[busiest]
		here := fmt.Sprintf("this run's busiest instance, %d, weighs %.1f", insts[busiest].Index, most)
		if most <= floor.Weight*1.001 {
			here = fmt.Sprintf("this run's busiest instance, %d, is at the floor", insts[busiest].Index)
		}
		fmt.Fprintf(w, "  floor: %.1f, the weight of the heaviest %s which one instance runs whole; %s; ", floor.Weight, safe(heaviest), here)
		if floor.Enough > 0 {
			fmt.Fprintf(w, "by the weights alone (%s), %d instance(s) bring the busiest down to the floor, and more can't finish sooner%s\n", guess, floor.Enough, safe(hint))
		} else {
			fmt.Fprintf(w, "by the weights alone (%s), the busiest of environment.instances.max (%d) instances would still weigh %.1f%s\n", guess, env.MaxInstances(), floor.AtMax, safe(hint))
		}
	}
	switch {
	case len(insts) < 2:
	case past.from != "":
		fmt.Fprintf(w, "  weights: scenario durations from %s\n", safe(past.from))
	case past.note != "":
		fmt.Fprintf(w, "  weights: %s\n", safe(past.note))
	default:
		fmt.Fprintf(w, "  weights: %s, as no earlier run of this checkout recorded durations; this run records them for the next\n", stepWeights)
	}
}

type shareCounts struct {
	files, groups, split int
	couldSplit           bool
}

func instancesLine(used, asked int, plan lifecycle.Plan, held shareCounts) string {
	if used >= asked {
		return fmt.Sprintf("%d instance(s)", used)
	}
	why := ""
	switch {
	case plan.Units == 0 && len(plan.First)+len(plan.Last) > 0:
		why = "every selected file is placed on every instance, so there is nothing to share out"
	case plan.Units == 0:
		why = "the selection holds no scenario"
	default:
		var parts, rules []string
		if held.files > 0 {
			parts = append(parts, fmt.Sprintf("%d file(s)", held.files))
			rule := "a file runs whole on one instance"
			if held.couldSplit {
				rule += ", unless its manifest entry has split: " + model.SplitScenarios
			}
			rules = append(rules, rule)
		}
		if held.groups > 0 {
			parts = append(parts, fmt.Sprintf("%d group(s)", held.groups))
			rules = append(rules, "a group's files run together on one instance")
		}
		if held.split > 0 {
			parts = append(parts, fmt.Sprintf("%d scenario(s) or table(s) of split files", held.split))
			rules = append(rules, "a split file's scenario runs on one instance, and its table with the tables that share its setup")
		}
		why = fmt.Sprintf("the selection holds %s to share out, and %s", andList(parts), strings.Join(rules, "; "))
	}
	return fmt.Sprintf("%d instance(s), not the %d asked for: %s", used, asked, why)
}

func andList(parts []string) string {
	if len(parts) < 2 {
		return strings.Join(parts, "")
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

type sharedReceived struct {
	mu   sync.Mutex
	dir  *receivedDir
	sums map[string][32]byte
}

func (s *sharedReceived) writer(in model.Instance) runner.ReceivedWriter {
	return func(specID, name string, data []byte) (string, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		key := specID + "/" + name
		sum := sha256.Sum256(data)
		if was, ok := s.sums[key]; ok {
			if was != sum {
				return "", fmt.Errorf("instance %d received another %s than an earlier instance did; a file placed on every instance must give the same transcript or log on each", in.Index, name)
			}
			return key, nil
		}
		rel, err := s.dir.write(specID, name, data)
		if err == nil {
			s.sums[key] = sum
		}
		return rel, err
	}
}

func runInstances(ctx context.Context, o runOptions, rep *integrity.Report, repoDir string, opt runner.Options, progressOff bool, stderr io.Writer,
	emit func(func(io.Writer, bool) int) int) int {
	env := rep.Config.Environment
	setup := func(code int, msg string) int {
		se := &runner.SetupError{ExitCode: code, Msgs: []string{msg}}
		return emit(func(w io.Writer, asJSON bool) int { return setupFailed(w, asJSON, rep, se, ctx.Err() != nil) })
	}
	_, drivers, se := describeSteps(ctx, rep, nil, opt)
	if se != nil {
		return emit(func(w io.Writer, asJSON bool) int { return setupFailed(w, asJSON, rep, se, ctx.Err() != nil) })
	}
	if code := rep.ExitCode(); code != exitOK {
		dc := &driverCheck{drivers: drivers, stopped: stoppedOutcome(rep, code, false, nil)}
		return emit(func(w io.Writer, asJSON bool) int { return write(w, asJSON, "RUN", rep, dc, code, resultName(code)) })
	}
	files, sel, err := selectScenarios(rep, o.only, o.rerunFailed)
	if err != nil {
		return setup(exitInvalid, err.Error())
	}
	base, err := instancesFolder(rep.Config.InstancePrefix(), repoDir)
	if err != nil {
		return setup(pathErrorCode(err), "instance folders: "+err.Error())
	}
	here, err := checkoutFolder(base, repoDir)
	if err != nil {
		return setup(pathErrorCode(err), "instance folders: "+err.Error())
	}
	sharedFolder := filepath.Join(here, sharedDir)
	if err := privateFolder(sharedFolder); err != nil {
		return setup(pathErrorCode(err), "the shared folder: "+err.Error())
	}
	kitDir, err := lifecycle.KitIn(here, Version)
	if err != nil {
		return setup(exitError, "the environment kit: "+err.Error())
	}
	past, err := loadTimings(o.timings, here)
	if err != nil {
		return setup(exitInvalid, err.Error())
	}
	units, pieces := splitPieces(rep, files)
	weighed := planFiles(rep, units, past)
	plan := lifecycle.MakePlan(weighed, o.instances)
	floor := lifecycle.PlanFloor(weighed, env.MaxInstances())
	slots, err := lifecycle.AcquireSlots(base, len(plan.Shares), maxSlots)
	if err != nil {
		return setup(exitError, "instance slots: "+err.Error())
	}
	defer slots.Release()
	insts := make([]model.Instance, len(plan.Shares))
	homes := make([]string, len(plan.Shares))
	stale := make([]bool, len(plan.Shares))
	for k, slot := range slots.Indexes {
		homes[k] = filepath.Join(base, strconv.Itoa(slot))
		insts[k] = model.NewInstance(rep.Config.InstancePrefix(), slot)
		insts[k].Dir = filepath.Join(homes[k], "state")
		if stale[k] = leftUp(homes[k]); stale[k] {
			continue
		}
		if err := homeFolder(homes[k], insts[k].Dir, ""); err != nil {
			return setup(pathErrorCode(err), "instance folder: "+err.Error())
		}
	}
	writePlan(stderr, rep, files, pieces, weighed, plan, insts, o.instances, past, floor)
	opt.RunID = runner.NewRunID()
	opt.Subset = sel != nil || len(insts) > 1
	opt.Described = nil
	opt.Scrub = runner.NewSharedScrub()
	rd, err := prepareReceived(o.received, repoDir, rep, opt.RunID)
	if err != nil {
		return setup(pathErrorCode(err), "received transcripts: "+err.Error())
	}
	var shared *sharedReceived
	if rd != nil {
		shared = &sharedReceived{dir: rd, sums: map[string][32]byte{}}
	}
	prepare, up, down := rep.EnvironmentScripts()
	abs := func(p string) string { return filepath.Join(repoDir, filepath.FromSlash(p)) }
	doc := &instancesDoc{Runs: make([]instanceRun, len(insts))}
	parts := make([]runner.Part, len(insts))
	shares := make([][]runner.SpecFile, len(insts))
	for k := range insts {
		for _, idx := range [][]int{plan.First, plan.Shares[k], plan.Last} {
			for _, f := range shareFiles(files, pieces, idx) {
				shares[k] = append(shares[k], f)
				doc.Runs[k].Specifications = append(doc.Runs[k].Specifications, rep.SpecIDs[f.Path])
			}
		}
	}
	hidden := sensitiveEnv()
	if prepare != "" {
		release, err := lifecycle.Lock(ctx, filepath.Join(base, "prepare.lock"))
		if err != nil {
			doc.PrepareProblem = "the prepare script couldn't take its lock: " + err.Error()
		} else {
			doc.Prepare = runScript(ctx, nil, abs(prepare), repoDir, filepath.Join(here, "prepare.log"), o.upTimeout,
				lifecycle.ScriptEnv("PROCTOR_INSTANCES="+strconv.Itoa(len(insts)), lifecycle.SharedDirVar+"="+sharedFolder, lifecycle.KitDirVar+"="+kitDir))
			release()
			if why := doc.Prepare.failure("prepare", hidden); why != "" {
				doc.PrepareProblem = why + "; see " + doc.Prepare.Log
			}
		}
	}
	placed := map[string]bool{}
	for _, idx := range [][]int{plan.First, plan.Last} {
		for _, i := range idx {
			placed[units[i].Path] = true
		}
	}
	progressMu := &sync.Mutex{}
	var wg sync.WaitGroup
	for k := range insts {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			in := insts[k]
			run := &doc.Runs[k]
			home := homes[k]
			run.Index, run.Name, run.Dir, run.Logs = in.Index, in.Name, in.Dir, home
			parts[k] = runner.Part{Instance: in, Specs: shares[k]}
			fail := func(code int, why string) {
				run.Problem = why
				parts[k].Code, parts[k].Problem = code, why
				parts[k].Outcome = runner.InstanceNotStarted(shares[k], in)
			}
			if doc.PrepareProblem != "" {
				fail(exitError, doc.PrepareProblem)
				run.Problem = "not started, because the prepare script failed"
				return
			}
			prefix := ""
			if len(insts) > 1 {
				prefix = fmt.Sprintf("[instance %d] ", in.Index)
			}
			p, stop := newInstanceProgress(stderr, progressOff, prefix, progressMu)
			defer stop()
			envFile := filepath.Join(home, "env")
			vars := lifecycle.ScriptEnv("PROCTOR_INSTANCE="+strconv.Itoa(in.Index), "PROCTOR_INSTANCES="+strconv.Itoa(len(insts)),
				"PROCTOR_INSTANCE_NAME="+in.Name, "PROCTOR_INSTANCE_DIR="+in.Dir, lifecycle.EnvFileVar+"="+envFile, lifecycle.SharedDirVar+"="+sharedFolder, lifecycle.KitDirVar+"="+kitDir)
			if stale[k] {
				kept := filepath.Join(base, strconv.Itoa(slots.Indexes[k])+"."+recoverLog)
				run.Recovered = runScript(context.WithoutCancel(ctx), nil, abs(down), repoDir, kept, o.downTimeout, vars)
				hide := append(envFileValues(envFile), hidden...)
				if err := homeFolder(home, in.Dir, kept); err != nil {
					fail(pathErrorCode(err), "instance folder: "+err.Error())
					return
				}
				run.Recovered.Log = filepath.Join(home, recoverLog)
				run.Recovered.failure("down", hide)
			}
			if err := os.WriteFile(envFile, nil, 0o600); err != nil {
				fail(exitError, "cannot create PROCTOR_ENV_FILE: "+err.Error())
				return
			}
			defer os.Remove(envFile)
			if err := os.WriteFile(filepath.Join(home, upMarker), nil, 0o600); err != nil {
				fail(exitError, "cannot mark the instance as started: "+err.Error())
				return
			}
			group, err := lifecycle.HoldGroup()
			if err != nil {
				fail(exitError, err.Error())
				return
			}
			run.Up = runScript(ctx, group, abs(up), repoDir, filepath.Join(home, "up.log"), o.upTimeout, vars)
			defer func() {
				run.Down = runScript(context.WithoutCancel(ctx), group, abs(down), repoDir, filepath.Join(home, "down.log"), o.downTimeout, vars)
				left, err := group.Stop()
				run.LeftRunning = left
				if err != nil {
					run.LeftRunning = append(run.LeftRunning, err.Error())
				}
				if why := run.Down.failure("down", append(envFileValues(envFile), hidden...)); why != "" {
					why += "; it may have left containers, processes or files behind; see " + run.Down.Log
					run.Problem = strings.TrimPrefix(run.Problem+"; "+why, "; ")
					parts[k].Code, parts[k].Problem = runner.WorseExit(parts[k].Code, exitError), run.Problem
				} else {
					_ = os.Remove(filepath.Join(home, upMarker))
				}
			}()
			if why := run.Up.failure("up", append(envFileValues(envFile), hidden...)); why != "" {
				fail(exitError, why+"; see "+run.Up.Log)
				return
			}
			written, err := lifecycle.ReadEnvFile(envFile)
			if err != nil {
				fail(exitError, "PROCTOR_ENV_FILE, as the up script left it: "+err.Error())
				return
			}
			b, err := readBinding(in.Text(env.BindingTemplate()))
			if err != nil {
				fail(exitInvalid, err.Error())
				return
			}
			run.Target, run.bound = b.Environment, true
			iopt := opt
			iopt.Instance = &in
			iopt.Progress = p
			if len(insts) > 1 {
				iopt.Placed = placed
			}
			iopt.LookupEnv = func(name string) (string, bool) {
				if v, ok := written[name]; ok {
					return v, true
				}
				return os.LookupEnv(name)
			}
			rn, err := runner.New(rep.Config, shares[k], b, iopt)
			if err != nil {
				se := asSetupError(err)
				fail(max(se.ExitCode, exitError), strings.Join(se.Msgs, "; "))
				return
			}
			defer rn.Close()
			if shared != nil {
				rn.SetReceived(shared.writer(in))
			}
			parts[k].Outcome = rn.Run(ctx)
		}(k)
	}
	wg.Wait()
	order := map[string]int{}
	for i, f := range specFiles(rep) {
		order[f.Path] = i
	}
	out := runner.Merge(opt.RunID, parts, files, placed, order)
	present := map[string]bool{}
	for _, f := range specFiles(rep) {
		present[f.Path] = true
	}
	if err := saveTimings(context.WithoutCancel(ctx), here, ranTimings(out.Scenarios), present); err != nil {
		fmt.Fprintf(stderr, "proctor: saving the scenario durations for the next run's plan: %s\n", safe(err.Error()))
	}
	out.ScrubWith(opt.Scrub, rep.Config)
	doc.PrepareProblem = opt.Scrub.Clean(doc.PrepareProblem)
	doc.Prepare.finish(opt.Scrub)
	for k := range doc.Runs {
		r := &doc.Runs[k]
		r.Problem = opt.Scrub.Clean(r.Problem)
		for _, sr := range []*scriptRun{r.Recovered, r.Up, r.Down} {
			sr.finish(opt.Scrub)
		}
	}
	if sel != nil {
		out.Selection = sel
		if out.ExitCode == exitOK {
			out.Result = partialResult
		}
	}
	if rd != nil {
		if err := rd.finish(out, rep, "local", ""); err != nil {
			fmt.Fprintf(stderr, "proctor: writing the received transcripts' manifest: %s\n", safe(err.Error()))
			out.ExitCode = runner.WorseExit(out.ExitCode, exitError)
			out.Result = resultName(out.ExitCode)
		}
	}
	return emit(func(w io.Writer, asJSON bool) int { return writeInstancesRun(w, asJSON, rep, out, doc, o.tree) })
}

func runLogged(ctx context.Context, g *lifecycle.Group, path, workDir, logPath string, timeout time.Duration, env []string) lifecycle.Script {
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|noFollow, 0o600)
	if err != nil {
		return lifecycle.Script{Path: path, ExitCode: -1, Error: "cannot open its log: " + err.Error()}
	}
	defer f.Close()
	return g.Run(ctx, path, workDir, nil, env, timeout, f)
}

func writeInstancesRun(w io.Writer, asJSON bool, rep *integrity.Report, out *runner.Outcome, doc *instancesDoc, tree treeState) int {
	if asJSON {
		return writeLocalRunDoc(w, rep, out, tree, map[string]any{"instances": doc})
	}
	shown := *out
	if shown.Target == "" && !slices.ContainsFunc(doc.Runs, func(r instanceRun) bool { return r.bound }) {
		shown.Target = notStartedTarget
	}
	writeRunWith(w, rep, &shown, localMode, func(w io.Writer) { writeInstanceLines(w, doc) })
	return out.ExitCode
}

func writeInstanceLines(w io.Writer, doc *instancesDoc) {
	if doc.Prepare != nil {
		fmt.Fprintf(w, "Prepare:         %s\n", scriptLine(&doc.Prepare.Script))
	}
	if doc.PrepareProblem != "" {
		fmt.Fprintf(w, "ERROR            prepare: no instance started, because %s\n", safe(doc.PrepareProblem))
		writeLogTail(w, doc.Prepare)
	}
	for _, r := range doc.Runs {
		line := fmt.Sprintf("instance %d (%s): %s", r.Index, safe(r.Name), safe(strings.Join(r.Specifications, ", ")))
		if r.Recovered != nil {
			line += "; the last run here never ran down, so down ran first: " + scriptLine(&r.Recovered.Script)
		}
		if r.Up != nil {
			line += "; up " + scriptLine(&r.Up.Script)
		}
		if r.Down != nil {
			line += ", down " + scriptLine(&r.Down.Script)
		}
		if r.Up == nil && doc.PrepareProblem != "" {
			line += "; not started, because the prepare script failed"
		}
		if len(r.LeftRunning) > 0 {
			line += "; stopped what up or down left running: " + safe(strings.Join(r.LeftRunning, ", "))
		}
		fmt.Fprintf(w, "Instance:        %s\n", line)
		if r.Problem != "" && (r.Up != nil || doc.PrepareProblem == "") {
			fmt.Fprintf(w, "ERROR            instance %d: %s\n", r.Index, safe(r.Problem))
		}
		for _, sr := range []*scriptRun{r.Recovered, r.Up, r.Down} {
			writeLogTail(w, sr)
		}
	}
}

func writeLogTail(w io.Writer, s *scriptRun) {
	if s == nil || s.LogTail == nil {
		return
	}
	if len(s.LogTail) == 0 {
		fmt.Fprintf(w, "                 %s is empty\n", safe(filepath.Base(s.Log)))
		return
	}
	fmt.Fprintf(w, "                 the last %d line(s) of %s:\n", len(s.LogTail), safe(filepath.Base(s.Log)))
	for _, line := range s.LogTail {
		fmt.Fprintf(w, "                   %s\n", safe(line))
	}
}

func scriptLine(s *lifecycle.Script) string {
	if s.OK() {
		return fmt.Sprintf("ok %s", (time.Duration(s.DurationMS) * time.Millisecond).Round(time.Second))
	}
	return safe(s.Problem())
}
