package commands

import (
	"encoding/json"
	"fmt"
	"io"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/runner"
)

func resultName(code int) string {
	switch code {
	case exitOK:
		return "passed"
	case exitFailed:
		return "failed"
	case exitError:
		return "error"
	case exitInvalid:
		return "invalid"
	default:
		return "integrity_violation"
	}
}

type driverCheck struct {
	drivers      []runner.DriverInfo
	setup        *runner.SetupError
	outsideGit   bool
	stopped      *runner.Outcome
	requiresNote bool
	osNote       string
	notes        []string
	selection    *runner.Selection
}

type platform struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
	CPUs int    `json:"cpus"`
}

func thisPlatform() platform {
	return platform{OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: runtime.GOMAXPROCS(0)}
}

func (p platform) String() string {
	return p.OS + "/" + p.Arch + ", " + plural.Count(p.CPUs, "CPU")
}

const localMode = "local, non-authoritative"

const (
	unnamedTarget    = "unnamed (the binding gives no environment)"
	notStartedTarget = "(not started)"
)

var localTrust = map[string]any{"authoritative": false, "reason": "local mode reads the working tree; the result is not evidence for a commit"}

func addStopped(doc map[string]any, out *runner.Outcome) {
	doc["trust"] = localTrust
	doc["summary"] = out.Summary
	doc["scenarios"] = out.Scenarios
	if len(out.Tables) > 0 {
		doc["tables"] = out.Tables
	}
}

const outsideGitNote = "not a Git repository: the folder was read as it is"

func writeJSON(w, stderr io.Writer, command string, v any, code int) int {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		if unwritten(w) {
			return code
		}
		fmt.Fprintf(stderr, "%s: writing the JSON output: %s\n", command, safe(err.Error()))
		return runner.WorseExit(code, exitError)
	}
	return code
}

func write(w, stderr io.Writer, asJSON bool, title string, r *integrity.Report, dc *driverCheck, code int, result string) int {
	if dc == nil {
		dc = &driverCheck{}
	}
	var errs []string
	if dc.setup != nil {
		errs = dc.setup.Msgs
	}
	if asJSON {
		doc := map[string]any{"result": result, "exit_code": code, "mode": "local", "report": r}
		if dc.drivers != nil {
			doc["drivers"] = dc.drivers
		}
		if dc.setup != nil {
			doc["errors"] = errs
		}
		if dc.outsideGit {
			doc["git"] = false
			doc["note"] = outsideGitNote
		}
		if dc.osNote != "" {
			doc["os_note"] = dc.osNote
		}
		if len(dc.notes) > 0 {
			doc["notes"] = dc.notes
		}
		if dc.selection != nil {
			doc["selection"] = dc.selection
		}
		if dc.stopped != nil {
			addStopped(doc, dc.stopped)
		}
		return writeJSON(w, stderr, "proctor "+strings.ToLower(title), doc, code)
	}
	fmt.Fprintf(w, "PROCTOR %s  (local, non-authoritative)\n\n", title)
	if r.Commit != "" {
		fmt.Fprintf(w, "Commit:          %s\n", safe(r.Commit))
	}
	fmt.Fprintf(w, "Configuration:   %s\n", safe(r.ConfigPath))
	if dc.outsideGit {
		fmt.Fprintf(w, "Note:            %s\n", outsideGitNote)
	}
	writeDrivers(w, dc.drivers)
	fmt.Fprintf(w, "Specifications:  %d   Scenarios: %d   Unlisted: %d\n", len(r.Specs), len(r.ScenarioIDs), len(r.Unlisted))
	mode := localMode + selectedNote(dc.selection)
	if dc.selection != nil {
		what := "the drivers checked the steps of no other one"
		if title == "RUN" {
			what = "the drivers checked only these, with the other rows of their tables"
		}
		writeSelection(w, dc.selection, what)
	}
	warnings := r.Warnings
	if title != "VALIDATE" {
		warnings = nil
	}
	if len(warnings) > 0 {
		fmt.Fprintln(w)
	}
	for _, f := range warnings {
		loc := f.Path
		if loc != "" {
			loc += ": "
		}
		fmt.Fprintf(w, "WARNING   %-7s %s%s\n", safe(f.Rule), safe(loc), safe(f.Message))
	}
	if len(r.Findings)+len(errs) > 0 {
		fmt.Fprintln(w)
	}
	notes := writeFindings(w, r.Findings)
	for _, m := range errs {
		fmt.Fprintf(w, "%s %s\n", setupLabel(dc.setup.ExitCode), safe(m))
	}
	writeDriverRestarts(w, dc.drivers)
	writeShutdownProblems(w, dc.drivers)
	for _, n := range notes {
		fmt.Fprintf(w, "\nNote: %s\n", safe(n))
	}
	if dc.osNote != "" {
		fmt.Fprintf(w, "\nNote: %s\n", dc.osNote)
	}
	for _, n := range dc.notes {
		fmt.Fprintf(w, "\nNote: %s\n", safe(n))
	}
	writeRequiresBlock(w, r)
	if dc.requiresNote {
		writeRequiresNote(w, r)
	}
	if dc.setup != nil {
		fmt.Fprintln(w, "\nThe drivers didn't check the steps, so the specifications are only partly validated.")
	}
	fmt.Fprintf(w, "\nRESULT: %s (exit %d, %s)\n", strings.ToUpper(result), code, mode)
	return code
}

func writeSelection(w io.Writer, sel *runner.Selection, what string) {
	var how []string
	if len(sel.Only) > 0 {
		how = append(how, "--only "+safe(strings.Join(sel.Only, ",")))
	}
	if sel.RerunFailed != "" {
		how = append(how, "--rerun-failed "+safe(sel.RerunFailed))
	}
	fmt.Fprintf(w, "Selection:       %d of %s (%s): %s\n", sel.Selected, plural.Count(sel.Total, "scenario"), strings.Join(how, ", "), what)
}

func selectedNote(sel *runner.Selection) string {
	if sel == nil {
		return ""
	}
	return fmt.Sprintf("; %d of %s selected", sel.Selected, plural.Count(sel.Total, "scenario"))
}

func writeFindings(w io.Writer, findings []integrity.Finding) []string {
	type shared struct{ kind, rule, detail string }
	key := func(f integrity.Finding) shared {
		_, detail := f.Shared()
		return shared{findingLabel(f.Kind), f.Rule, detail}
	}
	type place struct {
		subject    string
		notCounted []string
	}
	groups := map[shared][]place{}
	for _, f := range findings {
		if subject, detail := f.Shared(); detail != "" {
			if f.Path != "" {
				subject = f.Path + ": " + subject
			}
			groups[key(f)] = append(groups[key(f)], place{subject, f.NotCounted()})
		}
	}
	var notes []string
	printed := map[shared]bool{}
	for _, f := range findings {
		label := findingLabel(f.Kind)
		loc := f.Path
		if loc != "" {
			loc += ": "
		}
		msg, note := f.Head()
		if note != "" && !slices.Contains(notes, note) {
			notes = append(notes, note)
		}
		if k := key(f); k.detail != "" && len(groups[k]) > 1 {
			if !printed[k] {
				printed[k] = true
				fmt.Fprintf(w, "%s %-7s %s, in %d places:\n", label, safe(f.Rule), safe(k.detail), len(groups[k]))
				for _, at := range groups[k] {
					fmt.Fprintf(w, "%18s- %s\n", "", safe(at.subject))
					for _, why := range at.notCounted {
						fmt.Fprintf(w, "%20s- not counted: %s\n", "", safe(why))
					}
				}
			}
			continue
		}
		fmt.Fprintf(w, "%s %-7s %s%s\n", label, safe(f.Rule), safe(loc), safe(msg))
		for _, why := range f.NotCounted() {
			fmt.Fprintf(w, "%18s- not counted: %s\n", "", safe(why))
		}
	}
	return notes
}

func findingLabel(k integrity.Kind) string {
	if k == integrity.Violation {
		return "INTEGRITY"
	}
	return "INVALID  "
}

func writeRequiresBlock(w io.Writer, r *integrity.Report) {
	if r.RequiresProctor == "" || r.Config == nil || r.Config.Requires == nil {
		return
	}
	fmt.Fprintf(w, "\nrequires.proctor must name a release with every feature the specifications use (INT-22); set it in %s:\n\nrequires:\n  proctor: %s\n", safe(r.ConfigPath), safe(strconv.Quote(r.RequiresProctor)))
	if n, ok := r.Need(); ok && len(n.Unreleased) > 0 {
		fmt.Fprintf(w, "\n%s\n", unreleasedHint(n))
	}
}

func writeRequiresNote(w io.Writer, r *integrity.Report) {
	v, missing := r.MissingRequires()
	if !missing {
		return
	}
	fmt.Fprintf(w, "\nNote: %s has no requires, so neither a Proctor of another release series nor an earlier release without a feature these specifications use is refused before it misreads them (INT-22); ", safe(r.ConfigPath))
	if v == "" {
		fmt.Fprintf(w, "add requires to it. This proctor (%s) was built from a clone without Proctor's release tags, so it doesn't know its release series: give requires.proctor the series of the release you run, as proctor version prints it, such as \"X.Y\".\n", safe(integrity.Running.Version))
	} else {
		fmt.Fprintf(w, "add this block to it:\n\nrequires:\n  proctor: %s\n", safe(strconv.Quote(v)))
	}
	if lines := requiresReasons(r, v); len(lines) > 0 {
		fmt.Fprintf(w, "\n%s\n", strings.Join(lines, "\n"))
	}
}

func requiresReasons(r *integrity.Report, value string) []string {
	n, ok := r.Need()
	b := integrity.RunningSeries()
	var lines []string
	switch {
	case ok && len(n.Unreleased) > 0:
		return append([]string{unreleasedHint(n)}, nextSeriesHint(value)...)
	case ok:
		lines = append(lines, fmt.Sprintf("The lowest release with every feature these specifications use is %s, which brought %s (%s).", n.Lowest, n.Feature, safe(n.Where)))
	}
	switch {
	case value == "" || ok && n.Lowest.Requires() == value:
	case b.Development:
		lines = append(lines, fmt.Sprintf("The block above names %s, the series of %s, which this proctor (%s), a development build, follows: a release of another series refuses the specifications.", value, b.At, safe(integrity.Running.Version)))
	default:
		lines = append(lines, fmt.Sprintf("The block above names %s, the series of this build: a release of another series refuses the specifications.", value))
	}
	return append(lines, nextSeriesHint(value)...)
}

func nextSeriesHint(value string) []string {
	b := integrity.RunningSeries()
	next := b.From.Next().String()
	if !b.Development || value == "" || value == next {
		return nil
	}
	return []string{fmt.Sprintf("If these specifications rely on a change made since %s, use %q: a development build can't tell every such change from the features they use.", b.At, next)}
}

func unreleasedHint(n integrity.ReleaseNeed) string {
	b := integrity.RunningSeries()
	head := fmt.Sprintf("These specifications use %s, which %s in a release yet: this proctor (%s) is a development build after %s, so requires.proctor names ", strings.Join(n.Unreleased, ", "), plural.Word(len(n.Unreleased), "isn't", "aren't"), safe(integrity.Running.Version), b.At)
	if n.WithinSeries() {
		return head + fmt.Sprintf("%s, the release it is labelled for.", n.Lowest)
	}
	return head + fmt.Sprintf("the next series, %s.", b.From.Next())
}

func setupLabel(code int) string {
	switch code {
	case exitIntegrity:
		return "INTEGRITY"
	case exitInvalid:
		return "INVALID  "
	}
	return "ERROR    "
}

func writeDrivers(w io.Writer, drivers []runner.DriverInfo) {
	if len(drivers) == 0 {
		return
	}
	fmt.Fprintln(w, "Drivers:")
	width := 0
	seen := map[int]bool{}
	for _, d := range drivers {
		seen[d.Instance] = true
		width = max(width, len(safe(d.Name)))
	}
	many := len(seen) > 1
	block := func(d runner.DriverInfo) string {
		lines := []string{driverLine(d, width)}
		for _, p := range d.Proofs {
			if p.Failed() {
				continue
			}
			line := fmt.Sprintf("  %-*s proof %s: %s", width, "", safe(p.Name), safe(p.Status))
			if p.Detail != "" {
				line += " (" + safe(p.Detail) + ")"
			}
			lines = append(lines, line)
		}
		return strings.Join(lines, "\n")
	}
	in := map[string]map[int]bool{}
	starts := map[string][]int64{}
	for _, d := range drivers {
		b := block(d)
		if in[b] == nil {
			in[b] = map[int]bool{}
		}
		in[b][d.Instance] = true
		starts[b] = append(starts[b], d.StartMS)
	}
	shared := func(b string) bool { return many && len(in[b]) == len(seen) }
	shown := map[string]bool{}
	for _, d := range drivers {
		b := block(d)
		if shared(b) {
			if shown[b] {
				continue
			}
			shown[b] = true
			head, rest, _ := strings.Cut(b, "\n")
			fmt.Fprintln(w, head+startText(starts[b]...)+"  (all instances)")
			if rest != "" {
				fmt.Fprintln(w, rest)
			}
			continue
		}
		head, rest, _ := strings.Cut(b, "\n")
		line := head + startText(d.StartMS)
		if many {
			line += fmt.Sprintf("  (instance %d)", d.Instance)
		}
		fmt.Fprintln(w, line)
		if rest != "" {
			fmt.Fprintln(w, rest)
		}
	}
}

func driverLine(d runner.DriverInfo, width int) string {
	if d.Official != "" {
		sum := d.SHA256
		if len(sum) > 16 {
			sum = sum[:16]
		}
		origin := ""
		if d.Origin != runner.OriginOfficial {
			origin = "  " + safe(orDash(d.Origin))
		}
		return fmt.Sprintf("  %-*s official %s %s%s  sha256 %s", width, safe(d.Name), safe(d.Official), safe(orDash(d.Version)), origin, safe(orDash(sum)))
	}
	line := fmt.Sprintf("  %-*s %s  %s", width, safe(d.Name), safe(programOf(d)), safe(orDash(d.Version)))
	if d.SourceCommit != "" {
		line += "  source from base " + safe(shortCommit(d.SourceCommit))
	}
	if d.CheckoutDiffers != "" {
		line += "  " + checkoutNotTested
	}
	return line
}

func shortCommit(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}

func startText(ms ...int64) string {
	lo, hi := int64(-1), int64(0)
	for _, m := range ms {
		if m <= 0 {
			continue
		}
		if lo < 0 || m < lo {
			lo = m
		}
		hi = max(hi, m)
	}
	switch {
	case lo < 0:
		return ""
	case lo == hi || seconds(lo) == seconds(hi):
		return "  started in " + seconds(hi)
	}
	return "  started in " + seconds(lo) + " to " + seconds(hi)
}

func seconds(ms int64) string {
	if ms < 1000 {
		return strconv.FormatInt(ms, 10) + "ms"
	}
	return strconv.FormatFloat(float64(ms)/1000, 'f', 1, 64) + "s"
}

func writeRestarts(w io.Writer, out *runner.Outcome) {
	stopped := 0
	for _, sc := range out.Scenarios {
		if sc.Reason == runner.ReasonDriverStopped {
			stopped++
		}
	}
	writeDriverRestarts(w, out.Drivers)
	if stopped > 0 {
		fmt.Fprintf(w, "%d not run: driver_stopped, since they use a driver that couldn't be started again.\n", stopped)
	}
}

func writeDriverRestarts(w io.Writer, drivers []runner.DriverInfo) {
	for _, d := range drivers {
		for _, rs := range d.Restarts {
			if rs.Result == runner.RestartDone {
				fmt.Fprintf(w, "\nDriver %s stopped at %s and was started again before %s.\n", safe(d.Name), safe(rs.After), safe(rs.Before))
				continue
			}
			fmt.Fprintf(w, "\nDriver %s stopped at %s and couldn't be started again: %s\n", safe(d.Name), safe(rs.After), safe(rs.Message))
		}
		if d.StoppedAtEnd != "" {
			fmt.Fprintf(w, "\nDriver %s stopped at %s; no scenario ran after it, so it wasn't started again.\n", safe(d.Name), safe(d.StoppedAtEnd))
		}
	}
}

func writeShutdownProblems(w io.Writer, drivers []runner.DriverInfo) {
	for _, d := range drivers {
		name := safe(d.Name)
		if d.Instance > 0 {
			name += fmt.Sprintf(" (instance %d)", d.Instance)
		}
		for _, m := range d.ShutdownProblems {
			fmt.Fprintf(w, "\nWARNING  driver %s: %s. This doesn't change the result; a driver should answer shutdown and exit with status 0 within 2s, or 10s in its image, and its stderr, in the report's drivers[].stderr, may say why.\n", name, safe(m))
		}
	}
}

func programOf(d runner.DriverInfo) string {
	if d.Official != "" {
		return "proctor-driver-" + d.Official
	}
	program := strings.Join(d.Command, " ")
	switch {
	case d.Origin == runner.OriginImage && program == "":
		return "image " + shortImage(d.Image) + " (its entrypoint)"
	case d.Origin == runner.OriginImage:
		return program + " in image " + shortImage(d.Image)
	case d.HostProgram != "" && len(d.Command) > 0 && !strings.Contains(d.Command[0], "/"):
		return program + " on this machine (" + d.Command[0] + " is " + d.HostProgram + ")"
	}
	return program + " on this machine"
}

func shortImage(ref string) string {
	if i := strings.LastIndex(ref, "@sha256:"); i >= 0 && len(ref) > i+20 {
		return ref[:i+20]
	}
	return ref
}

func writeRun(w io.Writer, rep *integrity.Report, out *runner.Outcome, mode string) {
	writeRunWith(w, rep, out, mode, nil)
}

func writeRunWith(w io.Writer, rep *integrity.Report, out *runner.Outcome, mode string, doc *instancesDoc) {
	if mode != authoritativeMode && mode != rehearsalLabel {
		fmt.Fprintf(w, "PROCTOR RUN  (%s)\n\n", mode)
	}
	target := out.Target
	if target == "" {
		target = unnamedTarget
	}
	fmt.Fprintf(w, "Target:          %s\n", safe(target))
	fmt.Fprintf(w, "Configuration:   %s\n", safe(rep.ConfigPath))
	fmt.Fprintf(w, "Platform:        %s\n", thisPlatform())
	if doc != nil {
		writeInstanceLines(w, doc)
	}
	if out.Readiness != "" {
		fmt.Fprintf(w, "Readiness:       %s\n", safe(out.Readiness))
	}
	writeFixturesLine(w, out)
	writeIdentityCheck(w, out.Identity)
	fmt.Fprintf(w, "Run ID:          %s\n", safe(out.RunID))
	if out.Received != "" {
		fmt.Fprintf(w, "Received:        %s\n", safe(out.Received))
	}
	if mode != authoritativeMode && mode != rehearsalLabel {
		writeDrivers(w, out.Drivers)
	}
	fmt.Fprintf(w, "Specifications:  %d   Scenarios: %d\n", len(rep.Specs), out.Summary.Scenarios)
	if out.Selection != nil {
		writeSelection(w, out.Selection, "a partial run, never a full pass")
	}
	fmt.Fprintln(w)
	for _, v := range out.Violations {
		fmt.Fprintf(w, "INTEGRITY %s\n", safe(v))
	}
	if len(out.Violations) > 0 && !anyStarted(out) {
		fmt.Fprintln(w, "No scenario was run.")
	}
	if lines := identityCheckLines(out.Identity); len(lines) > 0 {
		for _, l := range lines {
			fmt.Fprintf(w, "%-8s identity check: %s\n", l.label, safe(l.text))
		}
		stopped := "No scenario was run"
		if anyStarted(out) {
			stopped = "The instance whose check failed ran no scenario"
		}
		fmt.Fprintln(w, stopped+" (AUTH-04): fix each identity check line above, then run again.")
	}
	writeDirtyStart(w, out)
	writeFixtures(w, out)
	printed := map[string]bool{}
	many := severalInstances(out)
	stoppedBy, stoppedMsg, allStopped := oneNotRunReason(out)
	if allStopped {
		writeAllNotRun(w, out, stoppedBy, stoppedMsg)
	}
	for _, sc := range out.Scenarios {
		if allStopped {
			break
		}
		if sc.Table != "" {
			key := fmt.Sprintf("%s\x00%s\x00%d\x00%d", sc.Spec, sc.Table, sc.Instance, sc.Round)
			if !printed[key] {
				printed[key] = true
				writeTable(w, out, sc, many)
			}
			continue
		}
		line := fmt.Sprintf("%-8s %-10s %s", sc.Result, safe(sc.ID), safe(sc.Name))
		if many {
			line += fmt.Sprintf("  [instance %d]", sc.Instance)
		}
		line += roundNote(sc.Round)
		if sc.Reason != "" {
			line += "  (" + safe(sc.Reason) + causeText(sc.Cause) + erroredAt(sc) + ")"
		} else if sc.Cause != "" && sc.Result == runner.Error {
			line += "  (" + safe(sc.Cause) + erroredAt(sc) + ")"
		}
		fmt.Fprintln(w, line+cleanupNote(sc)+dirtyNote(sc))
		if sc.Message != "" {
			fmt.Fprintf(w, "           %s\n", safe(sc.Message))
		}
		if sc.Result != runner.Pass {
			writeSteps(w, sc)
		}
		writeTranscript(w, sc)
		writeApprovedResult(w, sc.ApprovedLog, "approved log")
		writeHandles(w, sc)
		writeAppLogs(w, sc.AppLogs)
	}
	for _, n := range assertionNotes(out.Scenarios) {
		fmt.Fprintf(w, "NOTE     %s: %s\n", safe(n.where), safe(n.text))
	}
	writeWaitNote(w, out)
	writeUnseen(w, out.Unseen)
	writeLogSecrets(w, out.LogSecrets)
	s := out.Summary
	if out.Aborted {
		fmt.Fprintln(w, "\n"+abortedNote)
	}
	writeRestarts(w, out)
	writeShutdownProblems(w, out.Drivers)
	fmt.Fprintln(w)
	if doc != nil && doc.Timing != nil {
		doc.Timing.write(w)
	}
	writeRepeated(w, out.Scenarios)
	fmt.Fprintf(w, "Scenarios: %d   passed %d   failed %d   errors %d   not run %d   assertions %d\n",
		s.Scenarios, s.Passed, s.Failed, s.Errors, s.NotRun, s.Assertions)
	sel := out.Selection
	switch {
	case allStopped && sel != nil:
		fmt.Fprintf(w, "RESULT: %s (exit %d, %s; %d of %s selected, every one NOT_RUN %s)\n", strings.ToUpper(out.Result), out.ExitCode, mode, sel.Selected, plural.Count(sel.Total, "scenario"), safe(stoppedBy))
	case allStopped:
		fmt.Fprintf(w, "RESULT: %s (exit %d, %s; every scenario NOT_RUN %s)\n", strings.ToUpper(out.Result), out.ExitCode, mode, safe(stoppedBy))
	case sel != nil:
		fmt.Fprintf(w, "RESULT: %s (exit %d, %s; %d of %s selected%s)\n", strings.ToUpper(out.Result), out.ExitCode, mode, sel.Selected, plural.Count(sel.Total, "scenario"), resultNote(out))
	default:
		fmt.Fprintf(w, "RESULT: %s (exit %d, %s%s)\n", strings.ToUpper(out.Result), out.ExitCode, mode, resultNote(out))
	}
	writePassesWithHelp(w, out.Summary.PassesWithHelp)
}

type assertionNote struct{ where, text string }

func assertionNotes(scenarios []runner.ScenarioResult) []assertionNote {
	var out []assertionNote
	for _, sc := range scenarios {
		id := sc.ID
		if sc.Table != "" {
			id = sc.Table
		}
		for _, st := range sc.Steps {
			for _, a := range st.Assertions {
				n := assertionNote{fmt.Sprintf("%s step %s, %s %s", id, st.ID, a.Kind, a.Target), a.Note}
				if a.Note != "" && !slices.Contains(out, n) {
					out = append(out, n)
				}
			}
		}
	}
	return out
}

func resultNote(out *runner.Outcome) string {
	return osNote(out) + downNote(out.Reason)
}

func downNote(reason string) string {
	if reason != runner.ReasonDownFailed {
		return ""
	}
	return "; " + downFailedNote
}

func osNote(out *runner.Outcome) string {
	n := runner.OSNotListed(out)
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("; %s not run on %s (%s)", plural.Count(n, "scenario"), runtime.GOOS, runner.ReasonOSNotListed)
}

func oneNotRunReason(out *runner.Outcome) (string, []string, bool) {
	reason := ""
	var msgs [2]*string
	same := func(r, m string, level int) bool {
		if r == "" || (reason != "" && r != reason) || (msgs[level] != nil && *msgs[level] != m) {
			return false
		}
		reason, msgs[level] = r, &m
		return true
	}
	for _, sc := range out.Scenarios {
		if sc.Result != runner.NotRun || !same(sc.Reason, sc.Message, 0) || hasDetail(sc) {
			return "", nil, false
		}
		for _, st := range sc.Steps {
			if st.Result != runner.NotRun || !same(st.Reason, st.Message, 1) || len(st.Assertions) > 0 {
				return "", nil, false
			}
		}
	}
	for _, t := range out.Tables {
		if !quietApproved(t.ApprovedLog) || !quietAppLogs(t.AppLogs) {
			return "", nil, false
		}
	}
	var shared []string
	for _, m := range msgs {
		if m != nil && *m != "" && (len(shared) == 0 || shared[0] != *m) {
			shared = append(shared, *m)
		}
	}
	return reason, shared, reason != "" && len(out.Scenarios) > 1
}

func hasDetail(sc runner.ScenarioResult) bool {
	if !quietApproved(sc.Transcript) || !quietApproved(sc.ApprovedLog) || !quietAppLogs(sc.AppLogs) || sc.DirtySince != "" ||
		len(sc.LeftStateBehind)+len(sc.InvariantErrors) > 0 {
		return true
	}
	for _, h := range sc.Handles {
		if h.Close != runner.HandleClosed {
			return true
		}
	}
	return false
}

func quietApproved(tr *runner.TranscriptResult) bool {
	return tr == nil || tr.Result == runner.TranscriptApproved
}

func quietAppLogs(al *runner.AppLogResult) bool {
	return al == nil || (al.Result == runner.Pass && al.Note == "")
}

func writeAllNotRun(w io.Writer, out *runner.Outcome, reason string, msgs []string) {
	steps, n := 0, 0
	seen := map[string]bool{}
	for _, sc := range out.Scenarios {
		k := sc.Spec + "\x00" + sc.Table + "\x00" + sc.ID
		if !seen[k] {
			seen[k] = true
			n++
			steps += len(sc.Steps)
		}
	}
	fmt.Fprintf(w, "NOT_RUN  all %s and their %s  (%s); the JSON report (--json, --report) lists each one\n", plural.Count(n, "scenario"), plural.Count(steps, "step"), safe(reason))
	for _, m := range msgs {
		fmt.Fprintf(w, "           %s\n", safe(m))
	}
}

func writeLogSecrets(w io.Writer, l *runner.LogSecrets) {
	if l == nil {
		return
	}
	if l.Result != runner.Pass {
		fmt.Fprintf(w, "\n%-8s application log: %s\n", l.Result, safe(l.Message))
	}
	if l.Note != "" {
		fmt.Fprintf(w, "         application log: %s\n", safe(l.Note))
	}
}

func anyStarted(out *runner.Outcome) bool {
	for _, sc := range out.Scenarios {
		if sc.Result != runner.NotRun {
			return true
		}
	}
	return false
}

const (
	abortedWhy  = "the run was interrupted (SIGINT, SIGTERM, SIGHUP or SIGPIPE); no scenario started after it"
	abortedNote = "ABORTED  " + abortedWhy
)

func writeIdentityCheck(w io.Writer, ic *runner.IdentityCheck) {
	if ic == nil {
		return
	}
	line := fmt.Sprintf("GET %s via %s, user_id %s: %s", safe(ic.Path), safe(ic.Driver), safe(ic.UserID), ic.Result)
	if ic.Reason != "" {
		line += " (" + safe(ic.Reason) + ")"
	}
	var parts []string
	for _, e := range ic.Identities {
		p := safe(e.Identity) + " " + string(e.Result)
		if e.Result == runner.NotRun && e.Cause != "" {
			p += " " + safe(e.Cause)
		}
		parts = append(parts, p)
	}
	if len(parts) > 0 {
		line += "; " + strings.Join(parts, ", ")
	}
	fmt.Fprintf(w, "Identity check:  %s\n", line)
}

type labelledLine struct{ label, text string }

func identityCheckLines(ic *runner.IdentityCheck) []labelledLine {
	if ic == nil || ic.Result != runner.Fail && ic.Result != runner.Error {
		return nil
	}
	if len(ic.Identities) == 0 {
		return []labelledLine{{"INVALID", ic.Message}}
	}
	var lines []labelledLine
	for _, e := range ic.Identities {
		label := "INVALID"
		switch e.Result {
		case runner.Fail:
		case runner.Error:
			label = "ERROR"
		default:
			continue
		}
		lines = append(lines, labelledLine{label, fmt.Sprintf("identity %q: %s (%s)", e.Identity, e.Message, e.Cause)})
	}
	return lines
}

func writeUnseen(w io.Writer, list []runner.Unseen) {
	if len(list) == 0 {
		return
	}
	shown := make([]string, len(list))
	for i, u := range list {
		where := u.Steps[0]
		if more := len(u.Steps) - 1; more > 0 {
			where += fmt.Sprintf(" and %s", plural.Count(more, "other step"))
		}
		shown[i] = fmt.Sprintf("%s (%s)", runner.CompactJSON(u.Excludes), where)
	}
	fmt.Fprintf(w, "\nNote: no answer of this run held %s that excludes rules out, so nothing in it shows that a wrong application would be caught; check the spelling: %s\n", fmt.Sprintf("%d %s", len(list), plural.Word(len(list), "text or pattern", "texts or patterns")), safe(shortList(shown, 5)))
}

func writeWaitNote(w io.Writer, out *runner.Outcome) {
	n, total := 0, 0.0
	for _, sc := range out.Scenarios {
		for _, st := range sc.Steps {
			if st.WaitedMS > 0 {
				n++
				total += st.WaitedMS
			}
		}
	}
	if n == 0 {
		return
	}
	fmt.Fprintf(w, "\nNote: %s paused %s in all before running (wait); a wait checks nothing\n", plural.Count(n, "step"), duration.Format(time.Duration(total*float64(time.Millisecond)).Round(time.Millisecond)))
}

func dirtyNote(sc runner.ScenarioResult) string {
	if sc.DirtySince == "" {
		return ""
	}
	return "  [environment dirty since " + safe(sc.DirtySince) + "]"
}

func writeDirtyStart(w io.Writer, out *runner.Outcome) {
	if len(out.DirtyStart) == 0 {
		return
	}
	if invariantErrored(out.DirtyStart) {
		stopped := "no scenario ran"
		if anyStarted(out) {
			stopped = "the instance they errored on ran no scenario"
		}
		fmt.Fprintf(w, "ERROR    the environment invariants couldn't be checked before the first scenario, so %s (invariant_error)\n", stopped)
	} else {
		fmt.Fprintln(w, "DIRTY    the environment invariants didn't hold before the first scenario; scenarios carry dirty_since until they hold again")
	}
	for _, st := range out.DirtyStart {
		writeStepLine(w, st)
	}
}

func invariantErrored(steps []runner.StepResult) bool {
	for _, st := range steps {
		if st.Result == runner.Error {
			return true
		}
	}
	return false
}

func cleanupNote(sc runner.ScenarioResult) string {
	if sc.Cleanup == "" || sc.Cleanup == runner.Pass || sc.Cleanup == runner.CleanupNotNeeded || sc.Reason == runner.ReasonCleanupFailed {
		return ""
	}
	return fmt.Sprintf("  [cleanup %s at %s, reported apart]", sc.Cleanup, safe(sc.CleanupFailure))
}

func stepLabel(st runner.StepResult) string {
	label := safe(st.ID)
	switch st.Phase {
	case runner.PhaseSetup:
		label = "setup " + label
	case runner.PhaseCleanup:
		label = "cleanup " + label
	case runner.PhaseTeardown:
		label = "teardown " + label
	case model.InvariantsPhase:
		label = "invariant " + label
	case model.FixturesPhase:
		label = "fixture " + label
	}
	switch {
	case st.Case == "":
	case st.Phase == runner.PhaseVerification && st.ID == "case":
		label = "case " + safe(st.Case)
	default:
		label = "case " + safe(st.Case) + " " + label
	}
	return label
}

func erroredAt(sc runner.ScenarioResult) string {
	if sc.Result != runner.Error {
		return ""
	}
	i := slices.IndexFunc(sc.Steps, func(st runner.StepResult) bool { return st.Result == runner.Error })
	if i < 0 {
		return ""
	}
	at := " at " + stepLabel(sc.Steps[i])
	if claim := firstClaim(sc.Steps[i]); claim != "" {
		at += ": " + safe(briefly(claim))
	}
	return at
}

const summaryReason = 120

func briefly(s string) string {
	if len(s) <= summaryReason {
		return s
	}
	cut := s[:summaryReason]
	if i := strings.LastIndexByte(cut, ' '); i > 0 {
		cut = cut[:i]
	}
	return strings.ToValidUTF8(cut, "") + "…"
}

func writeFirstFailure(w io.Writer, sc runner.ScenarioResult) {
	if line := firstFailure(sc); line != "" {
		fmt.Fprintf(w, "           cause: %s\n", line)
	}
}

func firstFailure(sc runner.ScenarioResult) string {
	switch sc.Result {
	case runner.Error:
		i := slices.IndexFunc(sc.Steps, func(st runner.StepResult) bool { return st.Result == runner.Error })
		if i < 0 {
			return ""
		}
		line := stepLabel(sc.Steps[i]) + " errored first"
		if cause := sc.Steps[i].Cause; cause != "" {
			line += " (cause " + safe(cause) + ")"
		}
		return withClaim(line, sc.Steps[i])
	case runner.Fail:
		i := slices.IndexFunc(sc.Steps, func(st runner.StepResult) bool {
			return st.Phase == runner.PhaseVerification && st.Result == runner.Fail && st.ID == sc.FirstFailure
		})
		if i < 0 {
			return ""
		}
		return withClaim(stepLabel(sc.Steps[i])+" failed first", sc.Steps[i])
	}
	return ""
}

func withClaim(line string, st runner.StepResult) string {
	if claim := firstClaim(st); claim != "" {
		line += ": " + safe(claim)
	}
	return line
}

func writeSteps(w io.Writer, sc runner.ScenarioResult) {
	writeFirstFailure(w, sc)
	inCleanup := false
	for _, st := range sc.Steps {
		if (st.Phase == runner.PhaseCleanup || st.Phase == runner.PhaseTeardown) && !inCleanup {
			inCleanup = true
			if sc.Cleanup == runner.CleanupNotNeeded {
				fmt.Fprintf(w, "           cleanup %s  (the step each cleanup step's unless_passed names passed, so nothing was sent)\n", sc.Cleanup)
			} else {
				fmt.Fprintf(w, "           cleanup %s  (run after the steps and reported apart; it turns only a PASS into ERROR cleanup_failed)\n", sc.Cleanup)
			}
		}
		writeStepLine(w, st)
	}
	if len(sc.LeftStateBehind) > 0 {
		fmt.Fprintln(w, "           left state behind: these environment invariants didn't hold after the scenario (left_state_behind)")
		for _, st := range sc.LeftStateBehind {
			writeStepLine(w, st)
		}
	}
	if len(sc.InvariantErrors) > 0 {
		fmt.Fprintln(w, "           invariants not checked: these environment invariants errored or didn't hold after the scenario (invariant_error)")
		for _, st := range sc.InvariantErrors {
			writeStepLine(w, st)
		}
	}
}

func writeStepLine(w io.Writer, st runner.StepResult) {
	label := stepLabel(st)
	act := actionText(st)
	stepLine := fmt.Sprintf("           %-8s %s%s%s", st.Result, label, act, paceText(st))
	if st.Reason != "" {
		stepLine += "  (" + safe(st.Reason) + causeText(st.Cause) + ")"
	} else if st.Cause != "" && st.Result == runner.Error {
		stepLine += "  (" + safe(st.Cause) + ")"
	}
	if st.AfterSkippedAct {
		stepLine += "  (after a skipped act)"
	}
	fmt.Fprintln(w, stepLine)
	if st.Message != "" {
		fmt.Fprintf(w, "                    %s\n", safe(st.Message))
	}
	for _, a := range st.Assertions {
		if a.Result == runner.Pass {
			continue
		}
		label := strings.TrimSpace(a.Kind + " " + a.Target)
		if a.Claim != nil {
			label += fmt.Sprintf(" claim[%d]", *a.Claim)
		}
		fmt.Fprintf(w, "                    %s %s\n", safe(label)+":", safe(assertionText(a)+reportNote(a)))
		for _, d := range a.Differences {
			if shownWhole(a) && isTextOf(a.Expected, a.ExpectedCut) && isTextOf(a.Actual, a.ActualCut) {
				break
			}
			fmt.Fprintf(w, "                      %s\n", safe(d))
		}
		if a.Response != "" {
			fmt.Fprintf(w, "                    response: %s\n", safe(a.Response))
		}
	}
	if ev := st.Evidence; ev != nil && ev.Screenshot != "" {
		fmt.Fprintf(w, "                    screenshot: %s\n", safe(ev.Screenshot))
	} else if ev != nil && ev.ScreenshotError != "" {
		fmt.Fprintf(w, "                    no screenshot: %s\n", safe(ev.ScreenshotError))
	}
}

func writeAppLogs(w io.Writer, al *runner.AppLogResult) {
	if al == nil || (al.Result == runner.Pass && al.Note == "") {
		return
	}
	line := fmt.Sprintf("           %-8s %s", al.Result, runner.AppLogCheck)
	if al.Cause != "" {
		line += "  (" + safe(al.Cause) + ")"
	}
	if al.Message != "" {
		line += "  " + safe(al.Message)
	}
	fmt.Fprintln(w, line)
	if al.Note != "" {
		fmt.Fprintf(w, "                    note: %s\n", safe(al.Note))
	}
	if al.FirstUnparsed != "" {
		fmt.Fprintf(w, "                    first_unparsed: %s\n", safe(cutLogLine(al.FirstUnparsed)))
	}
	if al.FirstUnmapped != "" {
		fmt.Fprintf(w, "                    first_unmapped (level %s): %s\n", safe(al.UnmappedLevel), safe(cutLogLine(al.FirstUnmapped)))
	}
	writeUnexpected(w, al.Unexpected)
	for _, e := range al.Expected {
		if e.Result == runner.Pass {
			continue
		}
		count := ""
		if e.Count != nil {
			count = fmt.Sprintf(" (count %d)", *e.Count)
		}
		fmt.Fprintf(w, "                    expect_logs %s %s%s: %s\n", safe(e.Level), safe(runner.CompactJSON(e.Message)), count, safe(e.Problem))
	}
}

const logLineWidth = 240

func cutLogLine(t string) string {
	if len(t) <= logLineWidth {
		return t
	}
	n := logLineWidth
	for n > 0 && !utf8.RuneStart(t[n]) {
		n--
	}
	return fmt.Sprintf("%s [cut at %d of %d bytes; the JSON report has the whole line]", t[:n], n, len(t))
}

func writeUnexpected(w io.Writer, lines []runner.AppLogLine) {
	type group struct {
		first runner.AppLogLine
		more  int
		last  string
	}
	var order []string
	groups := map[string]*group{}
	for _, l := range lines {
		key := l.Level + "\x00" + runner.CompactJSON(l.Message)
		if g, ok := groups[key]; ok {
			g.more++
			g.last = l.Time
			continue
		}
		groups[key] = &group{first: l}
		order = append(order, key)
	}
	for _, key := range order {
		g := groups[key]
		l := g.first
		at := ""
		if l.Time != "" {
			at = " at " + safe(l.Time)
		}
		fmt.Fprintf(w, "                    unexpected %s %s%s: %s\n", safe(l.Level), safe(cutLogLine(runner.CompactJSON(l.Message))), at, safe(cutLogLine(l.Line)))
		if g.more > 0 {
			last := ""
			if g.last != "" {
				last = ", the last at " + safe(g.last)
			}
			fmt.Fprintf(w, "                    and %d more unexpected %s with the same level and message%s\n", g.more, plural.Word(g.more, "line", "lines"), last)
		}
	}
}

func writeTranscript(w io.Writer, sc runner.ScenarioResult) {
	label := "case " + sc.ID + " transcript"
	if sc.Table == "" {
		label = "transcript"
	}
	writeApprovedResult(w, sc.Transcript, label)
}

func writeApprovedResult(w io.Writer, tr *runner.TranscriptResult, label string) {
	if tr == nil || tr.Result == runner.TranscriptApproved {
		return
	}
	fmt.Fprintf(w, "           %-8s %s  %s: %s\n", tr.Result, safe(label), safe(tr.ApprovedPath), safe(tr.Message))
	if tr.Received != "" {
		fmt.Fprintf(w, "                    received: %s (sha256 %s)\n", safe(tr.Received), safe(tr.ReceivedSHA256))
	}
	for _, l := range tr.Diff {
		fmt.Fprintf(w, "                    %s\n", safe(l))
	}
	if tr.DiffMore > 0 {
		fmt.Fprintf(w, "                    ... %d more diff lines; proctor approve shows them all\n", tr.DiffMore)
	}
}

func writeHandles(w io.Writer, sc runner.ScenarioResult) {
	for _, h := range sc.Handles {
		if h.Close == runner.HandleClosed {
			continue
		}
		name := h.Name
		if name == "" {
			name = "(unnamed)"
		}
		fmt.Fprintf(w, "           close %s (driver %s, opened by %s): %s: %s\n", safe(name), safe(h.Driver), safe(h.OpenedBy), safe(h.Close), safe(h.Message))
	}
}

func severalInstances(out *runner.Outcome) bool {
	seen := map[int]bool{}
	for _, sc := range out.Scenarios {
		seen[sc.Instance] = true
	}
	return len(seen) > 1
}

func writeTable(w io.Writer, out *runner.Outcome, of runner.ScenarioResult, tag bool) {
	var t *runner.TableResult
	for i := range out.Tables {
		if at := &out.Tables[i]; at.ID == of.Table && at.Spec == of.Spec && at.Instance == of.Instance && at.Round == of.Round {
			t = at
		}
	}
	if t == nil {
		return
	}
	line := fmt.Sprintf("%-8s %-10s %s  (table", t.Result, safe(t.ID), safe(t.Name))
	if tag {
		line += fmt.Sprintf(", instance %d", t.Instance)
	}
	if t.Round > 0 {
		line += fmt.Sprintf(", round %d", t.Round)
	}
	if t.Reason != "" {
		line += ", " + safe(t.Reason)
	}
	fmt.Fprintln(w, line+")")
	columns := safeAll(t.Columns)
	rows := make([][]string, len(t.Rows))
	widths := make([]int, len(columns))
	for i, c := range columns {
		widths[i] = utf8.RuneCountInString(c)
	}
	for j, r := range t.Rows {
		rows[j] = safeAll(r.Cells)
		for i, c := range rows[j] {
			if n := utf8.RuneCountInString(c); i < len(widths) && n > widths[i] {
				widths[i] = n
			}
		}
	}
	cells := func(vals []string) string {
		var b strings.Builder
		for i, v := range vals {
			if i < len(widths) {
				b.WriteString("  " + v + strings.Repeat(" ", widths[i]-utf8.RuneCountInString(v)))
			}
		}
		return strings.TrimRight(b.String(), " ")
	}
	fmt.Fprintf(w, "           %-8s%s\n", "", cells(columns))
	for j, r := range t.Rows {
		note := ""
		if r.Reason != "" {
			note = "  (steps passed; table-wide " + safe(r.Reason) + ")"
		}
		fmt.Fprintf(w, "           %-8s%s%s\n", r.Result, cells(rows[j]), note)
	}
	for _, sc := range out.Scenarios {
		if sc.Table != of.Table || sc.Spec != of.Spec || sc.Instance != of.Instance || sc.Round != of.Round {
			continue
		}
		failedSetup := false
		for _, st := range sc.Steps {
			if st.Phase == runner.PhaseSetup && st.Result != runner.Pass {
				failedSetup = true
			}
		}
		if sc.DirtySince != "" {
			fmt.Fprintf(w, "           case %s%s\n", safe(sc.ID), dirtyNote(sc))
		}
		cleanOK := sc.Cleanup == "" || sc.Cleanup == runner.Pass || sc.Cleanup == runner.CleanupNotNeeded
		if sc.Result == runner.Pass || (sc.Reason == runner.ReasonSetupFailed && !failedSetup && cleanOK) {
			continue
		}
		writeSteps(w, sc)
		if sc.Reason == runner.ReasonHandleCloseFailed {
			fmt.Fprintf(w, "           case %s  (%s): %s\n", safe(sc.ID), safe(sc.Reason), safe(sc.Message))
		}
		writeHandles(w, sc)
		writeTranscript(w, sc)
	}
	writeApprovedResult(w, t.ApprovedLog, "approved log")
	writeAppLogs(w, t.AppLogs)
}

func causeText(c string) string {
	if c == "" {
		return ""
	}
	return ", cause " + safe(c)
}

func actionText(st runner.StepResult) string {
	a := st.Action
	if a == nil {
		if st.Driver == "" {
			return ""
		}
		return "  " + safe(st.Driver)
	}
	t := "  " + safe(a.Driver+"."+a.Op)
	switch {
	case a.Identity != "" && a.Variant != "":
		t += " [" + safe(a.Identity) + ", " + safe(a.Variant) + " credential]"
	case a.Identity != "":
		t += " [" + safe(a.Identity) + "]"
	}
	if st.Origin == runner.OriginUnpinned {
		t += " (unpinned driver)"
	}
	if a.Summary != "" {
		t += ": " + safe(a.Summary)
	}
	if st.Samples > 0 {
		t += " [" + plural.Count(st.Samples, "sample") + "]"
	}
	return t
}

func paceText(st runner.StepResult) string {
	var parts []string
	if st.WaitedMS > 0 {
		parts = append(parts, "waited "+duration.Format(time.Duration(st.WaitedMS*float64(time.Millisecond)).Round(time.Millisecond)))
	}
	if n := len(st.Repetitions); n > 0 {
		p := plural.Count(n, "repetition")
		unjudged := 0
		for _, r := range st.Repetitions {
			if r.Unjudged {
				unjudged++
			}
		}
		if unjudged > 0 {
			p += fmt.Sprintf(", %d unjudged", unjudged)
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		return ""
	}
	return " [" + strings.Join(parts, "; ") + "]"
}

const excludedContext = 80

type shortened struct {
	expected, actual bool
}

func reportNote(a runner.Assertion) string {
	_, short := describeShown(a)
	whole := true
	for _, v := range []struct {
		short bool
		value any
		cut   int
	}{{short.expected, a.Expected, a.ExpectedCut}, {short.actual, a.Actual, a.ActualCut}} {
		if !v.short {
			continue
		}
		n, err := runner.ReportCut(v.value, v.cut)
		if err != nil {
			return "; the JSON report can't hold it: " + err.Error()
		}
		if n > 0 {
			whole = false
		}
	}
	switch {
	case !short.expected && !short.actual:
		return ""
	case whole:
		return "; the JSON report (--json or --report FILE) holds the whole value"
	}
	return "; the JSON report (--json or --report FILE) keeps its first 64 KiB"
}

func assertionText(a runner.Assertion) string {
	var text strings.Builder
	text.WriteString(describe(a))
	if len(a.Secrets) > 0 {
		text.WriteString("; it holds " + strings.Join(a.Secrets, " and ") + ", shown as [redacted]")
	}
	for _, why := range a.Redacted {
		text.WriteString("; " + why)
	}
	return text.String()
}

func describe(a runner.Assertion) string {
	text, _ := describeShown(a)
	return text
}

func shownShort(v any, cut int) bool {
	return v != nil && (cut > 0 || len(runner.CompactJSON(v)) > shownBytes)
}

func describeShown(a runner.Assertion) (string, shortened) {
	msg := a.Message
	want, got := shownCut(a.Expected, a.ExpectedCut), shownCut(a.Actual, a.ActualCut)
	wantShort, gotShort := shownShort(a.Expected, a.ExpectedCut), shownShort(a.Actual, a.ActualCut)
	expected, actual, both := shortened{expected: wantShort}, shortened{actual: gotShort}, shortened{expected: wantShort, actual: gotShort}
	switch {
	case a.CutAt > 0 && a.Expected == nil:
		return msg, shortened{}
	case a.CutAt > 0, a.Overflow:
		if a.Expected == nil {
			return msg, shortened{}
		}
		return fmt.Sprintf("%s: expected %s", msg, want), expected
	case a.Present && a.Kind == "excludes" && a.Result == runner.Fail && a.ExpectedCut == 0 && isTextOf(a.Actual, a.ActualCut):
		excluded, _ := a.Expected.(string)
		text, _ := textOf(a.Actual, a.ActualCut)
		at := strings.Index(text, excluded)
		if excluded != "" && at >= 0 && (a.ActualCut == 0 || at+len(excluded)+excludedContext < len(text)) {
			excerpt, cut := around(text, at, len(excluded))
			return fmt.Sprintf("%s: %s, in %s", msg, want, runner.CompactJSON(excerpt)), shortened{expected: wantShort, actual: cut || a.ActualCut > 0}
		}
		return fmt.Sprintf("%s: %s", msg, want), expected
	case a.Present && a.Kind == "differs" && a.Result == runner.Fail:
		return fmt.Sprintf("%s: got %s", msg, got), actual
	case (a.Kind == "at_least" || a.Kind == "at_most") && a.Expected != nil:
		bound := strings.ReplaceAll(a.Kind, "_", " ") + " " + want
		switch {
		case !a.Present:
			return fmt.Sprintf("expected %s, but %s", bound, msg), expected
		case strings.HasPrefix(msg, "not "):
			return fmt.Sprintf("%s; got %s", msg, got), actual
		}
		return fmt.Sprintf("%s: expected %s, got %s", msg, bound, got), both
	case !a.Present && (a.Kind == "differs" || a.Kind == "excludes"):
		return msg, shortened{}
	case !a.Present && a.Expected != nil:
		return fmt.Sprintf("expected %s, but %s", want, msg), expected
	case !a.Present:
		return msg, shortened{}
	case (a.Kind == "keys" || a.Kind == "length") && !strings.HasPrefix(msg, "not "):
		return msg, shortened{}
	case a.Expected == nil || strings.HasPrefix(msg, "not "):
		return fmt.Sprintf("%s; got %s", msg, got), actual
	}
	if comparesWhole(a) && len(a.Differences) > 0 && (wantShort || gotShort) {
		return msg, both
	}
	return fmt.Sprintf("%s: expected %s, got %s", msg, want, got), both
}

func comparesWhole(a runner.Assertion) bool {
	return a.Kind == "equal" || a.Kind == "unordered"
}

func shownWhole(a runner.Assertion) bool {
	_, short := describeShown(a)
	return comparesWhole(a) && !short.expected && !short.actual
}

func foundText(a runner.Assertion) string {
	text := assertionText(a)
	if len(a.Differences) > 0 && comparesWhole(a) && !shownWhole(a) {
		text += "; " + a.Differences[0]
	}
	return text
}

func isTextOf(v any, cut int) bool {
	_, ok := textOf(v, cut)
	return ok
}

func around(text string, at, n int) (string, bool) {
	from, to := max(at-excludedContext, 0), min(at+n+excludedContext, len(text))
	for from > 0 && !utf8.RuneStart(text[from]) {
		from--
	}
	for to < len(text) && !utf8.RuneStart(text[to]) {
		to++
	}
	out := text[from:to]
	if from > 0 {
		out = "..." + out
	}
	if to < len(text) {
		out += "..."
	}
	return out, from > 0 || to < len(text)
}

const shownBytes = 200

func shown(v any) string {
	if t := runner.CompactJSON(v); len(t) <= shownBytes {
		return t
	}
	return runner.ShortValue(v, shownBytes)
}

func shownCut(v any, cut int) string {
	kept, isText := v.(string)
	if cut == 0 || !isText {
		return shown(v)
	}
	return runner.ShortCut(kept, cut, shownBytes)
}

func textOf(v any, cut int) (string, bool) {
	t, isText := v.(string)
	if cut == 0 || !isText {
		return t, isText
	}
	return runner.CutText(t)
}
