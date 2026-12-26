package commands

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/runner"
)

type verdictOptions struct {
	mode, commit      string
	runID, runAttempt string
	version, needs    string
	proofs            []string
	allowUnproven     []string
	protected         int
	github            bool
	set               func(name string) bool
}

var attemptPattern = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)

var runIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)

func newReportVerdictCmd(stdout, stderr io.Writer) *cobra.Command {
	var o verdictOptions
	cmd := &cobra.Command{
		Use:   "verdict REPORT",
		Short: "Accept or reject a saved JSON report as a pipeline's final gate",
		Long: `Accepts the report only when it is one JSON object, read from a regular file, that says the
run passed: the expected mode, result passed with exit code 0, not aborted, not a selection of
the scenarios, at least one scenario and every one PASS, with no step or count that says
otherwise, no violation or error, a list of the drivers that ran, every proof a
driver reports proven unless --allow-unproven names it, and in authoritative mode a verified
workflow identity for the tested commit, run and attempt the report names, the configuration,
time limits and variables the run was given, and no changed protected file that no CODEOWNERS
rule at the base gives an owner. In local mode the run must have started its own instances, not
reused one that env up kept up, and its working tree must have been the commit checked out, with
nothing added, when the run started and when its last scenario ended. The flags add what the
report must match. It prints every condition the report doesn't meet, as ::error:: lines when
GITHUB_ACTIONS is true. ACCEPTED names the commit, or says that a local report names none, names
each proof that --allow-unproven let through, says when protected changes still need an
approval that the verdict doesn't check, and counts the proof files whose proofs a local run
didn't settle, which only proctor prove does.
When every job in --needs that didn't succeed was cancelled, it says in one line that the run
was cancelled, without reading the report, and rejects it.

Exit codes: 0 accepted, 1 rejected, 3 a report that can't be read as one or a bad flag. See
docs/guides/ci-github.md.`,
		Example: `  proctor report verdict "$RUNNER_TEMP/report/report-$GITHUB_RUN_ATTEMPT.json" --github \
    --needs "$NEEDS" --proctor-version "$PROCTOR_VERSION"
  proctor report verdict report.json --mode local --commit "$(git rev-parse HEAD)"`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			o.set = cmd.Flags().Changed
			return exitWith(reportVerdict(o, args, stdout, stderr))
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.mode, "mode", authoritativeMode, "the mode the report must have: authoritative or local")
	f.StringVar(&o.commit, "commit", "", "the commit the report must have tested: provenance.tested_commit, or a local report's provenance.commit with a clean working tree")
	f.StringVar(&o.version, "proctor-version", "", "the Proctor version that must have written the report (provenance.proctor_version); a leading v is ignored")
	f.IntVar(&o.protected, "protected-changes", 0, "authoritative: the number of protected changes the report must count (summary.protected_changes), as a trusted job's proctor diff found them")
	f.StringVar(&o.needs, "needs", "", "GitHub Actions' needs context as JSON (${{ toJSON(needs) }}): every job in it must have succeeded")
	f.StringArrayVar(&o.proofs, "proof", nil, "a driver proof the report must hold at all, such as sandbox, or one driver's, as db/read_only; every proof a driver reports must be proven anyway; repeat for more")
	f.StringArrayVar(&o.allowUnproven, "allow-unproven", nil, "a proof that may be unproven, such as read_only, or one driver's, as containers/read_only, for a setup where nothing can prove it; a failed proof is never allowed; repeat for more")
	f.BoolVar(&o.github, "github", false, "take --commit from GITHUB_SHA and, in authoritative mode, require the report to come from this job's run and attempt, GITHUB_RUN_ID and GITHUB_RUN_ATTEMPT")
	return cmd
}

type verdictCheck struct {
	unmet    []string
	unproven []string
	head     string
}

func (v *verdictCheck) fail(format string, args ...any) {
	v.unmet = append(v.unmet, fmt.Sprintf(format, args...))
}

func reportVerdict(o verdictOptions, args []string, stdout, stderr io.Writer) int {
	refuse := func(format string, args ...any) int {
		fmt.Fprintf(stderr, "proctor report verdict: %s\n", safe(fmt.Sprintf(format, args...)))
		return exitInvalid
	}
	if len(args) != 1 {
		return refuse("give one JSON report, the one proctor run wrote with --report: proctor report verdict REPORT")
	}
	report := args[0]
	if o.mode != authoritativeMode && o.mode != "local" {
		return refuse("--mode %q: give authoritative or local", o.mode)
	}
	if o.github {
		if o.set("commit") {
			return refuse("--github takes --commit from the job's GITHUB_SHA; don't give both")
		}
		o.commit = os.Getenv("GITHUB_SHA")
		if o.commit == "" {
			return refuse("--github: GITHUB_SHA isn't set")
		}
		if o.mode == authoritativeMode {
			o.runID, o.runAttempt = os.Getenv("GITHUB_RUN_ID"), os.Getenv("GITHUB_RUN_ATTEMPT")
			if !runIDPattern.MatchString(o.runID) || !attemptPattern.MatchString(o.runAttempt) {
				return refuse("--github: GITHUB_RUN_ID %q and GITHUB_RUN_ATTEMPT %q must be positive whole numbers", o.runID, o.runAttempt)
			}
		}
	}
	if o.mode == "local" && o.set("protected-changes") {
		return refuse("--protected-changes is for --mode authoritative: a local report has no protected-change count")
	}
	if o.set("commit") || o.github {
		if !fullSHA.MatchString(o.commit) {
			return refuse("the commit %q isn't a full commit ID", o.commit)
		}
	}
	if o.set("proctor-version") && strings.TrimPrefix(o.version, "v") == "" {
		return refuse("--proctor-version needs a version")
	}
	for _, flag := range []struct {
		name string
		refs []string
	}{{"proof", o.proofs}, {"allow-unproven", o.allowUnproven}} {
		for _, p := range flag.refs {
			if !proofName.MatchString(p) {
				return refuse("--%s %q isn't a proof name, or a driver's name, / and a proof name: lower-case letters, digits and _, starting with a letter, such as sandbox, read_only or db/read_only", flag.name, p)
			}
		}
	}
	for _, r := range o.proofs {
		for _, a := range o.allowUnproven {
			rd, rn := proofRef(r)
			ad, an := proofRef(a)
			if rn == an && (rd == "" || ad == "" || rd == ad) {
				return refuse("--proof %s and --allow-unproven %s name the same proof: require it or allow it unproven, not both", r, a)
			}
		}
	}
	if o.set("protected-changes") && o.protected < 0 {
		return refuse("--protected-changes can't be negative")
	}
	v := &verdictCheck{}
	if o.set("needs") {
		var needs map[string]struct {
			Result *string `json:"result"`
		}
		if err := decodeOne([]byte(o.needs), &needs); err != nil || needs == nil {
			return refuse("--needs isn't GitHub's needs context as one JSON object, such as ${{ toJSON(needs) }}")
		}
		if len(needs) == 0 {
			return refuse("--needs names no job, so it checks nothing; give the verdict job a needs: list with the jobs that must succeed")
		}
		names := make([]string, 0, len(needs))
		for name := range needs {
			names = append(names, name)
		}
		sort.Strings(names)
		var cancelled []string
		for _, name := range names {
			r := needs[name].Result
			if r == nil {
				return refuse("--needs: the job %s has no result", name)
			}
			if *r != "success" {
				v.fail("the job %s didn't succeed: its result is %s; fix that job first", name, *r)
			}
			if *r == "cancelled" {
				cancelled = append(cancelled, name)
			}
		}
		if len(v.unmet) > 0 && len(cancelled) == len(v.unmet) {
			jobs := "the job " + cancelled[0] + " was"
			if len(cancelled) > 1 {
				jobs = "the jobs " + andList(cancelled) + " were"
			}
			line := fmt.Sprintf("REJECTED: this run was cancelled before it finished (%s cancelled), so it shows nothing; a newer run of the workflow, if one started, gives this commit's verdict (REP-13)", jobs)
			if os.Getenv("GITHUB_ACTIONS") == "true" {
				fmt.Fprintf(stdout, "::error title=Proctor verdict::%s\n", workflowEscape(safe(line)))
			} else {
				fmt.Fprintln(stdout, safe(line))
			}
			return exitFailed
		}
	}

	doc, code := readVerdictReport(report, v)
	if doc != nil {
		checkVerdict(o, doc, v)
	}
	if code == exitOK && len(v.unmet) > 0 {
		code = exitFailed
	}
	annotate := os.Getenv("GITHUB_ACTIONS") == "true"
	if code == exitOK {
		fmt.Fprintln(stdout, safe(acceptedLine(o, doc, v.unproven)))
		return exitOK
	}
	what := "REJECTED"
	if code == exitInvalid {
		what = "REJECTED: the report can't be read as one Proctor report"
	} else if v.head != "" {
		what = "REJECTED: " + v.head
	}
	fmt.Fprintf(stdout, "%s (%s, REP-13): %s\n", what, safe(report), plural.Count(len(v.unmet), "unmet condition"))
	for _, msg := range v.unmet {
		if annotate {
			fmt.Fprintf(stdout, "::error title=Proctor verdict::%s\n", workflowEscape(safe(msg)))
		} else {
			fmt.Fprintf(stdout, "  %s\n", safe(msg))
		}
	}
	return code
}

func countList(v any) int {
	l, _ := v.([]any)
	return len(l)
}

func workflowEscape(s string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(s)
}

func readVerdictReport(path string, v *verdictCheck) (map[string]any, int) {
	data, err := readRegularFile(path, maxReportBytes)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		v.fail("there is no report at %s: the run left none, so nothing shows it passed; check that the run step gave --report this path and ran", path)
		return nil, exitInvalid
	case err != nil:
		v.fail("the report can't be read: %v; give the verdict the JSON report the run wrote with --report", err)
		return nil, exitInvalid
	}
	var value any
	if err := decodeOne(data, &value); err != nil {
		v.fail("the report isn't one JSON object: %v; give the verdict the JSON report the run wrote with --report", err)
		return nil, exitInvalid
	}
	doc, ok := value.(map[string]any)
	if !ok {
		v.fail("the report isn't one JSON object: it is %s; give the verdict the JSON report the run wrote with --report", jsonKind(value))
		return nil, exitInvalid
	}
	return doc, exitOK
}

func str(m map[string]any, key string) (string, bool) {
	s, ok := m[key].(string)
	return s, ok
}

func obj(m map[string]any, key string) map[string]any {
	o, _ := m[key].(map[string]any)
	return o
}

func checkVerdict(o verdictOptions, doc map[string]any, v *verdictCheck) {
	mode, _ := str(doc, "mode")
	switch {
	case mode == rehearsalMode:
		v.fail("the report is a rehearsal (mode: rehearsal), which is never authoritative; run without --rehearse")
	case mode != o.mode && (mode == "local" || mode == authoritativeMode):
		v.fail("the report's mode is %q, not %s; run in mode %s, or give --mode %s to check a %s report", mode, o.mode, o.mode, mode, mode)
	case mode != o.mode:
		v.fail("the report's mode is %q, not %s; run in mode %s", mode, o.mode, o.mode)
	}
	notPass, ran := notPassing(doc)
	awaited := approvalAwaited(doc)
	if awaited != "" && !ran {
		v.head = "no scenario failed, and a code owner's approval is needed"
		v.fail("%s", approvalNeeded(awaited))
	}
	result, _ := str(doc, "result")
	ec, ecOK := doc["exit_code"].(float64)
	resultAt := len(v.unmet)
	switch reason, _ := str(doc, "reason"); reason {
	case runner.ReasonUnfinished:
		v.head = "the run was stopped before it ended"
		v.fail("the report is unfinished (reason: %s): it was written before the environment's down scripts ended, and nothing replaced it, so the run was stopped there; run again and let it end", reason)
	case runner.ReasonDownFailed:
		if len(notPass) == 0 {
			v.head = "every scenario passed, but the environment's down script failed"
		}
		v.fail("the environment's down script failed (reason: %s), so it may have left something behind; fix it, as instances.runs[].problem says, and run again", reason)
	}
	if a, present := doc["aborted"]; present && a != false {
		v.fail("the run was aborted (aborted: %s); run again and let it finish", valueShown(a))
	}
	if _, present := doc["selection"]; present {
		v.fail("the run is partial: it ran a selection of the scenarios (--only or --rerun-failed), not all of them; run every scenario")
	}
	for _, key := range []string{"violations", "errors"} {
		if list, ok := doc[key].([]any); ok && len(list) > 0 {
			v.fail("the report has %s in %s; fix each, as the run's output says, and run again", plural.Count(len(list), strings.TrimSuffix(key, "s")), key)
		} else if _, present := doc[key]; !ok && present {
			v.fail("the report's %s isn't a list; give the verdict the JSON report the run wrote with --report", key)
		}
	}
	if _, present := doc["violations"]; !present {
		v.fail("the report has no violations list, so nothing shows the run found none; give the verdict the JSON report the run wrote with --report")
	}
	scenarios, ok := doc["scenarios"].([]any)
	switch {
	case !ok:
		v.fail("the report has no scenarios list; give the verdict the JSON report the run wrote with --report")
	case len(scenarios) == 0:
		v.fail("the report has no scenarios, so it shows nothing passed; check that the manifest lists the specifications and the run selected them")
	case len(notPass) > 0:
		if ran {
			v.fail("%s didn't pass: %s; fix what failed, as docs/guides/failures.md describes, and run again", plural.Count(len(notPass), "scenario"), strings.Join(firstN(notPass, 10), ", "))
			break
		}
		if v.head == "" {
			v.head = "no scenario failed, but not every one ran"
		}
		fix := "fix what kept them from running, as docs/guides/failures.md describes, and run again"
		if awaited != "" {
			fix = "they run once it is approved"
		}
		v.fail("no scenario failed, but %s didn't run: %s; %s", plural.Count(len(notPass), "scenario"), strings.Join(firstN(notPass, 10), ", "), fix)
	}
	consistent := ecOK && (result == resultName(int(ec)) || result == partialResult && ec == exitOK)
	if (result != "passed" || !ecOK || ec != 0) && (!consistent || len(v.unmet) == resultAt) {
		msg := fmt.Sprintf("the run's result is %q with exit_code %s, not passed with 0", result, memberShown(doc, "exit_code"))
		if ecOK && ec == 0 {
			msg = fmt.Sprintf("the run's result is %q, not passed", result)
		}
		if result != partialResult && len(notPass) == 0 {
			msg += "; fix what the run's output reports, as docs/guides/failures.md describes, and run again"
		}
		v.unmet = slices.Insert(v.unmet, resultAt, msg)
	}
	checkScenarioEntries(doc, scenarios, v)
	if o.mode == "local" && mode == "local" {
		checkFreshInstances(doc, v)
	}
	checkProofs(o.proofs, o.allowUnproven, doc, v)
	checkSummary(doc, scenarios, v)
	if len(scenarios) > 0 && len(notPass) == 0 {
		checkAllPassed(doc, scenarios, v)
	}
	prov := obj(doc, "provenance")
	if prov == nil {
		v.fail("the report has no provenance; give the verdict the JSON report the run wrote with --report")
		return
	}
	if o.mode == authoritativeMode && mode == authoritativeMode {
		checkAuthoritativeVerdict(o, doc, prov, v)
	}
	if o.mode == "local" {
		named, present := prov["commit"]
		commit, _ := named.(string)
		switch {
		case present && !fullSHA.MatchString(commit):
			v.fail("the report's commit (provenance.commit) is %s, not a full commit ID, so it can't be tied to a commit; give the verdict the JSON report the run wrote with --report", textShown(named))
		case o.commit != "" && commit == "":
			v.fail("the report names no tested commit (provenance.commit), so it can't be tied to %s; run on a commit, in a Git checkout", o.commit)
		case o.commit != "" && commit != o.commit:
			v.fail("the report tested commit %s, not %s; give the verdict the report of the run on that commit", commit, o.commit)
		}
		if mode == "local" {
			if _, ok := wholeCount(doc["unsettled_proof_files"]); !ok {
				v.fail("the report's unsettled_proof_files is %s, not a count, so nothing shows whether the manifest lists proofs the run didn't settle; give the verdict the JSON report the run wrote with --report", countMember(doc, "unsettled_proof_files"))
			}
		}
		if prov["worktree_dirty"] != false {
			tested := "a commit"
			if commit != "" {
				tested = "commit " + commit
			}
			v.fail("the working tree had uncommitted changes or untracked files when the run started or when its last scenario ended, or couldn't be compared with its commit (provenance.worktree_dirty isn't false), so the report isn't for %s alone; commit them, or remove them or have a committed .gitignore file ignore them, and run again without changing the working tree meanwhile. When git status shows none, proctor run says on stderr what differs: a file that changed during the run, a .gitignore file that isn't committed, or a difference Git was told to hide, where git ls-files -v lists the files under skip-worktree (S), as in a sparse checkout, and assume-unchanged (a lower-case letter), and .git/info/ and .git/config can hold the other settings", tested)
		}
	}
	got, _ := str(prov, "proctor_version")
	if got == "" {
		v.fail("the report doesn't name the Proctor that wrote it (provenance.proctor_version); give the verdict the JSON report the run wrote with --report")
	}
	if o.set("proctor-version") {
		want := strings.TrimPrefix(o.version, "v")
		if got != want {
			v.fail("the report was written by Proctor %q, not %s; run with Proctor %s", got, want, want)
		}
	}
}

func checkSummary(doc map[string]any, scenarios []any, v *verdictCheck) {
	summary, ok := doc["summary"].(map[string]any)
	if !ok {
		v.fail("the report has no summary object, so nothing counts its scenarios; give the verdict the JSON report the run wrote with --report")
		return
	}
	n, ok := summary["scenarios"].(float64)
	switch {
	case !ok && summary["scenarios"] == nil:
		v.fail("the report's summary has no scenarios count (summary.scenarios), so nothing counts its scenarios; give the verdict the JSON report the run wrote with --report")
	case !ok:
		v.fail("the report's summary.scenarios is %s, not a number, so nothing counts its scenarios; give the verdict the JSON report the run wrote with --report", jsonKind(summary["scenarios"]))
	case scenarios != nil && n != float64(distinctScenarios(scenarios)):
		v.fail("the summary counts %v scenarios, but the report lists %s; give the verdict the JSON report the run wrote with --report", n, plural.Count(distinctScenarios(scenarios), "different scenario"))
	}
	list, ok := summary["integrity_violations"].([]any)
	_, present := summary["integrity_violations"]
	switch {
	case !present:
		v.fail("the report's summary has no integrity_violations, so nothing shows the run found none; give the verdict the JSON report the run wrote with --report")
	case !ok && summary["integrity_violations"] != nil:
		v.fail("the report's summary.integrity_violations isn't a list; give the verdict the JSON report the run wrote with --report")
	case len(list) > 0 && len(list) != countList(doc["violations"]):
		v.fail("the summary lists %s; fix each, as the run's output says, and run again", plural.Count(len(list), "integrity violation"))
	}
}

func checkAllPassed(doc map[string]any, scenarios []any, v *verdictCheck) {
	if list, ok := doc["drivers"].([]any); ok && len(list) == 0 {
		v.fail("every scenario is PASS, but the report's drivers list is empty, and each step runs on a driver; give the verdict the JSON report the run wrote with --report")
	}
	var wrong []string
	if summary, ok := doc["summary"].(map[string]any); ok {
		for _, key := range []string{"passed", "failed", "errors", "not_run"} {
			want := 0.0
			if key == "passed" {
				want = float64(distinctScenarios(scenarios))
			}
			if n, ok := summary[key].(float64); !ok || n != want {
				wrong = append(wrong, fmt.Sprintf("summary.%s is %s, not %s", key, memberShown(summary, key), countShown(want)))
			}
		}
		for _, key := range []string{"failed_ids", "errored_ids"} {
			if list, ok := summary[key].([]any); !ok || len(list) > 0 {
				wrong = append(wrong, fmt.Sprintf("summary.%s is %s, not an empty list", key, memberShown(summary, key)))
			}
		}
	}
	for i, s := range scenarios {
		sc, _ := s.(map[string]any)
		steps, _ := sc["steps"].([]any)
		if len(steps) == 0 {
			wrong = append(wrong, fmt.Sprintf("scenarios[%d] lists no steps", i))
		}
		for j, st := range steps {
			step, _ := st.(map[string]any)
			result, _ := str(step, "result")
			reason, _ := str(step, "reason")
			if result != string(runner.Pass) && (result != string(runner.NotRun) || reason != runner.ReasonCleanupNotNeeded) {
				wrong = append(wrong, fmt.Sprintf("scenarios[%d].steps[%d].result is %s", i, j, memberShown(step, "result")))
			}
		}
	}
	if len(wrong) > 0 {
		v.fail("every scenario is PASS, but the rest of the report doesn't agree: %s; give the verdict the JSON report the run wrote with --report", strings.Join(firstN(wrong, 10), ", "))
	}
}

func approvalAwaited(doc map[string]any) string {
	head, _ := str(doc, "approval_needed")
	if !fullSHA.MatchString(head) {
		return ""
	}
	return head
}

func notPassing(doc map[string]any) (notPass []string, ran bool) {
	scenarios, _ := doc["scenarios"].([]any)
	for _, s := range scenarios {
		sc, ok := s.(map[string]any)
		r, _ := str(sc, "result")
		if !ok || r == "PASS" {
			continue
		}
		ran = ran || r != string(runner.NotRun)
		id, _ := str(sc, "id")
		if t, _ := str(sc, "table"); t != "" {
			id = t + "/" + id
		}
		if reason, _ := str(sc, "reason"); reason == runner.ReasonOSNotListed {
			r += " (" + reason + ": its os doesn't list the system the run was on, so nothing shows it passes)"
		}
		notPass = append(notPass, fmt.Sprintf("%s %s", id, r))
	}
	return notPass, ran
}

func checkScenarioEntries(doc map[string]any, scenarios []any, v *verdictCheck) {
	runs := map[float64]bool{}
	if list, ok := obj(doc, "instances")["runs"].([]any); ok {
		for _, r := range list {
			if rm, ok := r.(map[string]any); ok {
				if i, ok := rm["index"].(float64); ok {
					runs[i] = true
				}
			}
		}
	}
	var shape, instance, twice []string
	named := 0
	seen := map[[4]string]bool{}
	for i, s := range scenarios {
		sc, ok := s.(map[string]any)
		spec, _ := str(sc, "specification")
		id, _ := str(sc, "id")
		table, tableOK := sc["table"].(string)
		if !ok || spec == "" || id == "" || (!tableOK && sc["table"] != nil) {
			shape = append(shape, fmt.Sprintf("scenarios[%d]", i))
			continue
		}
		at := ""
		if x, present := sc["instance"]; present {
			named++
			n, ok := x.(float64)
			if !ok || n < 1 || n != float64(int64(n)) || (len(runs) > 0 && !runs[n]) {
				instance = append(instance, fmt.Sprintf("scenarios[%d] (instance %s)", i, countShown(x)))
				continue
			}
			at = strconv.FormatInt(int64(n), 10)
		}
		key := [4]string{spec, table, id, at}
		if seen[key] {
			name := id
			if table != "" {
				name = table + "/" + id
			}
			twice = append(twice, fmt.Sprintf("scenarios[%d] (%s %s)", i, spec, name))
		}
		seen[key] = true
	}
	if len(shape) > 0 {
		v.fail("the report's %s: each must be an object with a non-empty id and specification, and a table given as a name; give the verdict the JSON report the run wrote with --report", strings.Join(firstN(shape, 10), ", "))
	}
	if len(instance) > 0 {
		v.fail("the report's %s: an instance must be a positive whole number that instances.runs lists; give the verdict the JSON report the run wrote with --report", strings.Join(firstN(instance, 10), ", "))
	}
	if named > 0 && named < len(scenarios)-len(shape) {
		v.fail("%d of the report's scenario entries name an instance and the rest don't, which no run writes; give the verdict the JSON report the run wrote with --report", named)
	}
	if len(twice) > 0 {
		v.fail("the report's %s repeat an earlier entry for the same instance, which no run writes; give the verdict the JSON report the run wrote with --report", strings.Join(firstN(twice, 10), ", "))
	}
}

func checkFreshInstances(doc map[string]any, v *verdictCheck) {
	runs, ok := obj(doc, "instances")["runs"].([]any)
	if !ok || len(runs) == 0 {
		v.fail("the report lists no instances (instances.runs), so nothing shows that the run started the instance it tested; give the verdict the JSON report the run wrote with --report")
		return
	}
	var kept, shape []string
	for i, r := range runs {
		run, ok := r.(map[string]any)
		if !ok {
			shape = append(shape, fmt.Sprintf("instances.runs[%d] is %s, not an object", i, jsonKind(r)))
			continue
		}
		k, present := run["kept"]
		reused, ok := k.(bool)
		switch {
		case reused:
			kept = append(kept, fmt.Sprintf("instances.runs[%d].kept", i))
			continue
		case !present:
			shape = append(shape, fmt.Sprintf("instances.runs[%d].kept is missing", i))
		case !ok:
			shape = append(shape, fmt.Sprintf("instances.runs[%d].kept is %s, not true or false", i, jsonKind(k)))
		}
		if !scriptPassed(run["up"]) {
			shape = append(shape, fmt.Sprintf("instances.runs[%d].up isn't a script that passed", i))
		}
	}
	if len(shape) > 0 {
		v.fail("the report's %s, so nothing shows that the run started the instance it tested; give the verdict the JSON report the run wrote with --report", strings.Join(firstN(shape, 10), ", "))
	}
	if len(kept) > 0 {
		v.fail("the run reused an instance that proctor env up kept up (%s), which may not be running the commit's code; run on a fresh instance, without --reuse-instance", strings.Join(firstN(kept, 10), ", "))
	}
}

func scriptPassed(v any) bool {
	script, _ := v.(map[string]any)
	if script["exit_code"] != float64(exitOK) {
		return false
	}
	for _, key := range []string{"error", "timed_out", "interrupted"} {
		if _, present := script[key]; present {
			return false
		}
	}
	return true
}

func distinctScenarios(scenarios []any) int {
	seen := map[[3]string]bool{}
	for _, s := range scenarios {
		sc, _ := s.(map[string]any)
		spec, _ := str(sc, "specification")
		table, _ := str(sc, "table")
		id, _ := str(sc, "id")
		seen[[3]string{spec, table, id}] = true
	}
	return len(seen)
}

var proofName = regexp.MustCompile(`^([a-z][a-z0-9_]{0,63}/)?[a-z][a-z0-9_]{0,63}$`)

func proofsAre(n int) string {
	if n == 1 {
		return "1 proof is"
	}
	return strconv.Itoa(n) + " proofs are"
}

func proofRef(ref string) (string, string) {
	if driver, name, ok := strings.Cut(ref, "/"); ok {
		return driver, name
	}
	return "", ref
}

func proofMatches(ref, driver, name string) bool {
	d, n := proofRef(ref)
	return n == name && (d == "" || d == driver)
}

func checkProofs(required, allowed []string, doc map[string]any, v *verdictCheck) {
	drivers, ok := doc["drivers"].([]any)
	_, present := doc["drivers"]
	switch {
	case !present:
		v.fail("the report has no drivers list, so nothing shows which proofs held; give the verdict the JSON report the run wrote with --report")
	case !ok:
		v.fail("the report's drivers isn't a list, so nothing shows which proofs held; give the verdict the JSON report the run wrote with --report")
	}
	var bad, unproven, why []string
	seen := map[string]int{}
	for i, d := range drivers {
		dm, ok := d.(map[string]any)
		if !ok {
			v.fail("the report's drivers[%d] isn't an object; give the verdict the JSON report the run wrote with --report", i)
			continue
		}
		dn, _ := str(dm, "name")
		if dn == "" {
			v.fail("the report's drivers[%d] has no name, so nothing shows whose proofs held; give the verdict the JSON report the run wrote with --report", i)
		}
		proofs, ok := dm["proofs"].([]any)
		if _, present := dm["proofs"]; !ok && present {
			v.fail("the report's proofs of the driver %q isn't a list, so nothing shows they held; give the verdict the JSON report the run wrote with --report", dn)
		}
		for j, p := range proofs {
			pm, ok := p.(map[string]any)
			if !ok {
				v.fail("the report's drivers[%d].proofs[%d] is %s, not an object, so nothing shows that proof held; give the verdict the JSON report the run wrote with --report", i, j, jsonKind(p))
				continue
			}
			name, _ := str(pm, "name")
			st, _ := str(pm, "status")
			for _, r := range required {
				if proofMatches(r, dn, name) {
					seen[r]++
				}
			}
			switch {
			case st == "proven":
			case st == "unproven" && slices.ContainsFunc(allowed, func(a string) bool { return proofMatches(a, dn, name) }):
				if ref := dn + "/" + name; !slices.Contains(v.unproven, ref) {
					v.unproven = append(v.unproven, ref)
				}
			case st == "unproven":
				unproven = append(unproven, dn+"/"+name)
				if detail, _ := str(pm, "detail"); detail != "" {
					why = append(why, dn+"/"+name+": "+detail)
				}
			default:
				bad = append(bad, fmt.Sprintf("%s/%s: %s", dn, name, st))
			}
		}
	}
	if len(unproven) > 0 {
		msg := fmt.Sprintf("%s unproven (%s), and every proof a driver reports must be proven", proofsAre(len(unproven)), strings.Join(firstN(unproven, 10), ", "))
		if len(why) > 0 {
			msg += "; the drivers say why: " + strings.Join(firstN(why, 10), "; ")
		}
		msg += fmt.Sprintf("; run with the setup that proves it where the driver says one can, or, where none can, allow it by name with --allow-unproven, as --allow-unproven %s", unproven[0])
		v.fail("%s", msg)
	}
	if len(bad) > 0 {
		v.fail("%s didn't hold (%s); a failed proof is never allowed: fix what it reports and run again", plural.Count(len(bad), "proof"), strings.Join(firstN(bad, 10), ", "))
	}
	for _, r := range required {
		if seen[r] > 0 {
			continue
		}
		if d, n := proofRef(r); d != "" {
			v.fail("--proof %s: the driver %s reports no proof %s, so nothing shows it held; check the driver's name in proctor.yaml, and run with the setup that gives the proof", r, d, n)
		} else {
			v.fail("--proof %s: no driver reports the proof %s, so nothing shows it held; run with the setup that gives it", r, n)
		}
	}
}

func checkAuthoritativeVerdict(o verdictOptions, doc, prov map[string]any, v *verdictCheck) {
	tested, _ := str(prov, "tested_commit")
	runID, runOK := str(prov, "ci_run_id")
	attempt, attemptOK := str(prov, "ci_run_attempt")
	if !fullSHA.MatchString(tested) {
		v.fail("the report's tested commit (provenance.tested_commit) is %q, not a full commit ID, so it can't be tied to a commit; give the verdict the JSON report the run wrote with --report", tested)
	}
	if base, _ := str(prov, "base"); !fullSHA.MatchString(base) {
		v.fail("the report's base (provenance.base) is %q, not a full commit ID, so nothing shows which commit its protected changes were found against; give the verdict the JSON report the run wrote with --report", base)
	}
	switch {
	case !runOK || !attemptOK:
		v.fail("the report's provenance.ci_run_id is %s and ci_run_attempt %s, not both strings, so it can't be tied to a workflow run; give the verdict the JSON report the run wrote with --report", jsonKind(prov["ci_run_id"]), jsonKind(prov["ci_run_attempt"]))
	case !runIDPattern.MatchString(runID) || !attemptPattern.MatchString(attempt):
		v.fail("the report's run %q attempt %q (provenance.ci_run_id and ci_run_attempt) aren't positive whole numbers, so it can't be tied to a workflow run; give the verdict the JSON report the run wrote with --report", runID, attempt)
	}
	ident := obj(obj(doc, "trust"), "workflow_identity")
	if ident == nil {
		v.fail("the report has no verified workflow identity (trust.workflow_identity), so the job's OIDC token didn't vouch for it; give the run's job permissions: id-token: write (MODE-03)")
	} else {
		if sha, _ := str(ident, "sha"); sha != tested {
			v.fail("the workflow identity is for commit %q, but the report's tested commit is %q; run on the commit the workflow ran for, GITHUB_SHA", sha, tested)
		}
		id, _ := str(ident, "run_id")
		at, _ := str(ident, "run_attempt")
		if runOK && attemptOK && (id != runID || at != attempt) {
			v.fail("the workflow identity is for run %q attempt %q, but the report's provenance says run %q attempt %q; leave GITHUB_RUN_ID and GITHUB_RUN_ATTEMPT as GitHub sets them", id, at, runID, attempt)
		}
	}
	if o.commit != "" && tested != o.commit {
		v.fail("the report tested commit %q, not %s; give the verdict the report of the run on that commit", tested, o.commit)
	}
	if o.runID != "" && (runID != o.runID || attempt != o.runAttempt) {
		v.fail("the report comes from run %q attempt %q, not run %s attempt %s; give the verdict the report of this job's run and attempt", runID, attempt, o.runID, o.runAttempt)
	}
	summary := obj(doc, "summary")
	if n, ok := wholeCount(summary["protected_changes"]); !ok {
		v.fail("the report's summary.protected_changes is %s, not a count, so nothing shows how many protected changes need a code owner's approval; give the verdict the JSON report the run wrote with --report", countMember(summary, "protected_changes"))
	} else if o.set("protected-changes") && n != o.protected {
		v.fail("the report counts %s (summary.protected_changes), not the %d the trusted job found between the commits; give the verdict the report of the run on the same base and tested commit", plural.Count(n, "protected change"), o.protected)
	}
	checkInputs(prov, v)
	checkOwnerless(doc, v)
	checkSuppressionsApproved(doc, prov, v)
}

func checkInputs(prov map[string]any, v *verdictCheck) {
	if config, _ := str(prov, "config"); config == "" {
		v.fail("the report doesn't name the configuration it ran (provenance.config), so nothing shows which suite passed; run with a Proctor that writes it")
	}
	inputs := obj(prov, "inputs")
	if inputs == nil {
		v.fail("the report doesn't record the variables and time limits the run was given (provenance.inputs), which can change its result; run with a Proctor that writes them")
		return
	}
	var bad []string
	limits := obj(inputs, "time_limits")
	for _, name := range timeLimitNames {
		text, _ := str(limits, name)
		if d, err := duration.Parse(text); err != nil || d <= 0 {
			bad = append(bad, "time_limits."+name)
		}
	}
	for _, key := range []string{"environment_vars", "proctor_environment"} {
		states, ok := inputs[key].(map[string]any)
		if !ok {
			bad = append(bad, key)
			continue
		}
		if key == "proctor_environment" {
			for _, name := range authoritativeNames {
				if _, given := states[name]; !given {
					bad = append(bad, key+"."+name)
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(states)) {
			if state, _ := str(states, name); !variableStates[state] {
				bad = append(bad, key+"."+name)
			}
		}
	}
	bound, ok := inputs["binding_variables"].([]any)
	if !ok {
		bad = append(bad, "binding_variables")
	}
	for i, b := range bound {
		bv, _ := b.(map[string]any)
		name, _ := str(bv, "name")
		from, _ := str(bv, "from")
		state, _ := str(bv, "state")
		instance, _ := bv["instance"].(float64)
		key, _ := str(bv, "binding_key")
		if (name == "") == (key == "") || instance < 1 || instance != math.Trunc(instance) || from != fromEnvFile && from != fromProctor || !variableStates[state] {
			bad = append(bad, fmt.Sprintf("binding_variables[%d]", i))
		}
	}
	if len(bad) > 0 {
		v.fail("the report's provenance.inputs lacks a value, or holds one no run writes, at %s, so it doesn't show what the run was given; give the verdict the JSON report the run wrote with --report", strings.Join(firstN(bad, 10), ", "))
	}
}

func wholeCount(v any) (int, bool) {
	n, ok := v.(float64)
	if !ok || n < 0 || n != float64(int(n)) {
		return 0, false
	}
	return int(n), true
}

func countMember(m map[string]any, key string) string {
	v, present := m[key]
	if !present {
		return "missing"
	}
	return countShown(v)
}

func countShown(v any) string {
	if n, ok := v.(float64); ok {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	return jsonKind(v)
}

func checkOwnerless(doc map[string]any, v *verdictCheck) {
	list, ok := obj(doc, "trust")["unowned_protected_changes"].([]any)
	if !ok {
		v.fail("the report doesn't list the changed protected files that no CODEOWNERS rule gives an owner (trust.unowned_protected_changes), so nothing shows a code owner had to review the change (INT-25); run with a Proctor that writes it")
		return
	}
	if len(list) == 0 {
		return
	}
	var paths []string
	for _, p := range list {
		if s, ok := p.(string); ok {
			paths = append(paths, s)
		}
	}
	v.fail("the change modifies, adds or removes %s that no rule in the base commit's CODEOWNERS gives an owner (trust.unowned_protected_changes: %s; INT-25), so GitHub merges it without a code owner's review; on the base branch first, add a CODEOWNERS rule with an owner that covers each protected file, and run again", plural.Count(len(list), "protected file"), strings.Join(firstN(paths, 10), ", "))
}

func checkSuppressionsApproved(doc, prov map[string]any, v *verdictCheck) {
	list, ok := obj(doc, "trust")["suppressions_added"].([]any)
	if !ok {
		v.fail("the report doesn't list the suppressions the change adds in application code (trust.suppressions_added), so nothing shows a code owner approved each one (INT-26); run with a Proctor that writes it")
		return
	}
	if len(list) == 0 {
		return
	}
	head, _ := str(prov, "pr_head")
	if head == "" {
		head, _ = str(prov, "tested_commit")
	}
	if approved, _ := str(obj(doc, "trust"), "approved_head"); approved == "" || approved != head {
		v.fail("the change adds %s in application code (trust.suppressions_added; INT-26), and the report doesn't show that a code owner approved head %q (trust.approved_head); have a code owner approve it, then run the trusted job again with --approved-head", plural.Count(len(list), "suppression"), head)
	}
}

func firstN(list []string, n int) []string {
	if len(list) <= n {
		return list
	}
	return append(append([]string(nil), list[:n]...), fmt.Sprintf("and %d more", len(list)-n))
}

func acceptedLine(o verdictOptions, doc map[string]any, unproven []string) string {
	prov := obj(doc, "provenance")
	version, _ := str(prov, "proctor_version")
	scenarios, _ := doc["scenarios"].([]any)
	line := fmt.Sprintf("ACCEPTED: a passing %s report, %s, Proctor %s", o.mode, plural.Count(distinctScenarios(scenarios), "scenario"), version)
	if o.mode == authoritativeMode {
		tested, _ := str(prov, "tested_commit")
		base, _ := str(prov, "base")
		runID, _ := str(prov, "ci_run_id")
		attempt, _ := str(prov, "ci_run_attempt")
		line += fmt.Sprintf(", tested %s, base %s, run %s attempt %s", tested, base, runID, attempt)
	} else if c, _ := str(prov, "commit"); c != "" {
		line += ", commit " + c
	} else {
		line += ", and it names no commit"
	}
	if n, ok := obj(doc, "summary")["protected_changes"].(float64); ok {
		line += ", " + plural.Count(int(n), "protected change")
		if n > 0 {
			line += ", and this verdict doesn't check that a code owner approved " + plural.Word(int(n), "it", "them")
		}
	}
	if len(unproven) > 0 {
		line += fmt.Sprintf("; unproven, let through by --allow-unproven: %s", strings.Join(unproven, ", "))
	}
	if n, _ := wholeCount(doc["unsettled_proof_files"]); n > 0 {
		line += fmt.Sprintf("; the manifest lists %s, whose proofs this run didn't settle: run proctor prove", plural.Count(n, "proof file"))
	}
	return line
}

func memberShown(m map[string]any, key string) string {
	v, present := m[key]
	if !present {
		return "missing"
	}
	return valueShown(v)
}

func valueShown(v any) string {
	switch x := v.(type) {
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return countShown(x)
	}
	return textShown(v)
}

func textShown(v any) string {
	if s, ok := v.(string); ok {
		return strconv.Quote(s)
	}
	return jsonKind(v)
}

func jsonKind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case []any:
		return "an array"
	case map[string]any:
		return "an object"
	case string:
		return "a string"
	case float64:
		return "a number"
	case bool:
		return "a boolean"
	}
	return "not an object"
}
