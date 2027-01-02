package commands

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/integrity"
	"proctor/internal/runner"
)

const (
	briefDetailLimit = 400
	runBriefHeadKept = 160
)

type briefDoc struct {
	Result         string   `json:"result"`
	ExitCode       int      `json:"exit_code"`
	Mode           string   `json:"mode"`
	Reason         string   `json:"reason"`
	Aborted        bool     `json:"aborted"`
	Violations     []string `json:"violations"`
	ApprovalNeeded string   `json:"approval_needed"`
	Errors         []string `json:"errors"`
	Report         *struct {
		Findings []integrity.Finding `json:"findings"`
	} `json:"report"`
	Instances *struct {
		PrepareProblem string     `json:"prepare_problem"`
		Timing         *runTiming `json:"timing"`
		Runs           []struct {
			Index       int    `json:"index"`
			Name        string `json:"name"`
			Problem     string `json:"problem"`
			GoneWithout bool   `json:"gone_on_without"`
			Kept        bool   `json:"kept"`
		} `json:"runs"`
	} `json:"instances"`
	Readiness  string                  `json:"readiness"`
	Identity   *runner.IdentityCheck   `json:"identity_check"`
	DirtyStart []runner.StepResult     `json:"dirty_at_start"`
	Fixtures   []runner.FixtureRun     `json:"fixtures"`
	LogSecrets *runner.LogSecrets      `json:"app_log_secrets"`
	Summary    *runner.Summary         `json:"summary"`
	Scenarios  []runner.ScenarioResult `json:"scenarios"`
	Selection  *runner.Selection       `json:"selection"`
}

func emitBrief(who, report string, stdout, stderr io.Writer, render func(w io.Writer, asJSON bool) int) int {
	var buf bytes.Buffer
	code := render(&buf, true)
	if buf.Len() == 0 {
		code = runner.WorseExit(code, exitError)
	} else if report != "" {
		if err := writePrivate(report, buf.Bytes()); err != nil {
			fmt.Fprintf(stderr, "%s: writing the report: %s\n", who, safe(err.Error()))
			if code == exitOK {
				code = exitError
			}
		}
	}
	writeRunBrief(stdout, buf.Bytes(), code)
	return code
}

func writeRunBrief(w io.Writer, data []byte, code int) {
	var d briefDoc
	if err := json.Unmarshal(data, &d); err != nil {
		fmt.Fprintln(w, safe("PROCTOR ERROR: the run's report couldn't be read back for --brief: "+err.Error()))
		fmt.Fprintf(w, "RESULT: %s (exit %d)\n", strings.ToUpper(resultName(code)), code)
		return
	}
	if d.Report != nil {
		var notes []string
		for _, f := range d.Report.Findings {
			label := "INVALID"
			if f.Kind == integrity.Violation {
				label = "INTEGRITY"
			}
			loc := f.Rule
			if f.Path != "" {
				loc += " " + f.Path
			}
			message, note := f.WithoutNote()
			if note != "" && !slices.Contains(notes, note) {
				notes = append(notes, note)
			}
			briefFull(w, label, loc, message)
		}
		for _, note := range notes {
			briefFull(w, "NOTE", "", note)
		}
	}
	if d.ApprovalNeeded != "" {
		briefFull(w, "APPROVAL NEEDED", "", approvalNeeded(d.ApprovalNeeded))
	}
	for _, v := range d.Violations {
		briefFull(w, "INTEGRITY", "", v)
	}
	errLabel := strings.TrimSpace(setupLabel(d.ExitCode))
	if d.Mode != "local" {
		errLabel = strings.TrimSpace(errorLabel(d.ExitCode))
	}
	for _, e := range d.Errors {
		briefFull(w, errLabel, "", e)
	}
	if in := d.Instances; in != nil {
		if in.PrepareProblem != "" {
			briefFull(w, errLabel, "prepare", in.PrepareProblem)
		}
		for _, r := range in.Runs {
			if r.Kept {
				briefFull(w, "NOTE", fmt.Sprintf("instance %d (%s)", r.Index, r.Name), reusedNote)
			}
			if r.Problem != "" && in.PrepareProblem == "" {
				label := errLabel
				if r.GoneWithout {
					label = "NOTE"
				}
				briefFull(w, label, fmt.Sprintf("instance %d (%s)", r.Index, r.Name), r.Problem)
			}
		}
	}
	writeBriefChecks(w, d)
	several := map[int]bool{}
	for _, sc := range d.Scenarios {
		several[sc.Instance] = true
	}
	type group struct {
		ids  []string
		why  string
		text string
	}
	var notRun []*group
	byWhy := map[string]*group{}
	for _, sc := range d.Scenarios {
		id := sc.ID
		if sc.Table != "" {
			id = sc.Table + "/" + sc.ID
		}
		if len(several) > 1 {
			id += fmt.Sprintf(" [instance %d]", sc.Instance)
		}
		id += roundNote(sc.Round)
		switch sc.Result {
		case runner.Pass:
			continue
		case runner.NotRun:
			text := sc.Message
			key := sc.Reason + "\x00" + text
			g := byWhy[key]
			if g == nil {
				g = &group{why: sc.Reason, text: text}
				byWhy[key] = g
				notRun = append(notRun, g)
			}
			g.ids = append(g.ids, id)
			continue
		}
		where, detail := briefFailure(sc)
		briefLine(w, string(sc.Result), id+where, detail)
		if sc.Reason == runner.ReasonHandleCloseFailed {
			continue
		}
		for _, h := range sc.Handles {
			if h.Close != runner.HandleClosed {
				briefLine(w, "NOTE", strings.TrimSpace(id+" close "+h.Name), h.Close+": "+h.Message)
			}
		}
	}
	for _, g := range notRun {
		what := shortList(g.ids, 5)
		if len(g.ids) == len(d.Scenarios) && d.Summary != nil && d.Summary.Scenarios > 1 {
			what = fmt.Sprintf("all %d scenarios", d.Summary.Scenarios)
		}
		if g.why != "" {
			what += " (" + g.why + ")"
		}
		briefLine(w, string(runner.NotRun), what, g.text)
	}
	for _, n := range assertionNotes(d.Scenarios) {
		briefLine(w, "NOTE", n.where, n.text)
	}
	if d.Aborted {
		briefLine(w, "ABORTED", "", abortedWhy)
	}
	result := d.Result
	if code != d.ExitCode {
		result = resultName(code)
	}
	counts := ""
	switch s := d.Summary; {
	case s == nil || s.Scenarios == 0:
		counts = ": no scenario was run"
	default:
		counts = fmt.Sprintf(": %d failed, %s%s, %d not run%s, %d passed of %s", s.Failed, plural.Count(s.Errors, "error"), reasonsOf(d.Scenarios, runner.Error), s.NotRun, reasonsOf(d.Scenarios, runner.NotRun), s.Passed, plural.Count(s.Scenarios, "scenario"))
	}
	mode := localMode
	switch d.Mode {
	case authoritativeMode:
		mode = authoritativeMode
	case rehearsalMode:
		mode = rehearsalLabel
	}
	if sel := d.Selection; sel != nil {
		mode += fmt.Sprintf("; %d of %s selected", sel.Selected, plural.Count(sel.Total, "scenario"))
	}
	if d.Instances != nil && d.Instances.Timing != nil && d.Instances.Timing.slowStart() {
		d.Instances.Timing.write(w)
	}
	writeRepeated(w, d.Scenarios)
	fmt.Fprintf(w, "RESULT: %s%s (exit %d, %s%s)\n", strings.ToUpper(result), counts, code, mode, downNote(d.Reason))
}

func countedOnce(scenarios []runner.ScenarioResult) []runner.ScenarioResult {
	at := map[string]int{}
	var out []runner.ScenarioResult
	for _, sc := range scenarios {
		id := sc.Table + "/" + sc.ID
		i, seen := at[id]
		switch {
		case !seen:
			at[id] = len(out)
			out = append(out, sc)
		case runner.CountsBefore(sc.Result, out[i].Result):
			out[i] = sc
		}
	}
	return out
}

func reasonsOf(scenarios []runner.ScenarioResult, result runner.Result) string {
	times := map[string]int{}
	for _, sc := range countedOnce(scenarios) {
		if reason := cmp.Or(sc.Reason, sc.Cause); sc.Result == result && reason != "" {
			times[reason]++
		}
	}
	reasons := slices.SortedFunc(maps.Keys(times), func(a, b string) int {
		return cmp.Or(cmp.Compare(times[b], times[a]), cmp.Compare(a, b))
	})
	if len(reasons) == 0 {
		return ""
	}
	if len(reasons) > 1 {
		for i, reason := range reasons {
			reasons[i] = fmt.Sprintf("%d %s", times[reason], reason)
		}
	}
	return " (" + shortList(reasons, 3) + ")"
}

func writeBriefChecks(w io.Writer, d briefDoc) {
	if d.Readiness != "" && d.Readiness != runner.TargetReady && !d.Aborted && !tellsNotReady(d.Scenarios) {
		briefFull(w, "ERROR", "", d.Readiness)
	}
	for _, l := range identityCheckLines(d.Identity) {
		briefFull(w, l.label, "identity check", l.text)
	}
	if invariantErrored(d.DirtyStart) {
		for _, st := range d.DirtyStart {
			writeBriefStep(w, "", st)
		}
	}
	for _, fr := range d.Fixtures {
		on := ""
		if fr.Instance > 0 && len(d.Fixtures) > 1 {
			on = fmt.Sprintf(" [instance %d]", fr.Instance)
		}
		for _, st := range fr.Steps {
			writeBriefStep(w, on, st)
		}
	}
	if l := d.LogSecrets; l != nil && l.Result != runner.Pass {
		briefFull(w, string(l.Result), "application log", l.Message)
	}
}

func tellsNotReady(scenarios []runner.ScenarioResult) bool {
	return slices.ContainsFunc(scenarios, func(sc runner.ScenarioResult) bool {
		return sc.Reason == runner.ReasonEnvironmentNotReady && sc.Message != ""
	})
}

func writeBriefStep(w io.Writer, on string, st runner.StepResult) {
	if st.Result != runner.Error {
		return
	}
	where, detail := briefFailure(runner.ScenarioResult{Steps: []runner.StepResult{st}})
	briefLine(w, string(st.Result), strings.TrimSpace(where)+on, detail)
}

func briefLine(w io.Writer, label, where, detail string) {
	briefFull(w, label, where, shortLine(detail))
}

func briefFull(w io.Writer, label, where, detail string) {
	line := "PROCTOR " + label + ":"
	if where != "" {
		line += " " + where
	}
	if d := strings.TrimSpace(detail); d != "" {
		if where != "" {
			line += ":"
		}
		line += " " + d
	}
	fmt.Fprintln(w, safe(line))
}

func briefFailure(sc runner.ScenarioResult) (string, string) {
	for _, st := range sc.Steps {
		if st.Result != runner.Fail && st.Result != runner.Error {
			continue
		}
		label := stepLabel(st)
		if st.Phase == runner.PhaseVerification && st.Case == "" {
			label = "step " + label
		}
		where := " " + label
		var why []string
		if st.Reason != "" {
			why = append(why, st.Reason)
		}
		if st.Cause != "" && st.Result == runner.Error {
			why = append(why, "cause "+st.Cause)
		}
		if len(why) > 0 {
			where += " (" + strings.Join(why, ", ") + ")"
		}
		if claim := firstClaim(st); claim != "" {
			return where, claim
		}
		return where, sc.Message
	}
	where := ""
	if sc.Reason != "" {
		where = " (" + sc.Reason + ")"
	}
	switch {
	case sc.Message != "":
		return where, sc.Message
	case sc.AppLogs != nil && sc.AppLogs.Result != runner.Pass:
		return where, runner.AppLogCheck + ": " + sc.AppLogs.Message
	case sc.Transcript != nil && sc.Transcript.Result != runner.TranscriptApproved:
		return where, "transcript: " + sc.Transcript.Message
	case sc.ApprovedLog != nil && sc.ApprovedLog.Result != runner.TranscriptApproved:
		return where, "approved log: " + sc.ApprovedLog.Message
	case len(sc.LeftStateBehind) > 0:
		return where, "left state behind: invariant " + sc.LeftStateBehind[0].ID + " didn't hold after the scenario"
	}
	return where, ""
}

func firstClaim(st runner.StepResult) string {
	if st.Reason == runner.ReasonSecretSentToFake {
		return shortLine(st.Message)
	}
	for _, a := range st.Assertions {
		if a.Result == runner.Pass {
			continue
		}
		return shortLine(assertionLine(a))
	}
	return shortLine(st.Message)
}

func shortLine(s string) string {
	d := []rune(strings.TrimSpace(s))
	if len(d) <= briefDetailLimit {
		return string(d)
	}
	kept := briefDetailLimit / 2
	return string(d[:kept]) + "…" + string(d[len(d)-kept:])
}

func isPlain(v any) bool {
	switch v.(type) {
	case string, []any, map[string]any:
		return false
	}
	return true
}

func assertionLine(a runner.Assertion) string {
	label := strings.TrimSpace(a.Kind + " " + a.Target)
	if a.Claim != nil {
		label += fmt.Sprintf(" claim[%d]", *a.Claim)
	}
	head := []rune(label + ": " + assertionText(a))
	if len(a.Differences) == 0 || shownWhole(a) && a.Kind != "excludes" && !isPlain(a.Expected) {
		return string(head)
	}
	tail := []rune("; " + a.Differences[0])
	if len(tail) > briefDetailLimit-runBriefHeadKept {
		tail = append(tail[:briefDetailLimit-runBriefHeadKept-1], '…')
	}
	if room := briefDetailLimit - len(tail); len(head) > room {
		head = append(head[:room-1], '…')
	}
	return string(head) + string(tail)
}
