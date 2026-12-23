package discover

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/expr"
	"proctor/internal/runner"
)

const (
	KindUnexpectedLog = "unexpected_log"
	KindSecretInLog   = "secret_in_log"
	KindExpectedLog   = "expected_log"

	logWordSeparators = "\"'`,;=()[]{}<>"
)

func (a Assertion) OnLog() bool {
	return a.Kind == KindUnexpectedLog || a.Kind == KindSecretInLog || a.Kind == KindExpectedLog
}

type logWindow struct {
	al     *runner.AppLogResult
	values []string
	fails  []Failure
	rows   int
	shared bool
}

func (e *engine) windowOf(out *runner.Outcome, sc runner.ScenarioResult) logWindow {
	if sc.Table == "" {
		return logWindow{al: sc.AppLogs, fails: e.logFailures(sc.AppLogs, nil), rows: 1}
	}
	for _, t := range out.Tables {
		i := slices.IndexFunc(t.Rows, func(r runner.TableRow) bool { return r.Case == sc.ID })
		if t.Spec != sc.Spec || i < 0 {
			continue
		}
		var ran [][]string
		for _, r := range t.Rows {
			if r.Result != runner.NotRun {
				ran = append(ran, r.Cells)
			}
		}
		w := logWindow{al: t.AppLogs, values: slices.Concat(ran...), rows: len(ran), shared: len(ran) > 1}
		w.fails = e.logFailures(w.al, w.values)
		return w
	}
	return logWindow{}
}

func (e *engine) logFailures(al *runner.AppLogResult, values []string) []Failure {
	if al == nil || al.Result != runner.Fail {
		return nil
	}
	var out []Failure
	add := func(kind, target, message string) {
		f := Failure{Step: runner.AppLogCheck, Kind: kind, Target: target, Message: message, shapes: &e.shapes}
		if !slices.ContainsFunc(out, func(g Failure) bool { return g.key() == f.key() }) {
			out = append(out, f)
		}
	}
	for _, l := range al.Unexpected {
		add(KindUnexpectedLog, steadyTarget(l.Level, l.Message, values), fmt.Sprintf("the application logged %s %q: %s", l.Level, l.Message, l.Line))
	}
	for _, what := range al.Secrets {
		add(KindSecretInLog, what, fmt.Sprintf("%s of the application's log %s a credential or secret: %s", plural.Count(al.SecretLines, "line"), plural.Word(al.SecretLines, "holds", "hold"), what))
	}
	for _, x := range al.Expected {
		if x.Result == runner.Fail {
			add(KindExpectedLog, steadyTarget(x.Level, expr.ToText(x.Message), values), "expect_logs names "+x.Level+" "+runner.CompactJSON(x.Message)+": "+x.Problem)
		}
	}
	return out
}

func (a Assertion) steady(values []string) Assertion {
	if level, text, more := strings.Cut(a.Target, " "); more && a.Kind == KindUnexpectedLog {
		a.Target = steadyTarget(level, text, values)
	}
	return a
}

func steadyTarget(level, message string, values []string) string {
	return strings.TrimSpace(level + " " + steadyWords(message, values))
}

func steadyWords(text string, values []string) string {
	varies := map[string]bool{}
	for _, v := range values {
		for _, word := range words(v) {
			varies[strings.ToLower(word)] = true
		}
	}
	var out []string
	for _, chunk := range strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(logWordSeparators, r) }) {
		if strings.ContainsFunc(chunk, unicode.IsDigit) {
			continue
		}
		for _, word := range words(chunk) {
			if len([]rune(word)) > 1 && !varies[strings.ToLower(word)] {
				out = append(out, word)
			}
		}
	}
	return strings.Join(out, " ")
}

func words(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) })
}

func (w logWindow) ownFailures(sc runner.ScenarioResult) []Failure {
	if w.shared || sc.Result != runner.Fail {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(w.fails), func(f Failure) bool { return sc.Table != "" && f.Kind == KindExpectedLog })
}

func (w logWindow) onlyReason(sc runner.ScenarioResult) bool {
	return len(w.fails) > 0 && (sc.Reason == runner.ReasonAppLogs || sc.Reason == runner.ReasonSecretInAppLog)
}

func (w logWindow) blamesRow() bool {
	return slices.ContainsFunc(w.fails, func(f Failure) bool { return f.Kind != KindExpectedLog })
}

func (w logWindow) onlyUnseen() bool {
	return !w.blamesRow() && w.al.UnparsedCount == 0 && w.al.UnmappedCount == 0
}

func (w logWindow) failedText() string {
	text := "the application's log failed: "
	if w.shared {
		text = fmt.Sprintf("the application's log failed while %d rows ran together: ", w.rows)
	}
	return text + messages(w.fails)
}

func (w logWindow) clause() string {
	if len(w.fails) == 0 {
		return ""
	}
	return "; " + w.failedText()
}

func (w logWindow) trouble() string {
	if len(w.fails) > 0 {
		return "the application's log failed"
	}
	return "the application's log held a line Proctor couldn't judge"
}

func (w logWindow) again() string {
	if len(w.fails) > 0 {
		return "failed the same way"
	}
	return "logged one"
}

func (w logWindow) unread() bool {
	return w.al != nil && w.al.Result != runner.Pass && (w.al.FirstUnparsed != "" || w.al.FirstUnmapped != "")
}

func (w logWindow) unreadText(sc runner.ScenarioResult) string {
	if w.al == nil || sc.Reason != runner.ReasonAppLogs {
		return ""
	}
	return w.unreadLines()
}

func (w logWindow) unreadLines() string {
	parts := []string{w.al.Message}
	for _, line := range []string{w.al.FirstUnparsed, w.al.FirstUnmapped} {
		if line != "" {
			parts = append(parts, "the line: "+line)
		}
	}
	return strings.Join(parts, "; ")
}

func messages(fails []Failure) string {
	text := fails[0].Message
	if more := len(fails) - 1; more > 0 {
		text += fmt.Sprintf(", and %s of its log", plural.Count(more, "more failure"))
	}
	return text
}

func (r rowResult) again(alone rowResult, together []Failure) rowResult {
	switch {
	case alone.status == rowFailed:
		for _, f := range r.fails {
			if !slices.ContainsFunc(alone.fails, func(g Failure) bool { return g.key() == f.key() }) {
				alone.fails = append(alone.fails, f)
			}
		}
		return alone
	case !r.onLog && !r.unread:
		return r
	case alone.status == rowNotRun || alone.refused:
		r.reason += "; it wasn't run again with fewer rows: " + alone.reason
		return r
	case alone.unseen && !slices.ContainsFunc(together, func(f Failure) bool { return f.Kind == KindExpectedLog }):
		alone.status, alone.reason = rowPassed, ""
	}
	return alone
}

func (e *engine) judgeApart(table string, rows []*row, w logWindow, res map[string]rowResult, halves func() []*runner.AppLogResult) []*runner.AppLogResult {
	together := make([]rowResult, len(rows))
	for i, rw := range rows {
		together[i] = res[rw.id]
	}
	if e.haltReason(e.wall) == "" {
		e.note("table %s: %s while %d rows ran together; running them again in halves", table, w.trouble(), w.rows)
	}
	found := halves()
	e.shapes.learn(assertionsOf(w.fails), assertionsOf(e.apart(w, found)))
	for i, rw := range rows {
		res[rw.id] = together[i].again(res[rw.id], w.fails)
	}
	missing := e.unplaced(w, found)
	if len(missing) == 0 {
		return found
	}
	why := fmt.Sprintf("%s while %d rows ran together, and no smaller run of them %s: %s", w.trouble(), w.rows, w.again(), messages(missing))
	told := false
	for i, rw := range rows {
		r := res[rw.id]
		if r.status == rowPassed {
			r.status, r.reason, r.onLog = rowDiscarded, why, true
			res[rw.id] = r
		}
		told = told || r.reason == why || r.onLog && strings.HasPrefix(r.reason, together[i].reason)
	}
	if !told {
		e.out.Inconclusive = append(e.out.Inconclusive, "table "+table+": "+why)
	}
	return []*runner.AppLogResult{w.al}
}

func (e *engine) apart(w logWindow, found []*runner.AppLogResult) []Failure {
	var out []Failure
	for _, al := range found {
		out = append(out, e.logFailures(al, w.values)...)
	}
	return out
}

func (e *engine) unplaced(w logWindow, found []*runner.AppLogResult) []Failure {
	placed := map[string]bool{}
	lines := 0
	for _, al := range found {
		lines += al.UnexpectedCount
	}
	for _, f := range e.apart(w, found) {
		placed[f.key()] = true
	}
	missing := slices.DeleteFunc(slices.Clone(w.fails), func(f Failure) bool { return placed[f.key()] })
	if w.unread() && !slices.ContainsFunc(found, func(al *runner.AppLogResult) bool { return logWindow{al: al}.unread() }) {
		missing = append(missing, Failure{Step: runner.AppLogCheck, Kind: KindUnexpectedLog, Message: w.unreadLines()})
	}
	if len(missing) == 0 && w.al.UnexpectedCount > len(w.al.Unexpected) && lines < w.al.UnexpectedCount {
		missing = append(missing, Failure{Step: runner.AppLogCheck, Kind: KindUnexpectedLog,
			Message: fmt.Sprintf("it logged %s at a failing level, and smaller runs only %d", plural.Count(w.al.UnexpectedCount, "unexpected line"), lines)})
	}
	return missing
}
