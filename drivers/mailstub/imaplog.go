package mailstub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
)

var IMAPCommands = []string{"APPEND", "AUTHENTICATE", "CAPABILITY", "CHECK", "CLOSE", "CONNECT", "COPY", "CREATE", "DELETE", "ENABLE", "EXAMINE", "EXPUNGE", "FETCH", "ID", "IDLE", "LIST", "LOGIN", "LOGOUT", "LSUB", "MOVE", "NAMESPACE", "NOOP", "RENAME", "SEARCH", "SELECT", "STARTTLS", "STATUS", "STORE", "SUBSCRIBE", "UNSELECT", "UNSUBSCRIBE"}

var IMAPLogArgsSchema = obj(map[string]any{
	"user":    str,
	"command": str,
	"after":   afterSchema,
})

var commandSchema = obj(map[string]any{
	"seq":     map[string]any{"type": "integer", "minimum": 1},
	"at":      str,
	"session": seqSchema,
	"user":    str,
	"tls":     boolSchema,
	"tag":     str,
	"command": str,
	"args":    str,
	"mailbox": str,
	"status":  map[string]any{"type": "string", "enum": []string{"OK", "NO", "BAD", "BYE"}},
	"text":    str,
	"fault":   boolSchema,
}, "seq", "at", "session", "user", "tls", "tag", "command", "args", "mailbox", "status", "text", "fault")

var IMAPLogFactSchema = obj(map[string]any{
	"count":           seqSchema,
	"commands":        map[string]any{"type": "array", "items": commandSchema},
	"last_seq":        seqSchema,
	"overflow":        boolSchema,
	"overflow_reason": str,
}, "count", "commands", "last_seq", "overflow")

func validateIMAPLog(p protocol.ValidateParams) protocol.ValidateResult {
	yes := true
	r := protocol.ValidateResult{Kind: protocol.KindObserve, StateCheck: &yes, Targets: []string{IMAPTarget}}
	pr := problems{&r}
	if p.Setup {
		pr.add("FIX-03", "$.do", "reading the IMAP commands the sim received is a verification step; setup goes through the application, so move this read into a scenario's steps")
	}
	if p.Args != nil {
		if _, ok := p.Args.(map[string]any); !ok {
			pr.add("EXE-01", "$.with", "with must be an object with optional user, command and after")
			return r
		}
	}
	m, _ := p.Args.(map[string]any)
	if v, ok := m["user"].(string); ok {
		checkUser(pr, "$.with.user", v)
	}
	if v, ok := m["command"].(string); ok && literal(pr, "$.with.command", v) && !contains(IMAPCommands, v) {
		pr.add(rule01, "$.with.command", "command %q is not one of %s, in capitals; FETCH also reads UID FETCH, and likewise for SEARCH, STORE, COPY, MOVE and EXPUNGE", v, strings.Join(IMAPCommands, ", "))
	}
	checkAfter(pr, m)
	r.Refs = refs.NamesIn(p.Args)
	return r
}

type imapAnswer struct {
	LastSeq      *uint64           `json:"last_seq"`
	FirstKeptSeq uint64            `json:"first_kept_seq"`
	More         bool              `json:"more"`
	Total        int               `json:"total"`
	Recorded     int               `json:"recorded"`
	Commands     []json.RawMessage `json:"commands"`
}

func (d *Driver) imapLog(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	var a struct {
		User    *string `json:"user"`
		Command *string `json:"command"`
		After   any     `json:"after"`
	}
	if p.Args != nil {
		if err := protocol.Decode(p.Args, &a); err != nil {
			return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "imap_log: %v", err)
		}
	}
	after, err := afterValue(a.After)
	if err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "imap_log: %v", err)
	}
	q := url.Values{}
	var scope []string
	if a.User != nil {
		q.Set("user", *a.User)
		scope = append(scope, "user "+*a.User)
	}
	if a.Command != nil {
		q.Set("command", *a.Command)
		scope = append(scope, "command "+*a.Command)
	}
	if a.After != nil {
		q.Set("after", strconv.FormatUint(after, 10))
		scope = append(scope, fmt.Sprintf("after %d", after))
	}
	target := IMAPPath
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	status, body, err := d.do(ctx, http.MethodGet, target, nil)
	if err != nil {
		return protocol.CallResult{}, err
	}
	se := readSimError(body)
	switch {
	case status == http.StatusBadRequest && se.Code == "unknown_user":
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %s; name a user the sim's configuration has, or add it there", rule02, se.Error)
	case status == http.StatusBadRequest:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: the sim refused the read: %s", rule01, se.Error)
	case status == http.StatusNotFound:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered 404; the endpoint must be %s's control API", IMAPPath, SimName)
	case status != http.StatusOK:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s answered %d: %s", IMAPPath, status, se.Error)
	}
	var ans imapAnswer
	if err := json.Unmarshal(body, &ans); err != nil || ans.LastSeq == nil || ans.Commands == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s: the answer is not %s's IMAP log", IMAPPath, SimName)
	}
	commands := make([]any, 0, len(ans.Commands))
	for _, raw := range ans.Commands {
		v, err := decodeNumber(raw)
		if err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s: a command in the answer can't be read: %v", IMAPPath, err)
		}
		commands = append(commands, v)
	}
	reasons := overflowReasons(after, ans.FirstKeptSeq, ans.More, ans.Total, nil, "commands")
	fact := map[string]any{
		"count":    len(commands),
		"commands": commands,
		"last_seq": *ans.LastSeq,
		"overflow": len(reasons) > 0,
	}
	if len(reasons) > 0 {
		fact["overflow_reason"] = strings.Join(reasons, "; ") + "; narrow the read with after, user or command"
	}
	what := "every command"
	if len(scope) > 0 {
		what = strings.Join(scope, ", ")
	}
	noun := "commands"
	if len(commands) == 1 {
		noun = "command"
	}
	summary := fmt.Sprintf("imap_log (%s) -> %d %s of %d recorded", what, len(commands), noun, ans.Recorded)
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
