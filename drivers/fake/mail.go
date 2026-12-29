package fake

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/plural"
	"github.com/bezmoradi/proctor/protocol/refs"
)

var SMTPStages = []string{"connect", "auth", "mail", "rcpt", "data"}

var IMAPAnswers = []string{"NO", "BAD", "BYE"}

var mailFailSchema = argsOf(map[string]any{
	"smtp":  obj(map[string]any{"stage": str, "code": map[string]any{"type": "integer", "minimum": 400, "maximum": 599}, "text": str}, "stage", "code"),
	"imap":  obj(map[string]any{"command": str, "answer": str, "text": str}, "command", "answer"),
	"times": map[string]any{"type": "integer", "minimum": 1, "maximum": MaxTimes},
	"for":   str,
})

func checkText(pr problems, path string, v any) {
	s, ok := v.(string)
	if !ok {
		return
	}
	checkRefs(pr, path, s)
	switch {
	case strings.ContainsAny(s, "\r\n"):
		pr.add(RuleArgs, path, "text holds a line break; a reply is one line")
	case len(s) > 400:
		pr.add(RuleArgs, path, "text is longer than 400 bytes")
	}
}

func validateMailFail(p protocol.ValidateParams) protocol.ValidateResult {
	r := protocol.ValidateResult{Kind: protocol.KindAct, Targets: []string{smtpTarget, imapTarget}}
	pr := problems{&r}
	m, ok := modeArgs(pr, p, mailFailSchema, ModeMail, OpFail, "with smtp: { stage, code, text } or imap: { command, answer, text }, and optional times and for")
	if !ok {
		return r
	}
	sm, hasSMTP := m["smtp"].(map[string]any)
	im, hasIMAP := m["imap"].(map[string]any)
	switch {
	case hasSMTP && hasIMAP:
		pr.add(RuleArgs, "$.with", "a fault is on SMTP or on IMAP: give smtp or imap, not both")
	case !hasSMTP && !hasIMAP:
		pr.add(RuleArgs, "$.with", "give the fault: smtp: { stage, code, text } or imap: { command, answer, text }")
	case hasSMTP:
		stage, _ := sm["stage"].(string)
		if literal(pr, "$.with.smtp.stage", stage) && !slices.Contains(SMTPStages, stage) {
			pr.add(RuleArgs, "$.with.smtp.stage", "stage %q is not one of %s", stage, strings.Join(SMTPStages, ", "))
		} else if slices.Contains(SMTPStages, stage) {
			r.Targets = []string{smtpTarget + "/" + stage}
		}
		literal(pr, "$.with.smtp.code", sm["code"])
		checkText(pr, "$.with.smtp.text", sm["text"])
	case hasIMAP:
		cmd, _ := im["command"].(string)
		answer, _ := im["answer"].(string)
		cmdOK := literal(pr, "$.with.imap.command", cmd)
		if cmdOK && !slices.Contains(imapCommands, cmd) {
			pr.add(RuleArgs, "$.with.imap.command", "command %q is not one of %s, in capitals; FETCH also answers UID FETCH, and likewise for SEARCH, STORE, COPY, MOVE and EXPUNGE", cmd, strings.Join(imapCommands, ", "))
			cmdOK = false
		}
		if literal(pr, "$.with.imap.answer", answer) && !slices.Contains(IMAPAnswers, answer) {
			pr.add(RuleArgs, "$.with.imap.answer", "answer %q is not NO, BAD or BYE", answer)
		}
		if cmd == "CONNECT" && answer != "BYE" {
			pr.add(RuleArgs, "$.with.imap.answer", "a CONNECT fault refuses the connection in the greeting, so its answer is BYE")
		}
		if cmdOK {
			r.Targets = []string{imapTarget + "/commands/" + cmd}
		}
		checkText(pr, "$.with.imap.text", im["text"])
	}
	literal(pr, "$.with.times", m["times"])
	checkFor(pr, m)
	r.Refs = refs.NamesIn(p.Args)
	return r
}

const MaxSeedMessages = 100

var systemFlags = []string{`\Answered`, `\Deleted`, `\Draft`, `\Flagged`, `\Seen`}

var messageSchema = obj(map[string]any{
	"from":    str,
	"to":      stringList,
	"cc":      stringList,
	"subject": str,
	"text":    str,
	"html":    str,
	"headers": map[string]any{"type": "object", "additionalProperties": str},
	"date":    str,
	"flags":   stringList,
	"raw":     str,
})

var SeedArgsSchema = argsOf(map[string]any{
	"user":     str,
	"folder":   str,
	"messages": map[string]any{"type": "array", "items": messageSchema, "minItems": 1, "maxItems": MaxSeedMessages},
	"for":      str,
}, "user", "messages")

func seedTarget(user, folder string) string {
	return imapTarget + "/users/" + user + "/" + folder
}

func checkFolder(pr problems, path, v string) bool {
	if !literal(pr, path, v) {
		return false
	}
	if strings.EqualFold(v, "INBOX") {
		return true
	}
	bad := v == "" || len(v) > 200 || strings.TrimSpace(v) != v || strings.HasPrefix(v, "/") || strings.HasSuffix(v, "/") || strings.Contains(v, "//")
	for _, r := range v {
		if r < 0x20 || r > 0x7e || strings.ContainsRune(`"\%*&`, r) {
			bad = true
		}
	}
	if bad {
		pr.add(RuleArgs, path, "folder %q is not a folder name from the sim's configuration (printable ASCII without \", \\, %%, * or &, no empty level)", v)
		return false
	}
	return true
}

func checkFlag(f string) string {
	if strings.HasPrefix(f, `\`) {
		if !slices.Contains(systemFlags, f) {
			return fmt.Sprintf("flag %q is not one of %s; a keyword has no backslash", f, strings.Join(systemFlags, " "))
		}
		return ""
	}
	if f == "" || len(f) > 100 {
		return "a keyword is 1 to 100 characters"
	}
	for _, r := range f {
		if r <= 0x20 || r > 0x7e || strings.ContainsRune(`(){%*"\]`, r) {
			return fmt.Sprintf("keyword %q may hold only printable ASCII without spaces, (){%%*\"\\ or ]", f)
		}
	}
	return ""
}

func validateMessage(pr problems, at string, m map[string]any) {
	_, hasRaw := m["raw"]
	var fields []string
	for _, k := range []string{"from", "to", "cc", "subject", "text", "html", "headers"} {
		if _, has := m[k]; has {
			fields = append(fields, k)
		}
	}
	_, hasText := m["text"]
	_, hasHTML := m["html"]
	_, hasFrom := m["from"]
	switch {
	case hasRaw && len(fields) > 0:
		pr.add(RuleArgs, at, "raw is the whole message, so it can't come with %s", strings.Join(fields, ", "))
	case !hasRaw && !hasFrom:
		pr.add(RuleArgs, at, "a message needs from and text, html or both, or raw, the whole RFC 5322 message")
	case !hasRaw && !hasText && !hasHTML:
		pr.add(RuleArgs, at, "a message needs text, html or both")
	}
	if fl, ok := m["flags"].([]any); ok {
		for i, f := range fl {
			s, _ := f.(string)
			p := fmt.Sprintf("%s.flags[%d]", at, i)
			if !literal(pr, p, s) {
				continue
			}
			if why := checkFlag(s); why != "" {
				pr.add(RuleArgs, p, "%s", why)
			}
		}
	}
	if s, ok := m["date"].(string); ok && !refs.Has(s) {
		if _, err := time.Parse(time.RFC3339, s); err != nil {
			pr.add(RuleArgs, at+".date", "date %q is not an RFC 3339 time such as 2026-12-01T09:00:00Z", s)
		}
	}
	if h, ok := m["headers"].(map[string]any); ok {
		for _, name := range slices.Sorted(maps.Keys(h)) {
			lower := strings.ToLower(name)
			switch {
			case refs.Has(name):
				pr.add(RuleArgs, at+".headers", "a header name can't be a reference")
			case strings.ContainsAny(name, " :\t\r\n") || name == "":
				pr.add(RuleArgs, at+".headers."+name, "%q is not a header name", name)
			case slices.Contains([]string{"from", "to", "cc", "subject", "date", "mime-version", "content-type", "content-transfer-encoding"}, lower):
				pr.add(RuleArgs, at+".headers."+name, "%s is set from the message's own keys; write the whole message as raw to set it yourself", name)
			}
		}
	}
	for _, k := range []string{"from", "to", "cc", "subject", "text", "html", "headers", "date", "raw"} {
		if v, has := m[k]; has {
			walkData(pr, at+"."+k, v)
		}
	}
}

func validateSeed(p protocol.ValidateParams) protocol.ValidateResult {
	r := protocol.ValidateResult{Kind: protocol.KindAct, Targets: []string{imapTarget}}
	pr := problems{&r}
	m, ok := modeArgs(pr, p, SeedArgsSchema, ModeMail, OpSeed, "naming the user, the folder and the messages to put there")
	if !ok {
		return r
	}
	folder := "INBOX"
	folderOK := true
	if v, has := m["folder"]; has {
		s, _ := v.(string)
		folderOK = checkFolder(pr, "$.with.folder", s)
		folder = s
	}
	if v, ok := m["user"].(string); ok && checkUser(pr, "$.with.user", v) && folderOK {
		r.Targets = []string{seedTarget(v, folder)}
	}
	if list, ok := m["messages"].([]any); ok {
		for i, e := range list {
			if mm, ok := e.(map[string]any); ok {
				validateMessage(pr, fmt.Sprintf("$.with.messages[%d]", i), mm)
			}
		}
	}
	checkFor(pr, m)
	r.Refs = refs.NamesIn(p.Args)
	return r
}

func checkUser(pr problems, path string, v string) bool {
	switch {
	case refs.Has(v):
		pr.add(RuleArgs, path, "user takes a user name from the sim's configuration, not a reference, so the step's target is fixed")
	case !userNameRE.MatchString(v):
		pr.add(RuleArgs, path, "user %q is not a user name (^[A-Za-z0-9][A-Za-z0-9._%%+@-]{0,127}$)", v)
	default:
		return true
	}
	return false
}

func checkFor(pr problems, m map[string]any) {
	if v, has := m["for"]; has {
		checkDuration(pr, "$.with.for", v, MinFor, MaxFor, "5m")
	}
}

func (d *Driver) mailFail(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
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
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "fail: %v (%s)", err, RuleArgs)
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
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: give smtp or imap", RuleArgs)
	}
	if a.Times > 0 {
		what += fmt.Sprintf(", %d times", a.Times)
	}
	return d.post(ctx, control{
		unasked: a.For == nil,
		op:      OpFail, path: FaultsPath, noun: "fault",
		target: func(out map[string]any) string { return textOf(out, "target") },
		summary: func(c controlResult) string {
			return fmt.Sprintf("fail (%s, for %s) -> fault %s until %s, after entry %d", what, duration.Format(ttl), c.id, c.expiresAt, c.lastSeq)
		},
	}, req, what)
}

func (d *Driver) seed(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	args, ok := p.Args.(map[string]any)
	if !ok {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with must be an object", RuleArgs)
	}
	ttl, err := parseFor(args["for"])
	if err != nil {
		return protocol.CallResult{}, err
	}
	user, _ := args["user"].(string)
	folder, _ := args["folder"].(string)
	if folder == "" {
		folder = "INBOX"
	}
	list, _ := args["messages"].([]any)
	req := map[string]any{"user": user, "folder": folder, "messages": args["messages"], "ttl_ms": ttl.Milliseconds()}
	return d.post(ctx, control{
		unasked: args["for"] == nil,
		op:      OpSeed, path: SeedsPath, noun: "seed",
		target: func(out map[string]any) string {
			return "imap/users/" + textOf(out, "user") + "/" + textOf(out, "folder")
		},
		unknown: []string{"unknown_user", "unknown_folder"}, advice: "name a user and folder the sim's configuration has, or add them there",
		summary: func(c controlResult) string {
			return fmt.Sprintf("seed (%s, for %s) -> seed %s put %s there until %s, after entry %d", c.target, duration.Format(ttl), c.id, plural.Count(len(list), "message"), c.expiresAt, c.lastSeq)
		},
	}, req, user+"/"+folder)
}
