package mailstub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
)

var SMTPStages = []string{"connect", "auth", "mail", "rcpt", "data"}

var IMAPAnswers = []string{"NO", "BAD", "BYE"}

var FailArgsSchema = obj(map[string]any{
	"smtp":  obj(map[string]any{"stage": str, "code": map[string]any{"type": "integer", "minimum": 400, "maximum": 599}, "text": str}, "stage", "code"),
	"imap":  obj(map[string]any{"command": str, "answer": str, "text": str}, "command", "answer"),
	"times": map[string]any{"type": "integer", "minimum": 1, "maximum": MaxTimes},
	"for":   str,
})

var FailFactSchema = obj(map[string]any{
	"id":         str,
	"target":     str,
	"active":     boolSchema,
	"expires_at": str,
	"last_seq":   seqSchema,
}, "id", "target", "active", "expires_at", "last_seq")

func checkText(pr problems, path string, v any) {
	s, ok := v.(string)
	if !ok {
		return
	}
	checkRefs(pr, path, s)
	switch {
	case strings.ContainsAny(s, "\r\n"):
		pr.add(rule01, path, "text holds a line break; a reply is one line")
	case len(s) > 400:
		pr.add(rule01, path, "text is longer than 400 bytes")
	}
}

func validateFail(p protocol.ValidateParams) protocol.ValidateResult {
	r := protocol.ValidateResult{Kind: protocol.KindAct, Targets: []string{SMTPTarget, IMAPTarget}}
	pr := problems{&r}
	m, ok := p.Args.(map[string]any)
	if !ok {
		pr.add("EXE-01", "$.with", "with must be an object with smtp: { stage, code, text } or imap: { command, answer, text }, and optional times and for")
		return r
	}
	sm, hasSMTP := m["smtp"].(map[string]any)
	im, hasIMAP := m["imap"].(map[string]any)
	switch {
	case hasSMTP && hasIMAP:
		pr.add(rule01, "$.with", "a fault is on SMTP or on IMAP: give smtp or imap, not both")
	case !hasSMTP && !hasIMAP:
		pr.add(rule01, "$.with", "give the fault: smtp: { stage, code, text } or imap: { command, answer, text }")
	case hasSMTP:
		stage, _ := sm["stage"].(string)
		if literal(pr, "$.with.smtp.stage", stage) && !contains(SMTPStages, stage) {
			pr.add(rule01, "$.with.smtp.stage", "stage %q is not one of %s", stage, strings.Join(SMTPStages, ", "))
		} else if contains(SMTPStages, stage) {
			r.Targets = []string{SMTPTarget + "/" + stage}
		}
		literal(pr, "$.with.smtp.code", sm["code"])
		checkText(pr, "$.with.smtp.text", sm["text"])
	case hasIMAP:
		cmd, _ := im["command"].(string)
		answer, _ := im["answer"].(string)
		cmdOK := literal(pr, "$.with.imap.command", cmd)
		if cmdOK && !contains(IMAPCommands, cmd) {
			pr.add(rule01, "$.with.imap.command", "command %q is not one of %s, in capitals; FETCH also answers UID FETCH, and likewise for SEARCH, STORE, COPY, MOVE and EXPUNGE", cmd, strings.Join(IMAPCommands, ", "))
			cmdOK = false
		}
		if literal(pr, "$.with.imap.answer", answer) && !contains(IMAPAnswers, answer) {
			pr.add(rule01, "$.with.imap.answer", "answer %q is not NO, BAD or BYE", answer)
		}
		if cmd == "CONNECT" && answer != "BYE" {
			pr.add(rule01, "$.with.imap.answer", "a CONNECT fault refuses the connection in the greeting, so its answer is BYE")
		}
		if cmdOK {
			r.Targets = []string{IMAPTarget + "/commands/" + cmd}
		}
		checkText(pr, "$.with.imap.text", im["text"])
	}
	literal(pr, "$.with.times", m["times"])
	checkFor(pr, m)
	r.Refs = refs.NamesIn(p.Args)
	return r
}

func (d *Driver) fail(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	var a struct {
		SMTP *struct {
			Stage string `json:"stage"`
			Code  int    `json:"code"`
			Text  string `json:"text"`
		} `json:"smtp"`
		IMAP *struct {
			Command string `json:"command"`
			Answer  string `json:"answer"`
			Text    string `json:"text"`
		} `json:"imap"`
		Times int `json:"times"`
		For   any `json:"for"`
	}
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "fail: %v", err)
	}
	ttl, err := parseFor(a.For)
	if err != nil {
		return protocol.CallResult{}, err
	}
	req := map[string]any{"ttl_ms": ttl.Milliseconds()}
	if a.Times > 0 {
		req["times"] = a.Times
	}
	what := ""
	switch {
	case a.SMTP != nil:
		req["protocol"], req["stage"], req["code"], req["text"] = "smtp", a.SMTP.Stage, a.SMTP.Code, a.SMTP.Text
		what = fmt.Sprintf("SMTP %s answers %d", a.SMTP.Stage, a.SMTP.Code)
	case a.IMAP != nil:
		req["protocol"], req["command"], req["answer"], req["text"] = "imap", a.IMAP.Command, a.IMAP.Answer, a.IMAP.Text
		what = fmt.Sprintf("IMAP %s answers %s", a.IMAP.Command, a.IMAP.Answer)
	default:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: give smtp or imap", rule01)
	}
	if a.Times > 0 {
		what += fmt.Sprintf(", %d times", a.Times)
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "fail: %v", err)
	}
	status, body, err := d.do(ctx, http.MethodPost, FaultsPath, payload)
	if err != nil {
		return protocol.CallResult{}, err
	}
	se := readSimError(body)
	switch {
	case status == http.StatusConflict && se.Fault != nil:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %s already has the active fault %v, which expires at %v; a fault an earlier scenario or run left behind blocks a new one until it expires or is deleted with DELETE %s/%v", rule03, se.Fault["target"], se.Fault["id"], se.Fault["expires_at"], FaultsPath, se.Fault["id"])
	case status == http.StatusNotFound:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "POST %s answered 404; the endpoint must be %s's control API", FaultsPath, SimName)
	case status == http.StatusBadRequest:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: the sim refused the fault: %s", rule01, se.Error)
	case status != http.StatusCreated:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "POST %s answered %d: %s", FaultsPath, status, se.Error)
	}
	var out struct {
		ID        string  `json:"id"`
		Target    string  `json:"target"`
		ExpiresAt string  `json:"expires_at"`
		LastSeq   *uint64 `json:"last_seq"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.ID == "" || out.LastSeq == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "POST %s: the answer is not a fault from %s", FaultsPath, SimName)
	}
	d.open[out.ID] = opened{kind: "fault", what: out.Target}
	return protocol.CallResult{
		Fact:   map[string]any{"id": out.ID, "target": out.Target, "active": true, "expires_at": out.ExpiresAt, "last_seq": *out.LastSeq},
		Handle: out.ID,
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("fail (%s, for %s) -> fault %s until %s, after entry %d", what, short(ttl), out.ID, out.ExpiresAt, *out.LastSeq),
			RequestExcerpt: "POST " + FaultsPath + "\n" + string(payload),
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}
