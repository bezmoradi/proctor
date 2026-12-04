package commands

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

type verdictOptions struct {
	report, mode, commit string
	runID, runAttempt    string
	version, needs       string
	proofs               []string
	protected            int
	github               bool
	set                  func(name string) bool
}

var attemptPattern = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)

var runIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)

func newReportVerdictCmd(stdout, stderr io.Writer) *cobra.Command {
	var o verdictOptions
	cmd := &cobra.Command{
		Use:   "verdict",
		Short: "Accept or reject a saved JSON report as a pipeline's final gate: a passing, complete run of the expected mode, commit, run, attempt and version",
		Long: `Accepts the report only when it is one JSON object, read from a regular file, that says the run
passed: the expected mode, result passed with exit code 0, not aborted, not a selection of the
scenarios, at least one scenario and every one PASS, no violation or error, and in authoritative
mode a verified workflow identity for the tested commit, run and attempt the report names, and no
changed protected file that no CODEOWNERS rule at the base gives an owner. The
flags add what the report must match. It prints every condition the report doesn't meet, as
::error:: lines when GITHUB_ACTIONS is true.

Exit codes: 0 accepted, 1 rejected, 3 a report that can't be read as one or a bad flag.
See docs/guides/ci-github.md.`,
		Example: `  proctor report verdict --report "$RUNNER_TEMP/report/report-$GITHUB_RUN_ATTEMPT.json" --github --needs "$NEEDS" --proctor-version "$PROCTOR_VERSION"
  proctor report verdict --mode local --report report.json --commit "$(git rev-parse HEAD)"`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			o.set = cmd.Flags().Changed
			return exitWith(reportVerdict(o, stdout, stderr))
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.report, "report", "", "the JSON report proctor run wrote (required)")
	f.StringVar(&o.mode, "mode", authoritativeMode, "the mode the report must have: authoritative or local")
	f.StringVar(&o.commit, "commit", "", "the commit the report must have tested: provenance.tested_commit, or a local report's provenance.commit with a clean working tree")
	f.StringVar(&o.runID, "run-id", "", "authoritative: the CI run the report must come from (provenance.ci_run_id)")
	f.StringVar(&o.runAttempt, "run-attempt", "", "authoritative: the attempt of that run the report must come from (provenance.ci_run_attempt)")
	f.StringVar(&o.version, "proctor-version", "", "the Proctor version that must have written the report (provenance.proctor_version); a leading v is ignored")
	f.IntVar(&o.protected, "protected-changes", 0, "authoritative: the number of protected changes the report must count (summary.protected_changes), as a trusted job's proctor diff found them")
	f.StringVar(&o.needs, "needs", "", "GitHub Actions' needs context as JSON (${{ toJSON(needs) }}): every job in it must have succeeded")
	f.StringArrayVar(&o.proofs, "proof", nil, "a driver proof the report must hold, such as sandbox or read_only, or one driver's, as db/read_only: at least one driver reports it, and every proof of that name, one for each connection included, is proven; repeat for more")
	f.BoolVar(&o.github, "github", false, "take --commit from GITHUB_SHA and, in authoritative mode, --run-id and --run-attempt from GITHUB_RUN_ID and GITHUB_RUN_ATTEMPT")
	return cmd
}

type verdictCheck struct {
	unmet []string
}

func (v *verdictCheck) fail(format string, args ...any) {
	v.unmet = append(v.unmet, fmt.Sprintf(format, args...))
}

func reportVerdict(o verdictOptions, stdout, stderr io.Writer) int {
	refuse := func(format string, args ...any) int {
		fmt.Fprintf(stderr, "proctor report verdict: %s\n", safe(fmt.Sprintf(format, args...)))
		return exitInvalid
	}
	if o.report == "" {
		return refuse("--report is required")
	}
	if o.mode != authoritativeMode && o.mode != "local" {
		return refuse("--mode %q: give authoritative or local", o.mode)
	}
	if o.github {
		for _, name := range []string{"commit", "run-id", "run-attempt"} {
			if o.set(name) {
				return refuse("--github takes --%s from the job's GITHUB_ variables; don't give both", name)
			}
		}
		o.commit = os.Getenv("GITHUB_SHA")
		if o.commit == "" {
			return refuse("--github: GITHUB_SHA isn't set")
		}
		if o.mode == authoritativeMode {
			o.runID, o.runAttempt = os.Getenv("GITHUB_RUN_ID"), os.Getenv("GITHUB_RUN_ATTEMPT")
			if o.runID == "" || o.runAttempt == "" {
				return refuse("--github: GITHUB_RUN_ID and GITHUB_RUN_ATTEMPT must be set")
			}
		}
	}
	if o.mode == "local" {
		for _, name := range []string{"run-id", "run-attempt", "protected-changes"} {
			if o.set(name) {
				return refuse("--%s is for --mode authoritative: a local report has no %s", name, map[string]string{"run-id": "CI run", "run-attempt": "CI run", "protected-changes": "protected-change count"}[name])
			}
		}
	}
	if o.set("commit") || o.github {
		if !fullSHA.MatchString(o.commit) {
			return refuse("the commit %q isn't a full commit ID", o.commit)
		}
	}
	if (o.runID != "") != (o.runAttempt != "") {
		return refuse("give --run-id and --run-attempt together")
	}
	if o.runID != "" && (!runIDPattern.MatchString(o.runID) || !attemptPattern.MatchString(o.runAttempt)) {
		return refuse("--run-id %q and --run-attempt %q must be positive whole numbers", o.runID, o.runAttempt)
	}
	if o.set("proctor-version") && strings.TrimPrefix(o.version, "v") == "" {
		return refuse("--proctor-version needs a version")
	}
	for _, p := range o.proofs {
		if !proofName.MatchString(p) {
			return refuse("--proof %q isn't a proof name, or a driver's name, / and a proof name: lower-case letters, digits and _, starting with a letter, such as sandbox, read_only or db/read_only", p)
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
		names := make([]string, 0, len(needs))
		for name := range needs {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			r := needs[name].Result
			if r == nil {
				return refuse("--needs: the job %s has no result", name)
			}
			if *r != "success" {
				v.fail("the job %s didn't succeed: its result is %s; fix that job first", name, *r)
			}
		}
	}

	doc, code := readVerdictReport(o.report, v)
	if doc != nil {
		checkVerdict(o, doc, v)
	}
	if code == exitOK && len(v.unmet) > 0 {
		code = exitFailed
	}
	annotate := os.Getenv("GITHUB_ACTIONS") == "true"
	if code == exitOK {
		fmt.Fprintln(stdout, safe(acceptedLine(o, doc)))
		return exitOK
	}
	what := "REJECTED"
	if code == exitInvalid {
		what = "REJECTED: the report can't be read as one Proctor report"
	}
	fmt.Fprintf(stdout, "%s (%s, REP-13): %s\n", what, safe(o.report), countOf(len(v.unmet), "unmet condition"))
	for _, msg := range v.unmet {
		if annotate {
			fmt.Fprintf(stdout, "::error title=Proctor verdict::%s\n", workflowEscape(safe(msg)))
		} else {
			fmt.Fprintf(stdout, "  %s\n", safe(msg))
		}
	}
	return code
}

func countOf(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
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
	case mode != o.mode:
		v.fail("the report's mode is %q, not %s; run in mode %s", mode, o.mode, o.mode)
	}
	result, _ := str(doc, "result")
	if result != "passed" {
		v.fail("the run's result is %q, not passed; fix what failed, as docs/guides/failures.md describes, and run again", result)
	}
	if ec, ok := doc["exit_code"].(float64); !ok || ec != 0 {
		v.fail("the run's exit_code is %v, not 0; fix what failed, as docs/guides/failures.md describes, and run again", doc["exit_code"])
	}
	if a, present := doc["aborted"]; present && a != false {
		v.fail("the run was aborted (aborted: %v); run again and let it finish", a)
	}
	if _, present := doc["selection"]; present {
		v.fail("the run is partial: it ran a selection of the scenarios (--only or --rerun-failed), not all of them; run every scenario")
	}
	for _, key := range []string{"violations", "errors"} {
		if list, ok := doc[key].([]any); ok && len(list) > 0 {
			v.fail("the report has %s in %s; fix each, as the run's output says, and run again", countOf(len(list), strings.TrimSuffix(key, "s")), key)
		} else if !ok && doc[key] != nil {
			v.fail("the report's %s isn't a list; give the verdict the JSON report the run wrote with --report", key)
		}
	}
	scenarios, ok := doc["scenarios"].([]any)
	switch {
	case !ok:
		v.fail("the report has no scenarios list; give the verdict the JSON report the run wrote with --report")
	case len(scenarios) == 0:
		v.fail("the report has no scenarios, so it shows nothing passed; check that the manifest lists the specifications and the run selected them")
	default:
		var notPass []string
		for _, s := range scenarios {
			sc, _ := s.(map[string]any)
			r, _ := str(sc, "result")
			if r == "PASS" {
				continue
			}
			id, _ := str(sc, "id")
			if t, _ := str(sc, "table"); t != "" {
				id = t + "/" + id
			}
			notPass = append(notPass, fmt.Sprintf("%s %s", id, r))
		}
		if len(notPass) > 0 {
			v.fail("%s didn't pass: %s; fix what failed, as docs/guides/failures.md describes, and run again", countOf(len(notPass), "scenario"), strings.Join(firstN(notPass, 10), ", "))
		}
	}
	checkProofs(o.proofs, doc, v)
	summary := obj(doc, "summary")
	if n, ok := summary["scenarios"].(float64); ok && scenarios != nil && int(n) != len(scenarios) {
		v.fail("the summary counts %v scenarios, but the report lists %d; give the verdict the JSON report the run wrote with --report", n, len(scenarios))
	}
	if list, ok := summary["integrity_violations"].([]any); ok && len(list) > 0 {
		v.fail("the summary lists %s; fix each, as the run's output says, and run again", countOf(len(list), "integrity violation"))
	}
	prov := obj(doc, "provenance")
	if prov == nil {
		v.fail("the report has no provenance; give the verdict the JSON report the run wrote with --report")
		return
	}
	if o.mode == authoritativeMode && mode == authoritativeMode {
		checkAuthoritativeVerdict(o, doc, prov, v)
	}
	if o.mode == "local" && o.commit != "" {
		commit, _ := str(prov, "commit")
		switch {
		case commit == "":
			v.fail("the report names no tested commit (provenance.commit), so it can't be tied to %s; run on a commit, in a Git checkout", o.commit)
		case commit != o.commit:
			v.fail("the report tested commit %s, not %s; give the verdict the report of the run on that commit", commit, o.commit)
		}
		if d, ok := prov["worktree_dirty"].(bool); !ok || d {
			v.fail("the working tree had uncommitted changes or untracked files when the run started (provenance.worktree_dirty isn't false), so the report isn't for commit %s alone; run from a clean checkout of it", o.commit)
		}
	}
	if o.set("proctor-version") {
		want := strings.TrimPrefix(o.version, "v")
		if got, _ := str(prov, "proctor_version"); got != want {
			v.fail("the report was written by Proctor %q, not %s; run with Proctor %s", got, want, want)
		}
	}
}

var proofName = regexp.MustCompile(`^([a-z][a-z0-9_]{0,63}/)?[a-z][a-z0-9_]{0,63}$`)

func checkProofs(names []string, doc map[string]any, v *verdictCheck) {
	drivers, _ := doc["drivers"].([]any)
	for _, want := range names {
		driver, name, scoped := strings.Cut(want, "/")
		if !scoped {
			driver, name = "", want
		}
		seen := 0
		var bad []string
		for _, d := range drivers {
			dm, _ := d.(map[string]any)
			if dn, _ := str(dm, "name"); driver != "" && dn != driver {
				continue
			}
			proofs, _ := dm["proofs"].([]any)
			for _, p := range proofs {
				pm, _ := p.(map[string]any)
				if n, _ := str(pm, "name"); n != name {
					continue
				}
				seen++
				if st, _ := str(pm, "status"); st != "proven" {
					dn, _ := str(dm, "name")
					bad = append(bad, fmt.Sprintf("%s: %s", dn, st))
				}
			}
		}
		switch {
		case seen == 0 && driver != "":
			v.fail("the driver %s reports no proof %s, so nothing shows it held; check the driver's name in proctor.yaml, and run with the setup that gives the proof", driver, name)
		case seen == 0:
			v.fail("no driver reports the proof %s, so nothing shows it held; run with the setup that gives it, such as proctor-sandbox from the same release for sandbox", name)
		case len(bad) > 0:
			v.fail("the proof %s isn't proven in %d of the %d places the report gives it (%s); run with the setup that gives it, such as proctor-sandbox from the same release for sandbox, or a read-only role for read_only, or name the driver it must hold for, as --proof <driver>/%s", want, len(bad), seen, strings.Join(bad, ", "), name)
		}
	}
}

func checkAuthoritativeVerdict(o verdictOptions, doc, prov map[string]any, v *verdictCheck) {
	tested, _ := str(prov, "tested_commit")
	runID, _ := str(prov, "ci_run_id")
	attempt, _ := str(prov, "ci_run_attempt")
	ident := obj(obj(doc, "trust"), "workflow_identity")
	if ident == nil {
		v.fail("the report has no verified workflow identity (trust.workflow_identity), so the job's OIDC token didn't vouch for it; give the run's job permissions: id-token: write (MODE-03)")
	} else {
		if sha, _ := str(ident, "sha"); sha != tested {
			v.fail("the workflow identity is for commit %q, but the report's tested commit is %q; run on the commit the workflow ran for, GITHUB_SHA", sha, tested)
		}
		id, _ := str(ident, "run_id")
		at, _ := str(ident, "run_attempt")
		if id != runID || at != attempt {
			v.fail("the workflow identity is for run %q attempt %q, but the report's provenance says run %q attempt %q; leave GITHUB_RUN_ID and GITHUB_RUN_ATTEMPT as GitHub sets them", id, at, runID, attempt)
		}
	}
	if o.commit != "" && tested != o.commit {
		v.fail("the report tested commit %q, not %s; give the verdict the report of the run on that commit", tested, o.commit)
	}
	if o.runID != "" && (runID != o.runID || attempt != o.runAttempt) {
		v.fail("the report comes from run %q attempt %q, not run %s attempt %s; give the verdict the report of this run and attempt", runID, attempt, o.runID, o.runAttempt)
	}
	checkOwnerless(doc, v)
	if o.set("protected-changes") {
		n, ok := obj(doc, "summary")["protected_changes"].(float64)
		if !ok || n != float64(o.protected) {
			v.fail("the report counts %v protected changes (summary.protected_changes), not the %d the trusted job found between the commits; give the verdict the report of the run on the same base and tested commit", obj(doc, "summary")["protected_changes"], o.protected)
		}
	}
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
	v.fail("the change modifies, adds or removes %s that no rule in the base commit's CODEOWNERS gives an owner (trust.unowned_protected_changes: %s; INT-25), so GitHub merges it without a code owner's review; on the base branch first, add a CODEOWNERS rule with an owner that covers each protected file, and run again", countOf(len(list), "protected file"), strings.Join(firstN(paths, 10), ", "))
}

func firstN(list []string, n int) []string {
	if len(list) <= n {
		return list
	}
	return append(append([]string(nil), list[:n]...), fmt.Sprintf("and %d more", len(list)-n))
}

func acceptedLine(o verdictOptions, doc map[string]any) string {
	prov := obj(doc, "provenance")
	version, _ := str(prov, "proctor_version")
	scenarios, _ := doc["scenarios"].([]any)
	line := fmt.Sprintf("ACCEPTED: a passing %s report, %s, Proctor %s", o.mode, countOf(len(scenarios), "scenario"), version)
	if o.mode == authoritativeMode {
		tested, _ := str(prov, "tested_commit")
		base, _ := str(prov, "base")
		runID, _ := str(prov, "ci_run_id")
		attempt, _ := str(prov, "ci_run_attempt")
		line += fmt.Sprintf(", tested %s, base %s, run %s attempt %s", tested, base, runID, attempt)
	} else if c, _ := str(prov, "commit"); c != "" {
		line += ", commit " + c
	}
	if s := obj(doc, "summary"); s != nil {
		if n, ok := s["protected_changes"].(float64); ok {
			line += fmt.Sprintf(", %v protected changes", n)
		}
	}
	return line
}

func jsonKind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case []any:
		return "an array"
	case string:
		return "a string"
	case float64:
		return "a number"
	case bool:
		return "a boolean"
	}
	return "not an object"
}
