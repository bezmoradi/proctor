package runner

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"proctor/internal/applogs"
	"proctor/internal/model"
)

type logWindow struct {
	mark  applogs.Mark
	err   error
	prior []string
	notes []string
}

type tableWindow struct {
	w    *logWindow
	rows []int
	done []Progress
}

func (r *Runner) openLogs() *logWindow {
	if r.logs == nil {
		return nil
	}
	m, err := r.logs.Mark()
	if err != nil {
		err = fmt.Errorf("when the scenario began: %v", err)
	}
	return &logWindow{mark: m, err: err}
}

func (r *Runner) flushLogs(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(r.logWait):
	}
}

func (r *Runner) pauseLogs(ctx context.Context, w *logWindow) {
	if w == nil || w.err != nil {
		return
	}
	r.flushLogs(ctx)
	win, err := r.logs.Since(w.mark)
	if err != nil {
		w.err = fmt.Errorf("before the environment invariants: %v", err)
		return
	}
	w.prior = append(w.prior, win.Lines...)
	if win.Note != "" {
		w.notes = append(w.notes, win.Note)
	}
}

func (r *Runner) resumeLogs(ctx context.Context, w *logWindow) {
	if w == nil || w.err != nil {
		return
	}
	r.flushLogs(ctx)
	m, err := r.logs.Mark()
	if err != nil {
		w.err = fmt.Errorf("after the environment invariants: %v", err)
		return
	}
	w.mark = m
}

func (r *Runner) closeLogs(ctx context.Context, w *logWindow, expect []model.LogExpectation, keep bool) *AppLogResult {
	if w == nil {
		return nil
	}
	res := &AppLogResult{Check: AppLogCheck, Result: Pass}
	if w.err != nil {
		res.Result, res.Cause = Error, CauseAppLogsUnreadable
		res.Message = fmt.Sprintf("cannot read the application's log %v", w.err)
		return res
	}
	r.flushLogs(ctx)
	win, err := r.logs.Since(w.mark)
	if err != nil {
		res.Result, res.Cause = Error, CauseAppLogsUnreadable
		res.Message = fmt.Sprintf("cannot read the application's log after the scenario: %v", err)
		return res
	}
	win.Lines = append(w.prior, win.Lines...)
	if win.Note != "" {
		w.notes = append(w.notes, win.Note)
	}
	res.Note = strings.Join(w.notes, "; ")
	res.LinesRead = len(win.Lines)
	index := map[string]int{}
	seen := make([]int, len(expect))
	for i, e := range expect {
		index[e.Key()] = i
	}
	if keep {
		res.window, res.kept = win.Lines, true
	}
	nonEmpty := 0
	var tr applogs.Tracker
	for _, line := range win.Lines {
		if strings.TrimSpace(line) != "" {
			nonEmpty++
		}
		if found := r.scrub.inLog(line); len(found) > 0 {
			res.SecretLines++
			res.Secrets = addFound(res.Secrets, found)
		}
		rd := r.logRules.Read(line)
		switch tr.Next(line, rd) {
		case applogs.LineParsed:
			res.LinesParsed++
		case applogs.LineUnparsed:
			res.UnparsedCount++
			if res.FirstUnparsed == "" {
				res.FirstUnparsed, _ = r.redactLogLine(line)
			}
		}
		if rd.Unmapped != "" {
			res.UnmappedCount++
			if res.FirstUnmapped == "" {
				res.UnmappedLevel = rd.Unmapped
				res.FirstUnmapped, _ = r.redactLogLine(line)
			}
		}
		if !rd.Failing {
			continue
		}
		c := rd.Entry
		if i, allowed := index[strings.ToUpper(c.Level)+"\x00"+c.Message]; allowed {
			seen[i]++
			continue
		}
		res.UnexpectedCount++
		if len(res.Unexpected) < logLinesShown {
			shown, found := r.redactLogLine(c.Line)
			res.Unexpected = append(res.Unexpected, AppLogLine{Level: c.Level, Message: hideFound(c.Message, found), Time: hideFound(c.Time, found), Line: shown})
		}
	}
	unseen := 0
	for i, e := range expect {
		x := AppLogExpected{Level: e.Level, Message: e.Message, Count: e.Count, Seen: seen[i], Result: Pass}
		switch {
		case e.Count == nil && seen[i] == 0:
			x.Result, x.Problem = Fail, "expected log not seen"
		case e.Count != nil && seen[i] != *e.Count:
			x.Result, x.Problem = Fail, fmt.Sprintf("expected log not seen exactly %d time(s); seen %d time(s)", *e.Count, seen[i])
		}
		if x.Result == Fail {
			unseen++
		}
		res.Expected = append(res.Expected, x)
	}
	var parts []string
	if res.UnexpectedCount > 0 {
		parts = append(parts, fmt.Sprintf("%d unexpected log line(s) at a failing level", res.UnexpectedCount))
		if res.UnexpectedCount > len(res.Unexpected) {
			parts[0] += fmt.Sprintf(" (the first %d are listed)", len(res.Unexpected))
		}
	}
	if unseen > 0 {
		parts = append(parts, fmt.Sprintf("%d expected log(s) not seen", unseen))
	}
	if res.SecretLines > 0 {
		parts = append([]string{fmt.Sprintf("%d line(s) hold %s", res.SecretLines, strings.Join(res.Secrets, ", "))}, parts...)
	}
	r.logSeen += res.SecretLines
	if len(w.notes) > 0 {
		r.logMoved = true
	}
	if len(parts) > 0 {
		res.Result, res.Message = Fail, strings.Join(parts, "; ")
	}
	var errs []string
	cause := ""
	switch {
	case r.logOTel && res.UnparsedCount > 0 && !r.logLoose:
		cause = CauseAppLogsUnparsed
		errs = append(errs, fmt.Sprintf("%d of the %d log record(s) received during the scenario have no severity (no severity_number and no severity_text), so they weren't judged; the first is under first_unparsed. Give every record a severity, or set app_logs.unparsed: allow", res.UnparsedCount, len(win.Lines)))
	case r.logOTel:
		res.FirstUnparsed = ""
	case nonEmpty > 0 && res.LinesParsed == 0:
		cause = CauseAppLogsUnparsed
		errs = append(errs, fmt.Sprintf("none of the %d line(s) written during the scenario reads as %s with a %q field, so the log wasn't checked; the first is under first_unparsed. Check app_logs.format and app_logs.level_field", nonEmpty, r.logRules.Format, r.logRules.LevelField))
	case res.UnparsedCount > 0 && !r.logLoose:
		cause = CauseAppLogsUnparsed
		errs = append(errs, fmt.Sprintf("%d of the %d line(s) written during the scenario don't read as %s with a %q field, so they weren't checked; the first is under first_unparsed. Fix the line's format, or set app_logs.unparsed: allow", res.UnparsedCount, nonEmpty, r.logRules.Format, r.logRules.LevelField))
	default:
		res.FirstUnparsed = ""
	}
	if res.UnmappedCount > 0 {
		if cause == "" {
			cause = CauseAppLogsUnmapped
		}
		errs = append(errs, fmt.Sprintf("%d line(s) have a numeric level that app_logs.level_numbers doesn't map (the first is %s), so they weren't judged; that line is under first_unmapped. Map every number the application writes", res.UnmappedCount, res.UnmappedLevel))
	}
	switch {
	case cause == "":
	case res.Result == Fail:
		res.Message = strings.Join(append([]string{res.Message}, errs...), "; ")
	default:
		res.Result, res.Cause, res.Message = Error, cause, strings.Join(errs, "; ")
	}
	return res
}

func (r *Runner) redactLogLine(line string) (string, []string) {
	field := SensitiveField(r.cfg.Redaction)
	out, found := applogs.RedactLine(line, func(path, name string) bool {
		return (name != "" && field(name)) || r.listedPath(path, nil)
	})
	return hideFound(out, found), found
}

func hideFound(text string, found []string) string {
	found = slices.Clone(found)
	sort.Slice(found, func(i, j int) bool { return len(found[i]) > len(found[j]) })
	for _, v := range found {
		switch {
		case text == v:
			return redacted
		case len(v) >= minScrubbed:
			text = strings.ReplaceAll(text, v, redacted)
		}
	}
	return text
}

func applyLogs(al *AppLogResult, result *Result, reason, cause *string) {
	if al == nil || *result != Pass {
		return
	}
	switch {
	case al.Result == Fail && al.SecretLines > 0:
		*result, *reason = Fail, ReasonSecretInAppLog
	case al.Result == Fail:
		*result, *reason = Fail, ReasonAppLogs
	case al.Result == Error:
		*result, *reason, *cause = Error, ReasonAppLogs, al.Cause
	}
}

func (o *Outcome) applyTableLogs(p, key string, rows []int, al *AppLogResult) {
	var t *TableResult
	for i := range o.Tables {
		if o.Tables[i].key == key && o.Tables[i].Spec == p {
			t = &o.Tables[i]
		}
	}
	if t == nil || al == nil {
		return
	}
	t.AppLogs = al
	for _, idx := range rows {
		sc := &o.Scenarios[idx]
		applyLogs(al, &sc.Result, &sc.Reason, &sc.Cause)
		for j := range t.Rows {
			if t.Rows[j].Case == sc.ID {
				t.Rows[j].Result = sc.Result
			}
		}
		if tableRank[sc.Result] > tableRank[t.Result] {
			t.Result = sc.Result
		}
	}
}

func addFound(list, found []string) []string {
	for _, f := range found {
		if !slices.Contains(list, f) && len(list) < logLinesShown {
			list = append(list, f)
		}
	}
	return list
}

func (r *Runner) scanWholeLog() *LogSecrets {
	if r.logFile == "" {
		return nil
	}
	res := &LogSecrets{Result: Pass}
	f, err := os.Open(r.logFile)
	if err != nil {
		res.Result, res.Message = Error, r.scrub.clean(fmt.Sprintf("cannot read the application's log after the last scenario: %v", err))
		return res
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		res.Result, res.Message = Error, "the application's log isn't a regular file any more, so it wasn't read after the last scenario"
		return res
	}
	total := 0
	var found []string
	rd := bufio.NewReaderSize(f, 64<<10)
	for {
		line, err := rd.ReadString('\n')
		if line != "" {
			res.LinesRead++
			if hit := r.scrub.inLog(line); len(hit) > 0 {
				total++
				found = addFound(found, hit)
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				res.Result, res.Message = Error, r.scrub.clean(fmt.Sprintf("cannot read the application's log after the last scenario: %v", err))
				return res
			}
			break
		}
	}
	if r.logMoved {
		res.Note = "the log file was replaced or truncated during the run, so what was written to it before then wasn't read again"
	}
	if outside := total - r.logSeen; outside > 0 {
		res.Result, res.Lines, res.Secrets = Fail, outside, found
		res.Message = fmt.Sprintf("%d line(s) of the application's log hold %s outside every scenario's window, such as at start-up, during an identity or invariant check, or before the value was known; the log must never hold a credential or secret", outside, strings.Join(found, ", "))
	}
	return res
}

func (l *LogSecrets) failed() bool { return l != nil && l.Result == Fail }

func (l *LogSecrets) merge(o *LogSecrets, tag string) *LogSecrets {
	if o == nil {
		return l
	}
	if l == nil {
		l = &LogSecrets{Result: Pass}
	}
	l.LinesRead += o.LinesRead
	l.Lines += o.Lines
	l.Secrets = addFound(l.Secrets, o.Secrets)
	if resultRank(o.Result) > resultRank(l.Result) {
		l.Result = o.Result
	}
	for _, m := range [][2]*string{{&l.Message, &o.Message}, {&l.Note, &o.Note}} {
		if *m[1] != "" {
			*m[0] = strings.TrimPrefix(*m[0]+"; "+tag+*m[1], "; ")
		}
	}
	return l
}

func resultRank(r Result) int {
	switch r {
	case Fail:
		return 2
	case Error:
		return 1
	}
	return 0
}
