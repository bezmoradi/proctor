package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
)

type callArgs struct {
	To           *string `json:"to"`
	ToMatches    *string `json:"to_matches"`
	From         *string `json:"from"`
	TextContains *string `json:"text_contains"`
	After        any     `json:"after"`
}

type filter struct {
	to       *string
	pattern  *regexp.Regexp
	from     *string
	contains *string
}

func (d *driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	if p.Op != opReceived {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "unknown operation %q; the notebook driver has %s", p.Op, opReceived)
	}
	if d.book == nil || d.book.real == "" {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the notebook driver isn't ready")
	}
	if p.Credential != nil || p.Handle != "" || p.Open {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "notebook.received takes no credential and no handle")
	}
	var a callArgs
	if p.Args != nil {
		if err := protocol.Decode(p.Args, &a); err != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "notebook.received: with: %v (%s)", err, policyRule)
		}
	}
	after, err := afterValue(a.After)
	if err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "notebook.received: %v (%s)", err, policyRule)
	}
	flt := filter{to: a.To, from: a.From, contains: a.TextContains}
	if a.ToMatches != nil {
		re, err := regexp.Compile(`^(?:` + *a.ToMatches + `)$`)
		if err != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "notebook.received: to_matches isn't an RE2 pattern: %v (%s)", err, policyRule)
		}
		flt.pattern = re
	}
	res, err := d.received(ctx, after, flt)
	if err != nil {
		var se *stepError
		switch {
		case errors.As(err, &se):
			return protocol.CallResult{}, protocol.Errorf(se.cause, "%s", se.msg)
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseTimeout, "notebook.received of %s stopped at the step's deadline; read less at once with after, or give the step a longer timeout", d.book.real)
		}
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseQueryError, "notebook.received of %s: %v", d.book.real, err)
	}
	res.Evidence.RequestExcerpt = requestExcerpt(d.book.real, after, a)
	res.Evidence.DurationMS = time.Since(start).Milliseconds()
	return res, nil
}

func afterValue(v any) (uint64, error) {
	var s string
	switch x := v.(type) {
	case nil:
		return 0, nil
	case json.Number:
		s = x.String()
	case string:
		s = strings.TrimSpace(x)
	case float64:
		s = strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return 0, fmt.Errorf("after must be a whole number, not %T", v)
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("after %q must be a whole number of 0 or more, such as the last_seq a mark saved", s)
	}
	return n, nil
}

func requestExcerpt(real string, after uint64, a callArgs) string {
	parts := []string{"notebook.received of " + real}
	if after > 0 {
		parts = append(parts, fmt.Sprintf("after %d", after))
	}
	for _, f := range []struct {
		name string
		v    *string
	}{{"to", a.To}, {"to_matches", a.ToMatches}, {"from", a.From}, {"text_contains", a.TextContains}} {
		if f.v != nil {
			parts = append(parts, fmt.Sprintf("%s %q", f.name, *f.v))
		}
	}
	return strings.Join(parts, ", ")
}

func (d *driver) received(ctx context.Context, after uint64, flt filter) (protocol.CallResult, error) {
	f, err := d.book.open()
	if err != nil {
		return protocol.CallResult{}, err
	}
	defer func() { _ = f.Close() }()
	x := &d.book.index
	if err := x.update(ctx, f); err != nil {
		return protocol.CallResult{}, err
	}
	last := x.last()
	messages := []any{}
	matched := 0
	var why []string
	for _, r := range x.resets {
		if after <= r.after {
			why = append(why, fmt.Sprintf("the notebook was %s after seq %d, the last line the driver had read, so what it held after that read is lost; a fake must only append to its notebook during a run", r.why, r.after))
		}
	}
	if after > last {
		why = append(why, fmt.Sprintf("after is %d, past the notebook's last line (last_seq %d): it was truncated or replaced since the mark was taken", after, last))
	}
	from := 0
	if after > x.base {
		from = int(min(after-x.base, uint64(len(x.ends))))
	}
	var scope, kept int64
	cut := false
	var large, skipped []string
	for i := from; i < len(x.ends); i++ {
		if err := ctx.Err(); err != nil {
			return protocol.CallResult{}, err
		}
		seq := x.base + uint64(i) + 1
		start, end := x.lineStart(i), x.ends[i]
		size := end - start
		scope += size
		if scope > scopeBudget {
			why = append(why, fmt.Sprintf("more than %d MiB of lines are in scope; narrow the read with after", scopeBudget>>20))
			break
		}
		if size > maxLine {
			matched++
			large = append(large, fmt.Sprintf("line %d is %d bytes", seq, size))
			if len(messages) < maxKept {
				messages = append(messages, map[string]any{"seq": seq, "too_large": true, "bytes": size})
			}
			continue
		}
		buf := make([]byte, size)
		if _, err := f.ReadAt(buf, start); err != nil {
			return protocol.CallResult{}, failf(protocol.CauseQueryError, "the notebook %s: reading line %d: %s (%s)", d.book.real, seq, pathProblem(err), fileRule)
		}
		buf = bytes.TrimSuffix(bytes.TrimSuffix(buf, []byte("\n")), []byte("\r"))
		if blank(buf) {
			continue
		}
		m, err := parseLine(buf)
		if err != nil {
			if _, told := d.broken[seq]; !told {
				d.broken[seq] = err.Error()
				return protocol.CallResult{}, failf(protocol.CauseUnreadableResponse, "the notebook %s: line %d %v; each line must be one JSON object in the notebook format, so the fake that writes it needs fixing (%s)", d.book.real, seq, err, lineRule)
			}
			skipped = append(skipped, fmt.Sprintf("line %d %s", seq, err))
			continue
		}
		d.hide(m)
		if !flt.keeps(m) {
			continue
		}
		matched++
		if len(messages) >= maxKept || cut {
			continue
		}
		m["seq"] = seq
		b, _ := json.Marshal(m)
		if kept+int64(len(b)) > answerBudget {
			cut = true
			continue
		}
		kept += int64(len(b))
		messages = append(messages, m)
	}
	if len(large) > 0 {
		why = append(why, fmt.Sprintf("%s, over the %d MiB a line may hold, so it wasn't read or searched for secrets", firstOf(large), maxLine>>20))
	}
	if len(skipped) > 0 {
		why = append(why, fmt.Sprintf("%s, so it wasn't read; an earlier step was ERROR %s for it", firstOf(skipped), lineRule))
	}
	if matched > maxKept {
		why = append(why, fmt.Sprintf("%d messages are in scope, more than the %d a read answers with; narrow the read with after, to or text_contains", matched, maxKept))
	} else if cut {
		why = append(why, fmt.Sprintf("the messages in scope hold more than %d MiB, more than a read answers with; narrow the read with after, to or text_contains", answerBudget>>20))
	}
	partial := x.scanned - x.lineEnd()
	fact := map[string]any{
		"count":         matched,
		"messages":      messages,
		"last_seq":      last,
		"partial_bytes": partial,
		"overflow":      len(why) > 0,
	}
	if len(why) > 0 {
		fact["overflow_reason"] = strings.Join(why, "; ")
	}
	summary := fmt.Sprintf("%d messages, last_seq %d", matched, last)
	if partial > 0 {
		summary += fmt.Sprintf(", and %d bytes of a last line without its line break, not read yet", partial)
	}
	return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{Summary: summary}}, nil
}

func firstOf(list []string) string {
	if len(list) == 1 {
		return list[0]
	}
	return fmt.Sprintf("%s (and %d more lines like it)", list[0], len(list)-1)
}

func (flt filter) keeps(m map[string]any) bool {
	to, _ := m["to"].(string)
	switch {
	case flt.to != nil && to != *flt.to:
		return false
	case flt.pattern != nil && !flt.pattern.MatchString(to):
		return false
	}
	if flt.from != nil {
		if from, has := m["from"].(string); !has || from != *flt.from {
			return false
		}
	}
	if flt.contains != nil {
		found := false
		for _, k := range redactRoots {
			if v, has := m[k]; has && holds(v, *flt.contains) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func holds(v any, s string) bool {
	switch x := v.(type) {
	case string:
		return strings.Contains(x, s)
	case json.Number:
		return strings.Contains(x.String(), s)
	case map[string]any:
		for k, e := range x {
			if strings.Contains(k, s) || holds(e, s) {
				return true
			}
		}
	case []any:
		for _, e := range x {
			if holds(e, s) {
				return true
			}
		}
	}
	return false
}
