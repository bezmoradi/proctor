package mailstub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const maxPattern = 1 << 10

var SentArgsSchema = obj(map[string]any{
	"to":              str,
	"from":            str,
	"subject_matches": str,
	"after":           afterSchema,
})

var attachmentSchema = obj(map[string]any{
	"filename":     str,
	"content_type": str,
	"bytes":        seqSchema,
	"text":         str,
	"truncated":    boolSchema,
}, "filename", "content_type", "bytes")

var emailSchema = obj(map[string]any{
	"seq":            map[string]any{"type": "integer", "minimum": 1},
	"at":             str,
	"session":        seqSchema,
	"auth_user":      str,
	"tls":            boolSchema,
	"envelope_from":  str,
	"envelope_to":    stringList,
	"from":           stringList,
	"to":             stringList,
	"cc":             stringList,
	"reply_to":       stringList,
	"subject":        str,
	"message_id":     str,
	"date":           str,
	"text":           nullableText,
	"html":           nullableText,
	"attachments":    map[string]any{"type": "array", "items": attachmentSchema},
	"headers":        stringLists,
	"size":           seqSchema,
	"body_truncated": boolSchema,
	"delivered":      stringList,
}, "seq", "at", "session", "auth_user", "tls", "envelope_from", "envelope_to", "from", "to", "cc", "reply_to", "subject", "message_id", "date", "text", "html", "attachments", "headers", "size", "body_truncated", "delivered")

var refusalSchema = obj(map[string]any{
	"seq":           map[string]any{"type": "integer", "minimum": 1},
	"at":            str,
	"session":       seqSchema,
	"stage":         map[string]any{"type": "string", "enum": []string{"connect", "auth", "mail", "rcpt", "data"}},
	"code":          intSchema,
	"text":          str,
	"fault":         boolSchema,
	"auth_user":     str,
	"tls":           boolSchema,
	"envelope_from": str,
	"envelope_to":   stringList,
	"subject":       str,
}, "seq", "at", "session", "stage", "code", "text", "fault", "auth_user", "tls", "envelope_from", "envelope_to", "subject")

var SentFactSchema = obj(map[string]any{
	"count":           seqSchema,
	"emails":          map[string]any{"type": "array", "items": emailSchema},
	"refused":         map[string]any{"type": "array", "items": refusalSchema},
	"last_seq":        seqSchema,
	"overflow":        boolSchema,
	"overflow_reason": str,
}, "count", "emails", "refused", "last_seq", "overflow")

func validateSent(p protocol.ValidateParams) protocol.ValidateResult {
	yes := true
	r := protocol.ValidateResult{Kind: protocol.KindObserve, StateCheck: &yes, Targets: []string{SMTPTarget}}
	pr := problems{&r}
	if p.Setup {
		pr.add("FIX-03", "$.do", "reading the mail the sim received is a verification step; setup goes through the application, so move this read into a scenario's steps")
	}
	if p.Args != nil {
		if _, ok := p.Args.(map[string]any); !ok {
			pr.add("EXE-01", "$.with", "with must be an object with optional to, from, subject_matches and after")
			return r
		}
	}
	m, _ := p.Args.(map[string]any)
	for _, k := range []string{"to", "from"} {
		if v, ok := m[k].(string); ok {
			checkRefs(pr, "$.with."+k, v)
			if strings.TrimSpace(v) == "" || strings.ContainsAny(v, " <>,") && !refs.Has(v) {
				pr.add(rule01, "$.with."+k, "%s takes one bare address, such as owner@example.test, compared ignoring case", k)
			}
		}
	}
	if v, ok := m["subject_matches"].(string); ok && literal(pr, "$.with.subject_matches", v) {
		re, err := regexp.Compile("^(?:" + v + ")$")
		switch {
		case err != nil:
			pr.add("EXE-12", "$.with.subject_matches", "subject_matches %q is not an RE2 pattern: %v; correct it, without lookarounds or backreferences, which RE2 doesn't have", v, err)
		case len(v) > maxPattern:
			pr.add("EXE-12", "$.with.subject_matches", "subject_matches is longer than 1 KiB; shorten it")
		case re.MatchString(""):
			pr.add("EXE-12", "$.with.subject_matches", "subject_matches %q matches an empty subject, so it narrows nothing; require at least one character, or leave it out", v)
		}
	}
	checkAfter(pr, m)
	r.Refs = refs.NamesIn(p.Args)
	return r
}

type sentAnswer struct {
	LastSeq      *uint64           `json:"last_seq"`
	FirstKeptSeq uint64            `json:"first_kept_seq"`
	More         bool              `json:"more"`
	Total        int               `json:"total"`
	Recorded     int               `json:"recorded"`
	Emails       []json.RawMessage `json:"emails"`
	Refused      []json.RawMessage `json:"refused"`
}

func (d *Driver) sent(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	var a struct {
		To             *string `json:"to"`
		From           *string `json:"from"`
		SubjectMatches *string `json:"subject_matches"`
		After          any     `json:"after"`
	}
	if p.Args != nil {
		if err := protocol.Decode(p.Args, &a); err != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "sent: %v", err)
		}
	}
	after, err := afterValue(a.After)
	if err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "sent: %v", err)
	}
	q := url.Values{}
	var scope []string
	for _, f := range []struct {
		name string
		v    *string
	}{{"to", a.To}, {"from", a.From}, {"subject_matches", a.SubjectMatches}} {
		if f.v != nil {
			q.Set(f.name, *f.v)
			scope = append(scope, f.name+" "+*f.v)
		}
	}
	if a.After != nil {
		q.Set("after", strconv.FormatUint(after, 10))
		scope = append(scope, fmt.Sprintf("after %d", after))
	}
	target := SentPath
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	status, body, err := d.do(ctx, http.MethodGet, target, nil)
	if err != nil {
		return protocol.CallResult{}, err
	}
	se := readSimError(body)
	switch {
	case status == http.StatusBadRequest:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: the sim refused the read: %s", rule01, se.Error)
	case status == http.StatusNotFound:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered 404; the endpoint must be %s's control API", SentPath, SimName)
	case status != http.StatusOK:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s answered %d: %s", SentPath, status, se.Error)
	}
	var ans sentAnswer
	if err := json.Unmarshal(body, &ans); err != nil || ans.LastSeq == nil || ans.Emails == nil || ans.Refused == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s: the answer is not %s's mail log", SentPath, SimName)
	}
	emails := make([]any, 0, len(ans.Emails))
	var cut []string
	for _, raw := range ans.Emails {
		v, err := decodeNumber(raw)
		if err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s: an email in the answer can't be read: %v", SentPath, err)
		}
		if m, ok := v.(map[string]any); ok && m["body_truncated"] == true {
			cut = append(cut, fmt.Sprint(m["seq"]))
		}
		emails = append(emails, v)
	}
	refused := make([]any, 0, len(ans.Refused))
	for _, raw := range ans.Refused {
		v, err := decodeNumber(raw)
		if err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s: a refusal in the answer can't be read: %v", SentPath, err)
		}
		refused = append(refused, v)
	}
	reasons := overflowReasons(after, ans.FirstKeptSeq, ans.More, ans.Total, cut, "emails and refusals")
	fact := map[string]any{
		"count":    len(emails),
		"emails":   emails,
		"refused":  refused,
		"last_seq": *ans.LastSeq,
		"overflow": len(reasons) > 0,
	}
	if len(reasons) > 0 {
		fact["overflow_reason"] = strings.Join(reasons, "; ") + "; narrow the read with after, to, from or subject_matches"
	}
	what := "every email"
	if len(scope) > 0 {
		what = strings.Join(scope, ", ")
	}
	noun := "emails"
	if len(emails) == 1 {
		noun = "email"
	}
	summary := fmt.Sprintf("sent (%s) -> %d %s", what, len(emails), noun)
	if len(refused) > 0 {
		summary += fmt.Sprintf(" and %d refused", len(refused))
	}
	summary += fmt.Sprintf(" of %d recorded", ans.Recorded)
	if len(reasons) > 0 {
		summary += " (overflow)"
	}
	return protocol.CallResult{
		Fact: fact,
		Evidence: protocol.Evidence{
			Summary:        summary,
			RequestExcerpt: "GET " + target,
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}
