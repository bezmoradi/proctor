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
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/integrity"
	"proctor/internal/lifecycle"
	"proctor/internal/model"
	"proctor/internal/parallel"
	"proctor/internal/runlog"
	"proctor/internal/runner"
	"proctor/internal/workcopy"
)

const (
	instancesBase      = "proctor-instances"
	upMarker           = "up.started"
	recoverLog         = "recover.log"
	instancesRule      = "ENV-02"
	checkoutsDir       = "checkouts"
	checkoutRecord     = "checkout"
	checkoutsLock      = "checkouts.lock"
	checkoutUse        = "in-use.lock"
	checkoutLastUsed   = "last-used"
	checkoutUnusedDays = 14
	removingPrefix     = "removing-"
	maxRecord          = 4 << 10
	checkoutKey        = 16
	sharedDir          = "shared"
)

var removingName = regexp.MustCompile(fmt.Sprintf("^%s[0-9a-f]{%d}$", removingPrefix, checkoutKey))

const reusedNote = "already up, kept by proctor env up, so it may not be running this checkout's current code"

type instanceRun struct {
	Index          int        `json:"index"`
	Name           string     `json:"name"`
	Dir            string     `json:"dir"`
	Logs           string     `json:"logs"`
	Specifications []string   `json:"specifications"`
	Target         string     `json:"target,omitempty"`
	BindingSHA256  string     `json:"binding_sha256,omitempty"`
	Recovered      *scriptRun `json:"recovered_down,omitempty"`
	Up             *scriptRun `json:"up,omitempty"`
	Down           *scriptRun `json:"down,omitempty"`
	LeftRunning    []string   `json:"left_running,omitempty"`
	Kept           bool       `json:"kept"`
	Problem        string     `json:"problem,omitempty"`
	code           int
	bound          bool
	left           []string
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
	raw     scriptTail
	hide    []string
}

const (
	tailLines = 20
	tailBytes = 64 << 10
	tailWidth = 240
)

func runScript(ctx context.Context, g *lifecycle.Group, path, workDir, logPath string, limit lifecycle.Limit, env []string) *scriptRun {
	return &scriptRun{Script: runLogged(ctx, g, path, workDir, logPath, limit, env), Log: lifecycle.ShownPath(logPath)}
}

func (s *scriptRun) failure(what string, hide []string) string {
	if s.OK() {
		return ""
	}
	s.raw, s.hide = logTail(s.Log), hide
	return "the " + what + " script " + s.Problem()
}

func (s *scriptRun) finish(sh *runner.SharedScrub) {
	if s != nil && s.raw.lines != nil {
		s.LogTail = s.raw.shown([]*runner.SharedScrub{sh}, s.hide)
		s.raw = scriptTail{}
	}
}

type scriptTail struct {
	lines   []string
	midLine bool
}

func (t scriptTail) shown(scrubs []*runner.SharedScrub, hide []string) []string {
	if t.lines == nil {
		return nil
	}
	shown := make([]string, len(t.lines))
	for i, line := range t.lines {
		for _, sh := range scrubs {
			if i == 0 && t.midLine {
				line = sh.CleanRest(line, hide)
			} else {
				line = sh.CleanAlso(line, hide)
			}
		}
		shown[i] = cutLine(line)
	}
	return shown
}

func logTail(path string) (t scriptTail) {
	f, err := os.OpenFile(path, os.O_RDONLY|noFollow, 0)
	if err != nil {
		return t
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return t
	}
	from := max(fi.Size()-tailBytes, 0)
	buf := make([]byte, fi.Size()-from)
	n, _ := f.ReadAt(buf, from)
	text := strings.TrimRight(string(buf[:n]), "\r\n")
	if from > 0 {
		_, whole, found := strings.Cut(text, "\n")
		if t.midLine = !found; found {
			text = whole
		} else {
			text = runlog.FromRune(text)
		}
	}
	if text == "" {
		t.lines = []string{}
		return t
	}
	t.lines = strings.Split(text, "\n")
	t.lines = t.lines[max(len(t.lines)-tailLines, 0):]
	for i := range t.lines {
		t.lines[i] = strings.TrimRight(t.lines[i], "\r")
	}
	return t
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

func instanceLimitRefusal(lead, config string, limit int, detail, instead string) string {
	return fmt.Sprintf("%s: %s%s; %s, or, %s (%s)", lead, model.InstancesAllowed(config, limit), detail, instead, model.RaiseInstancesMax, instancesRule)
}

func tooManyInstances(n int, config string, limit int) string {
	return instanceLimitRefusal(fmt.Sprintf("--instances %d is too many", n), config, limit, "", fmt.Sprintf("give at most %d", limit))
}

func instancesRefusal(rep *integrity.Report, o runOptions) string {
	env := rep.Config.Environment
	if n := o.instances; n > env.MaxInstances() {
		return tooManyInstances(n, rep.ConfigPath, env.MaxInstances())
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
			out, pieces = append(out, f), append(pieces, planPiece{file: i})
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
				mine = append(mine, planPiece{file: i, split: true})
			}
			mine[j].indexes = append(mine[j].indexes, k)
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

func planFiles(rep *integrity.Report, files []runner.SpecFile) []lifecycle.PlanFile {
	entries := manifestEntries(rep)
	out := make([]lifecycle.PlanFile, len(files))
	for i, f := range files {
		e := entries[f.Path]
		pf := lifecycle.PlanFile{Group: e.Group, Place: e.Place}
		if f.Spec != nil {
			for _, sc := range f.Spec.Scenarios {
				pf.Steps += len(sc.Setup) + len(sc.Steps) + len(sc.Cleanup) + len(sc.Teardown)
			}
			pf.Scenarios = len(f.Spec.Scenarios)
		}
		out[i] = pf
	}
	return out
}

func instancesFolder(ctx context.Context, project, repoDir string) (string, error) {
	_, real, err := lifecycle.TempFolder()
	if err != nil {
		return "", err
	}
	base := filepath.Join(real, instancesBase, model.InstanceBase(project))
	root, err := repoRoot(repoDir)
	if err != nil {
		return "", err
	}
	if err := screenTempFolder(ctx, base, root, "instance folders are kept outside it"); err != nil {
		return "", err
	}
	for _, p := range []string{filepath.Dir(base), base} {
		if err := privateFolder(p); err != nil {
			return "", err
		}
	}
	return base, nil
}

func checkoutFolder(ctx context.Context, base, repoDir string) (string, error) {
	root, err := repoRoot(repoDir)
	if err != nil {
		return "", err
	}
	release, err := lifecycle.Lock(ctx, filepath.Join(base, checkoutsLock), nil)
	if err != nil {
		return "", fmt.Errorf("the lock on %s: %w", checkoutsDir, err)
	}
	defer release()
	dir := filepath.Join(base, checkoutsDir)
	here := filepath.Join(dir, checkoutName(root))
	for _, p := range []string{dir, here} {
		if err := privateFolder(p); err != nil {
			return "", err
		}
	}
	if err := lifecycle.HoldShared(filepath.Join(here, checkoutUse)); err != nil {
		return "", fmt.Errorf("marking the checkout's folder as in use: %w", err)
	}
	if recorded, err := recordedCheckout(here); err != nil || recorded != root {
		if err := writePrivate(filepath.Join(here, checkoutRecord), []byte(root+"\n")); err != nil {
			return "", fmt.Errorf("recording the checkout's path: %w", err)
		}
	}
	if err := recordUse(here); err != nil {
		return "", err
	}
	return here, nil
}

func checkoutName(root string) string {
	sum := sha256.Sum256([]byte(root))
	return hex.EncodeToString(sum[:])[:checkoutKey]
}

func recordUse(here string) error {
	if err := writePrivate(filepath.Join(here, checkoutLastUsed), []byte(time.Now().UTC().Format(time.RFC3339)+"\n")); err != nil {
		return fmt.Errorf("recording when the checkout's folder was last used: %w", err)
	}
	return nil
}

func recordedLine(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|noFollow|nonBlock, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%s isn't a regular file", f.Name())
	}
	data, err := io.ReadAll(io.LimitReader(f, maxRecord+1))
	if err != nil {
		return "", err
	}
	line, ok := strings.CutSuffix(string(data), "\n")
	if !ok || len(data) > maxRecord || line == "" || strings.ContainsAny(line, "\n\x00") {
		return "", fmt.Errorf("%s doesn't hold one line of text", f.Name())
	}
	return line, nil
}

func recordedCheckout(here string) (string, error) {
	path, err := recordedLine(filepath.Join(here, checkoutRecord))
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(path) || checkoutName(path) != filepath.Base(here) {
		return "", fmt.Errorf("%s doesn't hold the path its folder is named after", filepath.Join(here, checkoutRecord))
	}
	return path, nil
}

func checkoutUnused(here string) (bool, error) {
	text, err := recordedLine(filepath.Join(here, checkoutLastUsed))
	if errors.Is(err, fs.ErrNotExist) {
		return false, recordUse(here)
	}
	if err != nil {
		return false, err
	}
	used, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return false, err
	}
	return time.Since(used) > checkoutUnusedDays*24*time.Hour, nil
}

func leftUpFrom(base, path string) bool {
	for n := 1; n <= model.MaxSlots; n++ {
		from, err := recordedLine(filepath.Join(slotHome(base, n), upMarker))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || from == path {
			return true
		}
	}
	return false
}

func keptFrom(base, path string) bool {
	for n := 1; n <= model.MaxSlots; n++ {
		if _, err := os.Lstat(filepath.Join(slotHome(base, n), keptFile)); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if k, err := readKept(slotHome(base, n)); err != nil || k.Checkout == path {
			return true
		}
	}
	return false
}

func setAside(base, here, path string) (string, error) {
	unhold, busy, err := lifecycle.TryLock(filepath.Join(here, checkoutUse))
	if err != nil || busy {
		return "", err
	}
	defer unhold()
	if keptFrom(base, path) {
		return "", nil
	}
	aside := filepath.Join(filepath.Dir(here), removingPrefix+filepath.Base(here))
	if err := workcopy.RemoveTree(aside); err != nil {
		return "", err
	}
	return aside, os.Rename(here, aside)
}

func unneededCheckouts(ctx context.Context, base string, warn func(string, error)) []string {
	release, err := lifecycle.Lock(ctx, filepath.Join(base, checkoutsLock), nil)
	if err != nil {
		if ctx.Err() == nil {
			warn(base, err)
		}
		return nil
	}
	defer release()
	dir := filepath.Join(base, checkoutsDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		warn(dir, err)
		return nil
	}
	var out []string
	for _, e := range entries {
		here := filepath.Join(dir, e.Name())
		if !e.IsDir() {
			continue
		}
		if removingName.MatchString(e.Name()) {
			out = append(out, here)
			continue
		}
		path, err := recordedCheckout(here)
		if err != nil {
			continue
		}
		_, gone := os.Lstat(path)
		if !errors.Is(gone, fs.ErrNotExist) {
			if gone != nil || leftUpFrom(base, path) {
				continue
			}
			unused, err := checkoutUnused(here)
			if err != nil {
				warn(here, err)
			}
			if !unused {
				continue
			}
		}
		aside, err := setAside(base, here, path)
		switch {
		case err != nil:
			warn(here, err)
		case aside != "":
			out = append(out, aside)
		}
	}
	return out
}

func pruneCheckouts(ctx context.Context, base string, notices io.Writer) {
	warn := func(path string, err error) {
		fmt.Fprintf(notices, "proctor: clearing away what unused checkouts left in %s: %s\n", safe(lifecycle.ShownPath(path)), safe(err.Error()))
	}
	for _, aside := range unneededCheckouts(ctx, base, warn) {
		if err := workcopy.RemoveTree(aside); err != nil {
			warn(aside, fmt.Errorf("%w; no run uses this folder, so remove it by hand", err))
		}
	}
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

type shareCounts struct {
	files, groups, split int
	couldSplit           bool
}

func heldCounts(files []runner.SpecFile, pieces []planPiece, weighed []lifecycle.PlanFile) shareCounts {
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
	return held
}

func sharedWhy(plan lifecycle.Plan, held shareCounts) string {
	switch {
	case len(plan.Units) == 0 && len(plan.First)+len(plan.Last) > 0:
		return "every selected file is placed on every instance, so there is nothing to share out"
	case len(plan.Units) == 0:
		return "the selection holds no scenario"
	}
	var parts, rules []string
	if held.files > 0 {
		parts = append(parts, plural.Count(held.files, "file"))
		rule := "a file runs whole on one instance"
		if held.couldSplit {
			rule += ", unless its manifest entry has split: " + model.SplitScenarios
		}
		rules = append(rules, rule)
	}
	if held.groups > 0 {
		parts = append(parts, plural.Count(held.groups, "group"))
		rules = append(rules, "a group's files run together on one instance")
	}
	if held.split > 0 {
		parts = append(parts, splitCount(held.split))
		rules = append(rules, "a split file's scenario runs on one instance, and its table with the tables that share its setup")
	}
	return fmt.Sprintf("the selection holds %s to share out, and %s", andList(parts), strings.Join(rules, "; "))
}

func splitCount(n int) string {
	if n == 1 {
		return "1 scenario or table of a split file"
	}
	return fmt.Sprintf("%d scenarios or tables of split files", n)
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

func manifestOrder(rep *integrity.Report) map[string]int {
	order := map[string]int{}
	for i, f := range specFiles(rep) {
		order[f.Path] = i
	}
	return order
}

func runInstances(ctx context.Context, o runOptions, log *runLog, rep *integrity.Report, repoDir string, opt runner.Options, progressOff bool, stderr io.Writer,
	emit func(func(io.Writer, bool) int) int) int {
	setup := func(code int, msg string) int {
		log.refused(msg)
		se := &runner.SetupError{ExitCode: code, Msgs: []string{msg}}
		return emit(func(w io.Writer, asJSON bool) int { return setupFailed(w, stderr, asJSON, rep, se, ctx.Err() != nil) })
	}
	opt.Withheld = withOSHeld(opt.Withheld, rep)
	_, drivers, se := describeSteps(ctx, rep, nil, opt)
	if se != nil {
		log.refused(se.Msgs...)
		return emit(func(w io.Writer, asJSON bool) int { return setupFailed(w, stderr, asJSON, rep, se, ctx.Err() != nil) })
	}
	if code := rep.ExitCode(); code != exitOK {
		dc := &driverCheck{drivers: drivers, stopped: stoppedOutcome(rep, code, false, nil)}
		return emit(func(w io.Writer, asJSON bool) int {
			return write(w, stderr, asJSON, "RUN", rep, dc, code, resultName(code))
		})
	}
	files, sel, err := selectScenarios(rep, o.only, o.rerunFailed)
	if err != nil {
		return setup(exitInvalid, err.Error())
	}
	place, what, err := openEnvPlace(ctx, rep.Config.InstancePrefix(), repoDir)
	if err != nil {
		return setup(pathErrorCode(err), what+err.Error())
	}
	base := place.base
	share := shareOut(rep, files, rep.Config.Environment, rep.ConfigPath)
	count := share.count(o.instances)
	var slots *lifecycle.Slots
	if o.reuse > 0 {
		var code int
		var why string
		if slots, code, why = takeKept(ctx, base, o.reuse, stderr); why != "" {
			return setup(code, why)
		}
	} else {
		var code int
		var msg string
		if slots, code, msg = takeSlots(ctx, base, share.request(o.instances, &count), stderr); slots == nil {
			return setup(code, msg)
		}
	}
	defer slots.Release()
	used := len(slots.Indexes)
	queue, placed := share.queue(used)
	scripts := localScripts(rep, repoDir)
	doc := &instancesDoc{Runs: make([]instanceRun, used)}
	lives := make([]*instanceLife, used)
	insts := make([]model.Instance, used)
	stale := make([]bool, used)
	for k, slot := range slots.Indexes {
		lives[k] = place.life(scripts, slot, used, &doc.Runs[k])
		insts[k] = lives[k].in
		if o.reuse > 0 {
			continue
		}
		if stale[k] = leftUp(lives[k].home); stale[k] {
			continue
		}
		if err := homeFolder(lives[k].home, insts[k].Dir, ""); err != nil {
			return setup(pathErrorCode(err), "instance folder: "+err.Error())
		}
	}
	share.say(stderr, o.brief, count, o.instances, used)
	opt.RunID = runner.NewRunID()
	runlog.From(ctx).Info("instances chosen", "instances", slots.Indexes, "why", count.why, "most", count.most, "least", count.least, "run_id", opt.RunID)
	opt.Subset = sel != nil || len(insts) > 1
	opt.Whole = specFiles(rep)
	opt.Described = nil
	opt.Scrub = log.runScrub()
	rd, err := prepareReceived(ctx, o.received, repoDir, rep, opt.RunID)
	if err != nil {
		return setup(pathErrorCode(err), "received transcripts: "+err.Error())
	}
	var shared *sharedReceived
	if rd != nil {
		shared = &sharedReceived{dir: rd, sums: map[string][32]byte{}}
	}
	parts := make([]runner.Part, len(insts))
	placedFiles := append(append([]runner.SpecFile{}, queue.First...), queue.Last...)
	hidden := runner.SensitiveValues(os.Environ())
	inputs := localInputs(o, rep.Config)
	bound := make([][]bindingVariable, len(insts))
	if o.reuse == 0 {
		doc.Prepare, doc.PrepareProblem = place.prepare(ctx, scripts, len(insts), o.upTimeout, hidden, waitingForPrepare("proctor run", stderr))
	}
	progressMu := &sync.Mutex{}
	var wg sync.WaitGroup
	var caught parallel.FirstPanic
	var testing atomic.Int64
	var downFailed atomic.Bool
	testing.Store(int64(len(insts)))
	treeChange := ""
	tested := &instancesDoc{Prepare: doc.Prepare, PrepareProblem: doc.PrepareProblem, Runs: make([]instanceRun, len(insts))}
	testedParts := make([]runner.Part, len(insts))
	ran := make([]*runner.Runner, len(insts))
	var out *runner.Outcome
	judge := func() {
		treeChange = o.tree.readAgain()
		for _, vars := range bound {
			inputs.BindingVariables = append(inputs.BindingVariables, vars...)
		}
		for k, rn := range ran {
			if rn != nil {
				rn.Settle(testedParts[k].Outcome)
			}
		}
		runner.AddLeftOver(queue, testedParts)
		out = runner.Merge(opt.RunID, testedParts, files, placed, manifestOrder(rep))
		if out.Target == "" {
			var targets []string
			for _, run := range tested.Runs {
				if run.Target != "" && !slices.Contains(targets, run.Target) {
					targets = append(targets, run.Target)
				}
			}
			out.Target = strings.Join(targets, ", ")
		}
		out.ScrubWith(opt.Scrub)
		tested.finish(opt.Scrub)
		if out.OnlyOSNotListed(testedParts) {
			out.ExitCode, out.Result = exitOK, partialResult
		}
		if sel != nil {
			out.Selection = sel
			if out.ExitCode == exitOK {
				out.Result = partialResult
			}
		}
		if rd != nil {
			if err := rd.finish(out, rep, "local", ""); err != nil {
				fmt.Fprintf(stderr, "proctor run: writing the received transcripts' manifest: %s\n", safe(err.Error()))
				out.ExitCode = runner.WorseExit(out.ExitCode, exitError)
				out.Result = resultName(out.ExitCode)
			}
		}
		logJudged(ctx, out, treeChange)
		if o.reportTo.path != "" {
			unfinished := *out
			unfinished.Aborted = ctx.Err() != nil
			unfinished.ExitCode, unfinished.Result, unfinished.Reason = exitError, resultName(exitError), runner.ReasonUnfinished
			writeUnfinished(o.reportTo.path, func(w io.Writer) { writeLocalRunDoc(w, stderr, rep, &unfinished, o.tree, inputs, tested) })
		}
	}
	for k := range insts {
		wg.Go(func() {
			defer caught.Catch()
			l := lives[k]
			in := l.in
			ctx := runlog.With(ctx, "instance", in.Index)
			run := l.run
			defer func() {
				if run.Up == nil {
					return
				}
				if why := l.stopDown(ctx, o.downTimeout, hidden); why != "" {
					run.Problem = strings.TrimPrefix(run.Problem+"; "+why, "; ")
					downFailed.Store(true)
				}
			}()
			defer func() {
				tested.Runs[k], testedParts[k] = *run, parts[k]
				if testing.Add(-1) == 0 {
					judge()
				}
			}()
			parts[k] = runner.Part{Instance: in}
			fail := func(code int, why string) {
				runlog.From(ctx).Warn("instance didn't run", "problem", why)
				run.Problem, run.code = why, code
				parts[k].Code, parts[k].Problem = code, why
				parts[k].Outcome = runner.InstanceNotStarted(placedFiles, in)
				run.Specifications = ranIDs(rep, placedFiles)
				switch {
				case ctx.Err() != nil:
					parts[k].Outcome = runner.Interrupted(placedFiles)
					parts[k].Stopped = runner.ReasonAborted
				case doc.PrepareProblem != "":
					parts[k].Outcome = runner.PrepareFailed(placedFiles)
					parts[k].Stopped, parts[k].StopMessage = runner.ReasonInstanceNotStarted, runner.PrepareFailedMessage
				}
			}
			if doc.PrepareProblem != "" {
				fail(exitError, doc.PrepareProblem)
				run.Problem = doc.notStarted()
				return
			}
			prefix := ""
			if len(insts) > 1 {
				prefix = fmt.Sprintf("[instance %d] ", in.Index)
			}
			p, stop := newInstanceProgress(stderr, progressOff, prefix, progressMu)
			defer stop()
			if o.reuse > 0 {
				run.Kept = true
			} else {
				if stale[k] {
					if err := l.recoverDown(ctx, o.downTimeout, hidden); err != nil {
						fail(pathErrorCode(err), "instance folder: "+err.Error())
						return
					}
				}
				code, why := l.startUp(ctx, o.upTimeout, hidden)
				if why != "" {
					fail(code, why)
					return
				}
			}
			written, err := lifecycle.ReadEnvFile(l.envFile)
			if err != nil {
				fail(exitError, "PROCTOR_ENV_FILE, as the up script left it: "+err.Error())
				return
			}
			b, err := readBinding(in.Text(scripts.binding))
			if err != nil {
				fail(exitInvalid, err.Error())
				return
			}
			run.Target, run.bound = b.Environment, true
			env := &runner.BindingEnv{Written: written}
			bound[k] = bindingVariables(in.Index, b, env)
			iopt := opt
			iopt.Instance = &in
			iopt.Progress = p
			iopt.Placed, iopt.Instances = placed, len(insts)
			iopt.Queue = queue
			iopt.Env = env
			rn, err := runner.New(ctx, rep.Config, queue.Files(), b, iopt)
			if err != nil {
				se := asSetupError(err)
				if se.Interrupted {
					fail(exitError, "")
					return
				}
				fail(runner.WorseExit(se.ExitCode, exitError), strings.Join(se.Msgs, "; "))
				return
			}
			defer rn.Close()
			if shared != nil {
				rn.SetReceived(shared.writer(in))
			}
			parts[k].Outcome = rn.Run(ctx)
			ran[k] = rn
			run.Specifications = ranIDs(rep, rn.Ran())
			stoppedPart(&parts[k], rn)
		})
	}
	wg.Wait()
	caught.Raise()
	if treeChange != "" {
		fmt.Fprintf(stderr, "proctor run: %s\n", safe(treeChange))
	}
	doc.finish(opt.Scrub)
	if ctx.Err() != nil {
		out.Aborted = true
		if out.ExitCode == exitOK {
			out.ExitCode, out.Result = exitError, resultName(exitError)
		}
	}
	if downFailed.Load() {
		out.DownFailed()
	}
	share.sayHowToShare(stderr, o.brief, o.instances, out)
	noteUnproven(stderr, o.reportTo.path, out.ExitCode, out.Selection != nil, out.Drivers)
	noteProofs(stderr, out.ExitCode, len(rep.Manifest.Proofs))
	return emit(func(w io.Writer, asJSON bool) int {
		return writeInstancesRun(w, stderr, asJSON, rep, out, doc, o.tree, inputs)
	})
}

func logJudged(ctx context.Context, out *runner.Outcome, treeChange string) {
	log := runlog.From(ctx)
	if out.ExitCode == exitOK {
		log.Info("run judged", "result", out.Result)
		return
	}
	for _, sc := range out.Scenarios {
		if sc.Result == runner.Pass {
			continue
		}
		message := sc.Message
		if sc.AppLogs != nil && sc.AppLogs.Message != "" {
			message = strings.TrimPrefix(message+"; the application's log: "+sc.AppLogs.Message, "; ")
		}
		log.Warn("scenario judged", "scenario", sc.ID, "table", sc.Table, "result", sc.Result, "reason", sc.Reason, "message", message)
	}
	log.Warn("run judged", "result", out.Result, "reason", out.Reason, "readiness", out.Readiness, "violations", out.Violations, "tree_change", treeChange)
}

func planQueue(units []runner.SpecFile, plan lifecycle.Plan, instances int) *runner.Queue {
	pick := func(idx []int) []runner.SpecFile {
		out := make([]runner.SpecFile, len(idx))
		for i, k := range idx {
			out[i] = units[k]
		}
		return out
	}
	queued := make([][]runner.SpecFile, len(plan.Units))
	for i, u := range plan.Units {
		queued[i] = pick(u)
	}
	return runner.NewQueue(pick(plan.First), queued, pick(plan.Last), instances)
}

func ranIDs(rep *integrity.Report, ran []runner.SpecFile) []string {
	ids := []string{}
	seen := map[string]bool{}
	for _, f := range ran {
		if !seen[f.Path] {
			seen[f.Path] = true
			ids = append(ids, rep.SpecIDs[f.Path])
		}
	}
	return ids
}

func stoppedPart(p *runner.Part, rn *runner.Runner) {
	if p.Stopped, p.StopMessage = rn.Stopped(); p.Stopped != "" {
		p.Code = runner.WorseExit(p.Code, exitError)
	}
}

func (doc *instancesDoc) finish(sh *runner.SharedScrub) {
	doc.PrepareProblem = sh.Clean(doc.PrepareProblem)
	doc.Prepare.finish(sh)
	for k := range doc.Runs {
		r := &doc.Runs[k]
		r.Problem = sh.Clean(r.Problem)
		for _, sr := range []*scriptRun{r.Recovered, r.Up, r.Down} {
			sr.finish(sh)
		}
	}
}

func runLogged(ctx context.Context, g *lifecycle.Group, path, workDir, logPath string, limit lifecycle.Limit, env []string) lifecycle.Script {
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|noFollow, 0o600)
	if err != nil {
		return lifecycle.Script{Path: path, ExitCode: -1, Error: "cannot open its log: " + err.Error()}
	}
	defer f.Close()
	return g.Run(ctx, path, workDir, nil, env, limit, f)
}

func writeInstancesRun(w, stderr io.Writer, asJSON bool, rep *integrity.Report, out *runner.Outcome, doc *instancesDoc, tree *treeState, inputs *runInputs) int {
	if asJSON {
		return writeLocalRunDoc(w, stderr, rep, out, tree, inputs, doc)
	}
	shown := *out
	if shown.Target == "" && !slices.ContainsFunc(doc.Runs, func(r instanceRun) bool { return r.bound }) {
		shown.Target = notStartedTarget
	}
	writeRunWith(w, rep, &shown, localMode, func(w io.Writer) { writeInstanceLines(w, doc) })
	return out.ExitCode
}

func (doc *instancesDoc) notStarted() string {
	if doc.Prepare == nil || doc.Prepare.OK() {
		return "not started, because " + doc.PrepareProblem
	}
	return "not started, because the prepare script " + doc.Prepare.Problem()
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
		line := fmt.Sprintf("instance %d (%s)", r.Index, safe(r.Name))
		if len(r.Specifications) > 0 {
			line += ": " + safe(strings.Join(r.Specifications, ", "))
		}
		if r.Recovered != nil {
			line += "; the last run here never ran down, so down ran first: " + scriptLine(&r.Recovered.Script)
		}
		if r.Up != nil {
			line += "; up " + scriptLine(&r.Up.Script)
		}
		switch {
		case r.Down != nil && r.Up != nil:
			line += ", down " + scriptLine(&r.Down.Script)
		case r.Down != nil:
			line += "; down " + scriptLine(&r.Down.Script)
		}
		switch {
		case r.Kept && r.Up == nil:
			line += "; " + reusedNote + "; left up"
		case r.Kept:
			line += "; kept up"
		}
		if len(r.left) > 0 {
			line += "; still running in up's process group, which Proctor no longer holds, so down must stop it: " + safe(strings.Join(r.left, ", "))
		}
		if r.Up == nil && doc.PrepareProblem != "" {
			line += "; " + doc.notStarted()
		}
		if len(r.LeftRunning) > 0 {
			line += "; stopped what up or down left running: " + safe(strings.Join(r.LeftRunning, ", "))
		}
		fmt.Fprintf(w, "Instance:        %s\n", line)
		if r.Problem != "" && (r.Up != nil || doc.PrepareProblem == "") {
			fmt.Fprintf(w, "%-17sinstance %d: %s\n", problemLabel(r.code), r.Index, safe(r.Problem))
		}
		for _, sr := range []*scriptRun{r.Recovered, r.Up, r.Down} {
			writeLogTail(w, sr)
		}
	}
}

func problemLabel(code int) string {
	switch code {
	case exitInvalid:
		return "INVALID"
	case exitIntegrity:
		return "INTEGRITY"
	}
	return "ERROR"
}

func writeLogTail(w io.Writer, s *scriptRun) {
	if s != nil {
		writeTail(w, "                 ", s.Log, s.LogTail)
	}
}

func writeTail(w io.Writer, indent, log string, lines []string) {
	switch {
	case lines == nil:
		return
	case len(lines) == 0:
		fmt.Fprintf(w, "%s%s is empty\n", indent, safe(filepath.Base(log)))
		return
	}
	fmt.Fprintf(w, "%sthe last %s of %s:\n", indent, plural.Count(len(lines), "line"), safe(filepath.Base(log)))
	for _, line := range lines {
		fmt.Fprintf(w, "%s  %s\n", indent, safe(line))
	}
}

func scriptLine(s *lifecycle.Script) string {
	if s.OK() {
		return "ok " + duration.Format(time.Duration(s.DurationMS)*time.Millisecond)
	}
	return safe(s.Problem())
}
