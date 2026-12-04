package ses

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

var Version = "0.0.0-dev"

const (
	Name         = "ses"
	SimName      = "proctor-sim-ses"
	OpSent       = "sent"
	RoutesPath   = "/__proctor/routes"
	SentPath     = "/__proctor/sent"
	Mailbox      = "sent"
	MaxResponse  = 15 << 20
	CallTimeout  = 10 * time.Second
	ReadyAttempt = 3 * time.Second
)

var (
	varName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(\.[A-Za-z_][A-Za-z0-9_]*)?$`)
	secretRE = regexp.MustCompile(`^secret\.`)
)

var (
	stringList = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	seqSchema  = map[string]any{"type": "integer", "minimum": 0}
)

var ArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"to":    map[string]any{"type": "string"},
		"from":  map[string]any{"type": "string"},
		"after": map[string]any{"type": []string{"integer", "string"}, "minimum": 0},
	},
	"additionalProperties": false,
}

var emailSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"seq":        map[string]any{"type": "integer", "minimum": 1},
		"message_id": map[string]any{"type": "string"},
		"from":       map[string]any{"type": "string"},
		"to":         stringList,
		"cc":         stringList,
		"bcc":        stringList,
		"reply_to":   stringList,
		"subject":    map[string]any{"type": "string"},
		"text":       map[string]any{"type": "string"},
		"html":       map[string]any{"type": "string"},
		"sent_at":    map[string]any{"type": "string"},
	},
	"required":             []string{"seq", "message_id", "from", "to", "cc", "bcc", "reply_to", "subject", "text", "html", "sent_at"},
	"additionalProperties": false,
}

var FactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"count":           seqSchema,
		"emails":          map[string]any{"type": "array", "items": emailSchema},
		"last_seq":        seqSchema,
		"overflow":        map[string]any{"type": "boolean"},
		"overflow_reason": map[string]any{"type": "string"},
	},
	"required":             []string{"count", "emails", "last_seq", "overflow"},
	"additionalProperties": false,
}

var ConnectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"endpoint": map[string]any{"type": "string", "pattern": `^http://`},
	},
	"required":             []string{"endpoint"},
	"additionalProperties": false,
}

type connection struct {
	Endpoint string `json:"endpoint"`
}

type Driver struct {
	base   *url.URL
	client *http.Client
}

func New() *Driver {
	return &Driver{}
}

func (d *Driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	return protocol.HelloResult{
		Name:     Name,
		Version:  Version,
		Protocol: protocol.Version,
		Operations: []protocol.Operation{{
			Name:        OpSent,
			Kind:        protocol.KindObserve,
			ArgsSchema:  ArgsSchema,
			FactSchema:  FactSchema,
			Credential:  protocol.CredentialNone,
			Accumulates: true,
			Scan:        []string{"$.emails[*].subject", "$.emails[*].text", "$.emails[*].html"},
		}},
		PolicySchema:     nil,
		ConnectionSchema: ConnectionSchema,
	}, nil
}

func (d *Driver) Configure(ctx context.Context, p protocol.ConfigureParams) error {
	if p.Policy != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "the ses driver takes no policy")
	}
	if p.Connection == nil {
		return nil
	}
	if len(p.Secrets) > 0 {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: the ses driver takes no secrets, so no key may end in _env")
	}
	if msgs := schema.Check(ConnectionSchema, p.Connection); len(msgs) > 0 {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %s; the ses binding has only endpoint, %s's address as http://, such as http://127.0.0.1:18193", strings.Join(msgs, "; "), SimName)
	}
	var c connection
	if err := protocol.Decode(p.Connection, &c); err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %v", err)
	}
	base, err := url.Parse(c.Endpoint)
	switch {
	case err != nil:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint: %v", err)
	case base.Scheme != "http":
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint must be an http URL: %s serves plain HTTP", SimName)
	case base.Host == "":
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint has no host")
	case base.User != nil || base.RawQuery != "" || base.Fragment != "" || base.ForceQuery:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint can't contain credentials, a query or a fragment")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	d.base = base
	d.client = &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return nil
}

func (d *Driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	r := protocol.ValidateResult{Kind: protocol.KindObserve}
	add := func(rule, path, format string, args ...any) {
		r.Problems = append(r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
	}
	if p.Op != OpSent {
		add("EXE-01", "$.do", "unknown operation %q; the ses driver has only %q", p.Op, OpSent)
		return r, nil
	}
	r.Targets = []string{Mailbox}
	if p.Setup {
		add("FIX-03", "$.do", "reading sent emails is a verification step; setup goes through the application, so move this read into a scenario's steps")
	}
	if p.Args != nil {
		if _, ok := p.Args.(map[string]any); !ok {
			add("EXE-01", "$.with", "with must be an object with optional to, from and after")
			return r, nil
		}
	}
	for _, msg := range schema.Check(ArgsSchema, argsOrEmpty(p.Args), schema.AllowRefs) {
		add("EXE-01", "$.with", "%s", msg)
	}
	m, _ := p.Args.(map[string]any)
	for _, key := range []string{"to", "from"} {
		v, ok := m[key].(string)
		if !ok {
			continue
		}
		path := "$.with." + key
		if strings.TrimSpace(v) == "" {
			add("EXE-01", path, "%s must not be empty; leave it out to match every email", key)
			continue
		}
		names, err := references(v)
		if err != nil {
			add("HTTP-02", path, "%v", err)
			continue
		}
		for _, n := range names {
			switch {
			case secretRE.MatchString(n):
				add("HTTP-02", path, refs.SecretRefusal("ses"), n, "an email filter")
			case refs.IsFill(n):
				add("HTTP-02", path, refs.FillRefusal, n, "an email filter")
			}
		}
		if len(names) == 0 {
			if _, err := mail.ParseAddress(v); err != nil {
				add("EXE-01", path, "%s %q is not an email address: %v; give one such as ops@example.com", key, v, err)
			}
		}
	}
	if v, ok := m["after"].(string); ok {
		names, err := references(v)
		if err != nil {
			add("HTTP-02", "$.with.after", "%v", err)
		}
		for _, n := range names {
			switch {
			case secretRE.MatchString(n):
				add("HTTP-02", "$.with.after", refs.SecretRefusal("ses"), n, "a read's mark")
			case refs.IsFill(n):
				add("HTTP-02", "$.with.after", refs.FillRefusal, n, "a read's mark")
			}
		}
		if name, whole := refs.Whole(v); err == nil && (!whole || name == "run.id") {
			add("EXE-01", "$.with.after", "after takes a whole number or a saved mark written as the whole value, such as \"${mark}\" saved from $.last_seq")
		}
	}
	r.Refs = refs.NamesIn(p.Args)
	return r, nil
}

func argsOrEmpty(v any) any {
	if v == nil {
		return map[string]any{}
	}
	return v
}

func references(s string) ([]string, error) {
	var names []string
	found, err := refs.Names(s)
	if err != nil {
		return nil, err
	}
	for _, m := range found {
		if m != "run.id" && !varName.MatchString(m) && !refs.IsFill(m) && !secretRE.MatchString(m) && !refs.Computed(m) {
			return nil, fmt.Errorf("unsupported reference ${%s}: supported are ${run.id}, ${<identity>.<value>} and ${name} for values saved by earlier steps", m)
		}
		names = append(names, m)
	}
	return names, nil
}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	return protocol.ProveResult{Proofs: []protocol.Proof{}}, nil
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.client == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the ses driver has no connection")
	}
	ctx, cancel := context.WithTimeout(ctx, ReadyAttempt)
	defer cancel()
	rs, err := d.routes(ctx)
	if err != nil {
		var e *protocol.Error
		if errors.As(err, &e) {
			return protocol.ReadyResult{Detail: e.Message, Lasting: e.Data.Lasting}, nil
		}
		return protocol.ReadyResult{Detail: err.Error()}, nil
	}
	ids := "any sender"
	if len(rs.Identities) > 0 {
		ids = strings.Join(rs.Identities, ", ")
	}
	return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("GET %s: %s %s (verified identities: %s)", RoutesPath, SimName, rs.Version, ids)}, nil
}

type simRoutes struct {
	Sim        *string  `json:"sim"`
	Version    string   `json:"version"`
	Identities []string `json:"identities"`
}

func (d *Driver) routes(ctx context.Context) (simRoutes, error) {
	status, body, err := d.do(ctx, RoutesPath)
	if err != nil {
		return simRoutes{}, err
	}
	if status != http.StatusOK {
		e := protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s answered %d; the endpoint must be %s", RoutesPath, status, SimName)
		e.Data.Lasting = status == http.StatusNotFound
		return simRoutes{}, e
	}
	var rs simRoutes
	if err := json.Unmarshal(body, &rs); err != nil || rs.Sim == nil {
		return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s didn't answer with %s's description; the endpoint must be %s", RoutesPath, SimName, SimName)
	}
	others := map[string]string{"proctor-sim-http": "stub", "proctor-sim-ws": "wsstub", "proctor-sim-oidc": "oidcstub", "proctor-sim-mail": "mailstub", "proctor-sim-grpc": "grpcstub", "proctor-sim-otel": "otel"}
	switch {
	case *rs.Sim == SimName:
		return rs, nil
	case others[*rs.Sim] != "":
		return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered as %s, and the ses driver reads %s; read %s with a driver declared as official: %s, or point the endpoint at %s", RoutesPath, *rs.Sim, SimName, *rs.Sim, others[*rs.Sim], SimName)
	}
	return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered as %q, and the ses driver reads %s; point the endpoint at %s", RoutesPath, *rs.Sim, SimName, SimName)
}

type sentArgs struct {
	To    *string `json:"to"`
	From  *string `json:"from"`
	After any     `json:"after"`
}

type sentAnswer struct {
	LastSeq      *uint64   `json:"last_seq"`
	FirstKeptSeq uint64    `json:"first_kept_seq"`
	More         bool      `json:"more"`
	Total        int       `json:"total"`
	Recorded     int       `json:"recorded"`
	Emails       *[]record `json:"emails"`
}

func (d *Driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	if p.Op != OpSent {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "unknown operation %q", p.Op)
	}
	if d.client == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the ses driver has no connection")
	}
	var a sentArgs
	if p.Args != nil {
		if err := protocol.Decode(p.Args, &a); err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "sent: %v", err)
		}
	}
	after, err := afterValue(a.After)
	if err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "sent: %v", err)
	}
	q := url.Values{}
	var filters []string
	if a.To != nil {
		to := normalize(*a.To)
		if to == "" {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "sent: to is empty")
		}
		q.Set("to", to)
		filters = append(filters, "to "+to)
	}
	if a.From != nil {
		from := normalize(*a.From)
		if from == "" {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "sent: from is empty")
		}
		q.Set("from", from)
		filters = append(filters, "from "+from)
	}
	if a.After != nil {
		q.Set("after", strconv.FormatUint(after, 10))
		filters = append(filters, fmt.Sprintf("after %d", after))
	}
	target := SentPath
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	status, body, err := d.do(ctx, target)
	if err != nil {
		return protocol.CallResult{}, err
	}
	if status != http.StatusOK {
		e := protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s answered %d; the endpoint must be %s", SentPath, status, SimName)
		e.Data.Lasting = status == http.StatusNotFound || status == http.StatusBadRequest
		return protocol.CallResult{}, e
	}
	var ans sentAnswer
	if err := json.Unmarshal(body, &ans); err != nil || ans.LastSeq == nil || ans.Emails == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s: the answer is not %s's sent-email log", SentPath, SimName)
	}
	emails := make([]any, 0, len(*ans.Emails))
	for _, rec := range *ans.Emails {
		emails = append(emails, toEmail(rec).fact())
	}
	reasons := overflowReasons(after, ans.FirstKeptSeq, ans.More, ans.Total)
	fact := map[string]any{
		"count":    len(emails),
		"emails":   emails,
		"last_seq": *ans.LastSeq,
		"overflow": len(reasons) > 0,
	}
	if len(reasons) > 0 {
		fact["overflow_reason"] = strings.Join(reasons, "; ") + "; narrow the read with after, to or from"
	}
	scope := "every email"
	if len(filters) > 0 {
		scope = strings.Join(filters, ", ")
	}
	noun := "emails"
	if len(emails) == 1 {
		noun = "email"
	}
	summary := fmt.Sprintf("sent (%s) -> %d %s of %d recorded", scope, len(emails), noun, ans.Recorded)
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

func overflowReasons(after, firstKept uint64, more bool, total int) []string {
	var reasons []string
	if firstKept > 0 && after < firstKept-1 {
		reasons = append(reasons, fmt.Sprintf("emails %d to %d were dropped from the sim's log, which keeps the newest 10,000 emails and 128 MiB", after+1, firstKept-1))
	}
	if more {
		reasons = append(reasons, fmt.Sprintf("%d emails are in scope, and the sim answers at most 100 (12 MiB) at once", total))
	}
	return reasons
}

func normalize(a string) string {
	a = strings.TrimSpace(a)
	if p, err := mail.ParseAddress(a); err == nil {
		a = p.Address
	}
	return strings.ToLower(a)
}

func (d *Driver) do(ctx context.Context, path string) (int, []byte, error) {
	what := "GET " + strings.SplitN(path, "?", 2)[0]
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.base.Scheme+"://"+d.base.Host+strings.TrimSuffix(d.base.EscapedPath(), "/")+path, nil)
	if err != nil {
		return 0, nil, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %v", what, err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := d.client.Do(req)
	if err != nil {
		return 0, nil, requestError(ctx, what, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponse+1))
	if err != nil {
		return 0, nil, requestError(ctx, what, err)
	}
	if len(body) > MaxResponse {
		return 0, nil, protocol.Errorf(protocol.CauseResponseTooLarge, "%s returned more than %d bytes", what, MaxResponse)
	}
	return resp.StatusCode, body, nil
}

func requestError(ctx context.Context, what string, err error) *protocol.Error {
	var ne net.Error
	if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil || (errors.As(err, &ne) && ne.Timeout()) {
		return protocol.Errorf(protocol.CauseTimeout, "%s timed out", what)
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	if strings.Contains(err.Error(), "malformed HTTP") {
		return protocol.Lastingf(protocol.CauseUnreachable, "%s failed: the endpoint doesn't answer HTTP (%v), so it isn't %s", what, err, SimName)
	}
	return protocol.Errorf(protocol.CauseUnreachable, "%s failed: %v", what, err)
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	return protocol.Errorf(protocol.CauseInvalidRequest, "the ses driver opens no handles")
}
