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

var SeedArgsSchema = obj(map[string]any{
	"user":     str,
	"folder":   str,
	"messages": map[string]any{"type": "array", "items": messageSchema, "minItems": 1, "maxItems": MaxSeedMessages},
	"for":      str,
}, "user", "messages")

var SeedFactSchema = obj(map[string]any{
	"id":          str,
	"user":        str,
	"folder":      str,
	"uids":        map[string]any{"type": "array", "items": seqSchema},
	"uidvalidity": seqSchema,
	"active":      boolSchema,
	"expires_at":  str,
	"last_seq":    seqSchema,
}, "id", "user", "folder", "uids", "uidvalidity", "active", "expires_at", "last_seq")

func seedTarget(user, folder string) string {
	return IMAPTarget + "/users/" + user + "/" + folder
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
		pr.add(rule01, path, "folder %q is not a folder name from the sim's configuration (printable ASCII without \", \\, %%, * or &, no empty level)", v)
		return false
	}
	return true
}

func checkFlag(f string) string {
	if strings.HasPrefix(f, `\`) {
		if !contains(systemFlags, f) {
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
		pr.add(rule01, at, "raw is the whole message, so it can't come with %s", strings.Join(fields, ", "))
	case !hasRaw && !hasFrom:
		pr.add(rule01, at, "a message needs from and text, html or both, or raw, the whole RFC 5322 message")
	case !hasRaw && !hasText && !hasHTML:
		pr.add(rule01, at, "a message needs text, html or both")
	}
	if fl, ok := m["flags"].([]any); ok {
		for i, f := range fl {
			s, _ := f.(string)
			p := fmt.Sprintf("%s.flags[%d]", at, i)
			if !literal(pr, p, s) {
				continue
			}
			if why := checkFlag(s); why != "" {
				pr.add(rule01, p, "%s", why)
			}
		}
	}
	if s, ok := m["date"].(string); ok && !refs.Has(s) {
		if _, err := time.Parse(time.RFC3339, s); err != nil {
			pr.add(rule01, at+".date", "date %q is not an RFC 3339 time such as 2026-12-01T09:00:00Z", s)
		}
	}
	if h, ok := m["headers"].(map[string]any); ok {
		for _, name := range sortedKeys(h) {
			lower := strings.ToLower(name)
			switch {
			case refs.Has(name):
				pr.add(rule01, at+".headers", "a header name can't be a reference")
			case strings.ContainsAny(name, " :\t\r\n") || name == "":
				pr.add(rule01, at+".headers."+name, "%q is not a header name", name)
			case contains([]string{"from", "to", "cc", "subject", "date", "mime-version", "content-type", "content-transfer-encoding"}, lower):
				pr.add(rule01, at+".headers."+name, "%s is set from the message's own keys; write the whole message as raw to set it yourself", name)
			}
		}
	}
	for _, k := range []string{"from", "to", "cc", "subject", "text", "html", "headers", "date", "raw"} {
		if v, has := m[k]; has {
			walkText(pr, at+"."+k, v)
		}
	}
}

func validateSeed(p protocol.ValidateParams) protocol.ValidateResult {
	r := protocol.ValidateResult{Kind: protocol.KindAct, Targets: []string{IMAPTarget}}
	pr := problems{&r}
	m, ok := p.Args.(map[string]any)
	if !ok {
		pr.add("EXE-01", "$.with", "with must be an object naming the user, the folder and the messages to put there")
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

func (d *Driver) seed(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	args, ok := p.Args.(map[string]any)
	if !ok {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: with must be an object", rule01)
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
	req := map[string]any{"user": user, "folder": folder, "messages": args["messages"], "ttl_ms": ttl.Milliseconds()}
	payload, err := json.Marshal(req)
	if err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "seed: %v", err)
	}
	status, body, err := d.do(ctx, http.MethodPost, SeedsPath, payload)
	if err != nil {
		return protocol.CallResult{}, err
	}
	se := readSimError(body)
	switch {
	case status == http.StatusNotFound && (se.Code == "unknown_user" || se.Code == "unknown_folder"):
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %s; name a user and folder the sim's configuration has, or add them there", rule02, se.Error)
	case status == http.StatusNotFound:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "POST %s answered 404; the endpoint must be %s's control API", SeedsPath, SimName)
	case status == http.StatusBadRequest:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: the sim refused the seed: %s", rule01, se.Error)
	case status != http.StatusCreated:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "POST %s answered %d: %s", SeedsPath, status, se.Error)
	}
	var out struct {
		ID          string   `json:"id"`
		User        string   `json:"user"`
		Folder      string   `json:"folder"`
		UIDs        []uint32 `json:"uids"`
		UIDValidity uint32   `json:"uidvalidity"`
		ExpiresAt   string   `json:"expires_at"`
		LastSeq     *uint64  `json:"last_seq"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.ID == "" || out.LastSeq == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "POST %s: the answer is not a seed from %s", SeedsPath, SimName)
	}
	d.open[out.ID] = opened{kind: "seed", what: out.User + "/" + out.Folder}
	uids := make([]any, len(out.UIDs))
	for i, u := range out.UIDs {
		uids[i] = u
	}
	excerpt := string(payload)
	if len(excerpt) > 4000 {
		excerpt = excerpt[:4000] + "..."
	}
	return protocol.CallResult{
		Fact:   map[string]any{"id": out.ID, "user": out.User, "folder": out.Folder, "uids": uids, "uidvalidity": out.UIDValidity, "active": true, "expires_at": out.ExpiresAt, "last_seq": *out.LastSeq},
		Handle: out.ID,
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("seed (%s/%s, for %s) -> seed %s put %d messages there (UIDs %v) until %s, after entry %d", out.User, out.Folder, short(ttl), out.ID, len(out.UIDs), out.UIDs, out.ExpiresAt, *out.LastSeq),
			RequestExcerpt: "POST " + SeedsPath + "\n" + excerpt,
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}
