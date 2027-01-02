package runner

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/plural"
	"github.com/bezmoradi/proctor/protocol/redact"
	"proctor/internal/applogs"
	"proctor/internal/expr"
	"proctor/internal/model"
)

type logWindow struct {
	mark  applogs.Mark
	err   error
	prior []applogs.Line
	gaps  []int
	notes []string
}

type tableWindow struct {
	w    *logWindow
	rows []int
	done []Progress
}

func (r *Runner) openLogs(ctx context.Context) *logWindow {
	if r.logs == nil {
		return nil
	}
	m, err := r.markLogs(ctx)
	if err != nil {
		err = fmt.Errorf("when the scenario began: %v", err)
	}
	return &logWindow{mark: m, err: err}
}

func (r *Runner) markLogs(ctx context.Context) (applogs.Mark, error) {
	m, err := r.logs.Mark(ctx)
	return m.After(r.logJudged), err
}

func (r *Runner) readLogs(ctx context.Context, m applogs.Mark) (applogs.Window, error) {
	win, err := r.logs.Since(ctx, m)
	if err != nil || !r.failingTail(win) {
		return win, err
	}
	r.flushLogs(ctx)
	if win, err = r.logs.Since(ctx, m); err != nil || !r.failingTail(win) {
		return win, err
	}
	win.Lines = append(win.Lines, applogs.Line{Text: win.Tail})
	r.logJudged = win.End
	return win, nil
}

func (r *Runner) failingTail(win applogs.Window) bool {
	if win.Tail == "" {
		return false
	}
	rd := r.logRules.Read(win.Tail)
	return rd.Parsed && rd.Failing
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
	win, err := r.readLogs(ctx, w.mark)
	if err != nil {
		w.err = fmt.Errorf("before the environment invariants: %v", err)
		return
	}
	w.prior = append(w.prior, win.Lines...)
	w.gaps = append(w.gaps, len(w.prior))
	if win.Note != "" {
		w.notes = append(w.notes, win.Note)
	}
}

func (r *Runner) resumeLogs(ctx context.Context, w *logWindow) {
	if w == nil || w.err != nil {
		return
	}
	r.flushLogs(ctx)
	m, err := r.markLogs(ctx)
	if err != nil {
		w.err = fmt.Errorf("after the environment invariants: %v", err)
		return
	}
	w.mark = m
}

func resolveLogs(expect []model.LogExpectation, vars expr.Vars) ([]model.LogExpectation, []error) {
	out := make([]model.LogExpectation, len(expect))
	errs := make([]error, len(expect))
	for i, e := range expect {
		out[i] = e
		if e.Message.Fields == nil {
			t, err := vars.Text(e.Message.Text, nil)
			if err != nil {
				errs[i] = err
				continue
			}
			out[i].Message = model.LogMessage{Text: t}
			continue
		}
		v, err := vars.Value(e.Message.Fields)
		if err != nil {
			errs[i] = err
			continue
		}
		m, _ := v.(map[string]any)
		out[i].Message = model.LogMessage{Fields: m}
	}
	return out, errs
}

func (r *Runner) closeLogs(ctx context.Context, w *logWindow, written []model.LogExpectation, vars expr.Vars, unran string, keep bool) *AppLogResult {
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
	win, err := r.readLogs(ctx, w.mark)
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
	expect, unresolved := resolveLogs(written, vars)
	index := map[string][]int{}
	var objects []int
	seen := make([]int, len(expect))
	for i, e := range expect {
		switch {
		case unresolved[i] != nil:
		case e.Message.Fields != nil:
			objects = append(objects, i)
		default:
			index[e.Key()] = append(index[e.Key()], i)
		}
	}
	if keep {
		res.kept = true
		for _, line := range win.Lines {
			res.window = append(res.window, line.Text)
		}
	}
	nonEmpty := 0
	var tr applogs.Tracker
	over := r.knownOverLines(win.Lines, w.gaps)
	for i, written := range win.Lines {
		line := written.Text
		if strings.TrimSpace(line) != "" {
			nonEmpty++
		}
		if found := addFound(r.scrub.inLog(append([]string{line}, written.Hidden...)...), over[i]); len(found) > 0 {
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
		if !rd.Parsed || rd.Unmapped != "" {
			continue
		}
		c := rd.Entry
		level := strings.ToUpper(c.Level)
		allowed := false
		for _, i := range index[level+"\x00"+c.Message] {
			seen[i]++
			allowed = true
		}
		for _, i := range objects {
			if strings.ToUpper(expect[i].Level) == level && expect[i].Message.Holds(c.MessageValue()) {
				seen[i]++
				allowed = true
			}
		}
		if allowed || !rd.Failing {
			continue
		}
		res.UnexpectedCount++
		if len(res.Unexpected) < logLinesShown {
			shown, found := r.redactLogLine(c.Line)
			res.Unexpected = append(res.Unexpected, AppLogLine{Level: c.Level, Message: hideFound(r.logRules.MessageText(c, r.logHit()), found), Time: hideFound(c.Time, found), Line: shown})
		}
	}
	unseen, unjudged := 0, 0
	for i, e := range expect {
		x := AppLogExpected{Level: e.Level, Message: e.Message.Value(), Count: e.Count, Seen: seen[i], Result: Pass}
		switch {
		case unresolved[i] != nil:
			x.Result, x.Problem = Fail, fmt.Sprintf("%v, because the step that saves it didn't pass or didn't run, so no line could match this entry", unresolved[i])
		case e.Count == nil && seen[i] == 0:
			x.Result, x.Problem = Fail, "expected log not seen"
		case e.Count != nil && seen[i] != *e.Count:
			x.Result, x.Problem = Fail, fmt.Sprintf("expected log not seen exactly %s; seen %s", plural.Count(*e.Count, "time"), plural.Count(seen[i], "time"))
		}
		missing := unresolved[i] != nil || seen[i] == 0 || e.Count != nil && seen[i] < *e.Count
		switch {
		case x.Result == Fail && missing && unran != "":
			x.Result = NotRun
			x.Problem = "not judged: " + x.Problem + ", and " + unran + " didn't run, so nothing shows whether the application would write it"
			unjudged++
		case x.Result == Fail:
			unseen++
		}
		res.Expected = append(res.Expected, x)
	}
	var parts []string
	if res.UnexpectedCount > 0 {
		parts = append(parts, plural.Count(res.UnexpectedCount, "unexpected log line")+" at a failing level")
		if res.UnexpectedCount > len(res.Unexpected) {
			parts[0] += fmt.Sprintf(" (the first %d are listed)", len(res.Unexpected))
		}
		parts[0] += ": fix what logs them, or list them in expect_logs when the scenario should cause them"
	}
	if unseen > 0 {
		parts = append(parts, plural.Count(unseen, "expected log")+" not seen")
	}
	if res.SecretLines > 0 {
		parts = append([]string{fmt.Sprintf("%d %s %s", res.SecretLines, plural.Word(res.SecretLines, "line holds", "lines hold"), strings.Join(res.Secrets, ", "))}, parts...)
	}
	r.logSeen += res.SecretLines
	if len(w.notes) > 0 {
		r.logGap = "the log file was replaced or truncated during the run, so what was written to it before then wasn't read again"
	}
	if len(parts) > 0 {
		res.Result, res.Message = Fail, strings.Join(parts, "; ")
	} else if unjudged > 0 {
		res.Result, res.Message = NotRun, fmt.Sprintf("%s not judged, because %s didn't run", plural.Count(unjudged, "expected log"), unran)
	}
	var errs []string
	cause := ""
	switch {
	case r.logOTel != nil && res.UnparsedCount > 0 && !r.logLoose:
		cause = CauseAppLogsUnparsed
		errs = append(errs, fmt.Sprintf("%d of the %s received during the scenario %s no severity (no severity_number and no severity_text), so %s judged; %s under first_unparsed. Give every record a severity, or set app_logs.unparsed: allow", res.UnparsedCount, plural.Count(len(win.Lines), "log record"), plural.Word(res.UnparsedCount, "has", "have"), plural.Word(res.UnparsedCount, "it wasn't", "they weren't"), plural.Word(res.UnparsedCount, "it is", "the first is")))
	case r.logOTel != nil && res.UnparsedCount > 0 && res.LinesParsed == 0:
		if unseen > 0 {
			res.Message += "; " + plural.Word(res.UnparsedCount,
				"the 1 log record received during the scenario has no severity, and app_logs.unparsed: allow skipped it; it is under first_unparsed",
				fmt.Sprintf("none of the %d log records received during the scenario has a severity, and app_logs.unparsed: allow skipped them all; the first is under first_unparsed", res.UnparsedCount))
		}
	case r.logOTel != nil:
		res.FirstUnparsed = ""
	case nonEmpty > 0 && res.LinesParsed == 0 && !r.logLoose:
		cause = CauseAppLogsUnparsed
		errs = append(errs, fmt.Sprintf("%s as %s with a %q field, so the log wasn't checked; %s under first_unparsed. Check app_logs.format and app_logs.level_field, or set app_logs.unparsed: allow if the log also holds lines in another format, such as a runtime's or an emulator's", noLineReads(nonEmpty), r.logRules.Format, r.logRules.LevelField, plural.Word(nonEmpty, "it is", "the first is")))
	case res.UnparsedCount > 0 && !r.logLoose:
		cause = CauseAppLogsUnparsed
		errs = append(errs, fmt.Sprintf("%d of the %s written during the scenario %s as %s with a %q field, so %s checked; %s under first_unparsed. Fix the line's format, or set app_logs.unparsed: allow", res.UnparsedCount, plural.Count(nonEmpty, "line"), plural.Word(res.UnparsedCount, "doesn't read", "don't read"), r.logRules.Format, r.logRules.LevelField, plural.Word(res.UnparsedCount, "it wasn't", "they weren't"), plural.Word(res.UnparsedCount, "it is", "the first is")))
	case res.UnparsedCount > 0 && res.LinesParsed == 0:
		if unseen > 0 {
			res.Message += fmt.Sprintf("; %s as %s with a %q field, and app_logs.unparsed: allow skipped %s; %s under first_unparsed", noLineReads(nonEmpty), r.logRules.Format, r.logRules.LevelField, plural.Word(nonEmpty, "it", "them all"), plural.Word(nonEmpty, "it is", "the first is"))
		}
	default:
		res.FirstUnparsed = ""
	}
	if res.UnmappedCount > 0 {
		if cause == "" {
			cause = CauseAppLogsUnmapped
		}
		errs = append(errs, fmt.Sprintf("%d %s a numeric level that app_logs.level_numbers doesn't map (%s%s), so %s judged; %s under first_unmapped. Map every number the application writes", res.UnmappedCount, plural.Word(res.UnmappedCount, "line has", "lines have"), plural.Word(res.UnmappedCount, "", "the first is "), res.UnmappedLevel, plural.Word(res.UnmappedCount, "it wasn't", "they weren't"), plural.Word(res.UnmappedCount, "it is", "the first is")))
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

func (r *Runner) knownOverLines(lines []applogs.Line, gaps []int) map[int][]string {
	found := map[int][]string{}
	first := 0
	for _, end := range append(slices.Clone(gaps), len(lines)) {
		var texts []string
		for _, line := range lines[first:end] {
			texts = append(texts, line.Text)
		}
		for i, whats := range r.scrub.knownOver(texts) {
			found[first+i] = whats
		}
		first = end
	}
	return found
}

func (r *Runner) logHit() applogs.Hit {
	return fieldHit(r.headers, r.redactJS)
}

func (r *Runner) redactLogLine(line string) (string, []string) {
	out, found := applogs.RedactLine(line, r.logHit())
	out = hideFound(out, found)
	if len(r.scrub.inLog(r.scrub.clean(out))) > 0 {
		out = redact.Mark
	}
	return out, found
}

func hideFound(text string, found []string) string {
	found = slices.Clone(found)
	sort.Slice(found, func(i, j int) bool { return len(found[i]) > len(found[j]) })
	for _, v := range found {
		switch {
		case text == v:
			return redact.Mark
		case len(v) >= minScrubbed:
			text = strings.ReplaceAll(text, v, redact.Mark)
		}
	}
	return text
}

func unranStep(results []ScenarioResult) string {
	for _, sc := range results {
		if sc.Reason == ReasonOSNotListed {
			continue
		}
		for _, st := range sc.Steps {
			if st.Result == NotRun && (st.Phase == PhaseSetup || st.Phase == PhaseVerification) {
				if sc.Table != "" {
					return "step " + st.ID + " of case " + sc.ID
				}
				return "step " + st.ID
			}
		}
	}
	return ""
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
		if o.Tables[i].key == key && o.Tables[i].Spec == p && o.Tables[i].Round == o.Scenarios[rows[0]].Round {
			t = &o.Tables[i]
		}
	}
	if t == nil || al == nil {
		return
	}
	t.AppLogs = al
	for _, idx := range rows {
		sc := &o.Scenarios[idx]
		was := sc.Result
		applyLogs(al, &sc.Result, &sc.Reason, &sc.Cause)
		for j := range t.Rows {
			if t.Rows[j].Case == sc.ID {
				t.Rows[j].Result = sc.Result
				if was == Pass && sc.Result != Pass {
					t.Rows[j].Reason = sc.Reason
				}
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

const logEmptied = "the log file was truncated once this instance's scenarios had ended, so what another instance learned is a secret after that wasn't looked for in it"

const logUnread = "cannot read the application's log after the last scenario: %v"

type heldLog struct {
	file    *os.File
	size    int64
	records []json.RawMessage
	known   int
}

type logScan struct {
	read int
	keys []partKey
	hits [][]string
}

func (seen *logScan) add(raw []byte, hit []string) {
	if len(hit) > 0 {
		seen.keys, seen.hits = append(seen.keys, sha256.Sum256(raw)), append(seen.hits, hit)
	}
}

const logBlockBytes = 1 << 20

type logBlock struct {
	raw, texts []string
	hits       [][]string
	bytes      int
}

func (b *logBlock) add(line string, hit []string) {
	b.raw, b.texts, b.hits = append(b.raw, line), append(b.texts, strings.TrimRight(line, "\r\n")), append(b.hits, hit)
	b.bytes += len(line)
}

func (b *logBlock) end(s *scrubber, seen *logScan, last bool) {
	for i, whats := range s.knownOver(b.texts) {
		b.hits[i] = addFound(b.hits[i], whats)
	}
	kept := len(b.raw)
	b.bytes = 0
	for longest := s.longest(); !last && kept > 0 && b.bytes < longest; {
		kept--
		b.bytes += len(b.raw[kept])
	}
	for i, hit := range b.hits[:kept] {
		seen.add([]byte(b.raw[i]), hit)
	}
	b.raw, b.texts, b.hits = slices.Delete(b.raw, 0, kept), slices.Delete(b.texts, 0, kept), slices.Delete(b.hits, 0, kept)
}

func (r *Runner) scanWholeLog(ctx context.Context) *LogSecrets {
	switch {
	case r.logs == nil:
		return nil
	case r.logOTel != nil:
		return r.scanReceiver(ctx)
	}
	known := r.scrub.knownCount()
	f, err := os.Open(r.logFile)
	if err != nil {
		return r.logUnreadable(err)
	}
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		f.Close()
		return &LogSecrets{Result: Error, Message: "the application's log isn't a regular file any more, so it wasn't read after the last scenario"}
	}
	res, size := r.scanLog(f)
	r.logHeld = &heldLog{file: f, size: size, known: known}
	return res
}

func (r *Runner) scanReceiver(ctx context.Context) *LogSecrets {
	known := r.scrub.knownCount()
	records, missing, err := r.logOTel.All(ctx, r.logStart)
	if err != nil {
		return r.logUnreadable(err)
	}
	if missing {
		r.logGap = "the receiver was restarted or refused log records during the run, so those it no longer holds weren't read again"
	}
	r.logHeld = &heldLog{records: records, known: known}
	return r.scanRecords(records)
}

func (r *Runner) logUnreadable(err error) *LogSecrets {
	return &LogSecrets{Result: Error, Message: r.scrub.clean(fmt.Sprintf(logUnread, err))}
}

func (r *Runner) scanLogAgain(out *Outcome) {
	held := r.logHeld
	if held == nil {
		return
	}
	r.logHeld = nil
	if held.file != nil {
		defer held.file.Close()
	}
	if out.LogSecrets.errored() || r.scrub.knownCount() == held.known {
		return
	}
	if held.file == nil {
		out.LogSecrets = r.scanRecords(held.records)
		return
	}
	res, size := r.scanLog(io.NewSectionReader(held.file, 0, held.size))
	if size < held.size && !res.errored() {
		out.LogSecrets.Note = strings.TrimPrefix(out.LogSecrets.Note+"; "+logEmptied, "; ")
		return
	}
	out.LogSecrets = res
}

func (r *Runner) scanRecords(records []json.RawMessage) *LogSecrets {
	var seen logScan
	for _, raw := range records {
		rec, err := applogs.ReadRecord(raw)
		if err != nil {
			return r.logUnreadable(err)
		}
		seen.read++
		seen.add(raw, r.scrub.inLog(append([]string{rec.Text}, rec.Hidden...)...))
	}
	return r.judgeScan(seen)
}

func (r *Runner) scanLog(from io.Reader) (*LogSecrets, int64) {
	var size int64
	var seen logScan
	rd := bufio.NewReaderSize(from, 64<<10)
	var block logBlock
	for {
		line, err := rd.ReadString('\n')
		size += int64(len(line))
		if line != "" {
			seen.read++
			block.add(line, r.scrub.inLog(strings.TrimRight(line, "\r\n")))
		}
		if err != nil || block.bytes >= max(logBlockBytes, 2*r.scrub.longest()) {
			block.end(r.scrub, &seen, err != nil)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				res := r.logUnreadable(err)
				res.LinesRead = seen.read
				return res, size
			}
			return r.judgeScan(seen), size
		}
	}
}

func (r *Runner) judgeScan(seen logScan) *LogSecrets {
	res := &LogSecrets{Result: Pass, LinesRead: seen.read, Note: r.logGap}
	earlier := r.opt.Scans.readEarlier(seen.keys)
	if outside := len(seen.keys) - earlier - r.logSeen; outside > 0 {
		var found []string
		for _, hit := range seen.hits[earlier:] {
			found = addFound(found, hit)
		}
		res.Result, res.Lines, res.Secrets = Fail, outside, found
		res.Message = fmt.Sprintf("%d %s %s outside every scenario's window, such as at start-up, during an identity or invariant check, or before the value was known; the log must never hold a credential or secret", outside, plural.Word(outside, "line of the application's log holds", "lines of the application's log hold"), strings.Join(found, ", "))
	}
	return res
}

func (l *LogSecrets) failed() bool { return l != nil && l.Result == Fail }

func (l *LogSecrets) errored() bool { return l != nil && l.Result == Error }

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

func noLineReads(n int) string {
	return plural.Word(n, "the 1 line written during the scenario doesn't read", fmt.Sprintf("none of the %d lines written during the scenario reads", n))
}
