package mailstub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/schema"
)

var Version = "0.0.0-dev"

const (
	Name          = "mailstub"
	SimName       = "proctor-sim-mail"
	OpSent        = "sent"
	OpIMAPLog     = "imap_log"
	OpSeed        = "seed"
	OpFail        = "fail"
	RoutesPath    = "/__proctor/routes"
	SentPath      = "/__proctor/sent"
	IMAPPath      = "/__proctor/imap"
	FaultsPath    = "/__proctor/faults"
	SeedsPath     = "/__proctor/seeds"
	SMTPTarget    = "smtp"
	IMAPTarget    = "imap"
	MaxResponse   = 15 << 20
	CallTimeout   = 10 * time.Second
	ReadyAttempt  = 3 * time.Second
	CleanupBudget = 1500 * time.Millisecond
	rule01        = "MAILSTUB-01"
	rule02        = "MAILSTUB-02"
	rule03        = "MAILSTUB-03"
)

var userNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._%+@-]{0,127}$`)

var ConnectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"endpoint":  map[string]any{"type": "string", "pattern": `^http://`},
		simFileConn: simFileSchema,
	},
	"required":             []string{"endpoint"},
	"additionalProperties": false,
}

type connection struct {
	Endpoint string   `json:"endpoint"`
	SimFile  *simFile `json:"sim_file"`
}

type opened struct {
	kind string
	what string
}

type Driver struct {
	base   *url.URL
	client *http.Client
	open   map[string]opened
	named  string
	want   *simFile
}

func New() *Driver {
	return &Driver{open: map[string]opened{}}
}

func (d *Driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	return protocol.HelloResult{
		Name:     Name,
		Version:  Version,
		Protocol: protocol.Version,
		Operations: []protocol.Operation{{
			Name:        OpSent,
			Kind:        protocol.KindObserve,
			ArgsSchema:  SentArgsSchema,
			FactSchema:  SentFactSchema,
			Credential:  protocol.CredentialNone,
			Accumulates: true,
			Scan:        []string{"$.emails[*].subject", "$.emails[*].text", "$.emails[*].html", "$.emails[*].headers", "$.emails[*].attachments", "$.refused[*].subject"},
		}, {
			Name:        OpIMAPLog,
			Kind:        protocol.KindObserve,
			ArgsSchema:  IMAPLogArgsSchema,
			FactSchema:  IMAPLogFactSchema,
			Credential:  protocol.CredentialNone,
			Accumulates: true,
			Scan:        []string{"$.commands[*].args"},
		}, {
			Name:        OpSeed,
			Kind:        protocol.KindAct,
			ArgsSchema:  SeedArgsSchema,
			FactSchema:  SeedFactSchema,
			OpensHandle: true,
			Credential:  protocol.CredentialNone,
		}, {
			Name:        OpFail,
			Kind:        protocol.KindAct,
			ArgsSchema:  FailArgsSchema,
			FactSchema:  FailFactSchema,
			OpensHandle: true,
			Credential:  protocol.CredentialNone,
		}},
		PolicySchema:     PolicySchema,
		ConnectionSchema: ConnectionSchema,
	}, nil
}

func (d *Driver) Configure(ctx context.Context, p protocol.ConfigureParams) error {
	named, err := parsePolicy(p.Policy)
	if err != nil {
		return err
	}
	d.named = named
	if p.Connection == nil {
		return nil
	}
	if len(p.Secrets) > 0 {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: the mailstub driver takes no secrets, so no key may end in _env; the sim reads each user's password from its own environment")
	}
	if msgs := schema.Check(ConnectionSchema, p.Connection); len(msgs) > 0 {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %s; endpoint is the sim's control API, http:// and its --control address, such as http://127.0.0.1:18197", strings.Join(msgs, "; "))
	}
	var c connection
	if err := protocol.Decode(p.Connection, &c); err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %v", err)
	}
	if err := checkSimFile(named, c.SimFile); err != nil {
		return err
	}
	d.want = c.SimFile
	base, err := url.Parse(c.Endpoint)
	switch {
	case err != nil:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint: %v", err)
	case base.Scheme != "http":
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint must be an http URL, the sim's control API (its --control address), not an SMTP or IMAP address")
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
	switch p.Op {
	case OpSent:
		return validateSent(p), nil
	case OpIMAPLog:
		return validateIMAPLog(p), nil
	case OpSeed:
		return validateSeed(p), nil
	case OpFail:
		return validateFail(p), nil
	}
	r := protocol.ValidateResult{Kind: protocol.KindObserve}
	r.Problems = append(r.Problems, protocol.Problem{Rule: "EXE-01", Path: "$.do", Message: fmt.Sprintf("unknown operation %q; the mailstub driver has %q, %q, %q and %q", p.Op, OpSent, OpIMAPLog, OpSeed, OpFail)})
	return r, nil
}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	if d.client == nil {
		return protocol.ProveResult{Proofs: []protocol.Proof{}}, nil
	}
	return proveSimFile(ctx, d.want, func(ctx context.Context) (string, map[string]string, bool, error) {
		ctx, cancel := context.WithTimeout(ctx, CallTimeout)
		defer cancel()
		rs, err := d.routes(ctx)
		if err != nil {
			return "", nil, false, err
		}
		return rs.SHA256, nil, false, nil
	})
}

type simUser struct {
	Name string `json:"name"`
}

type simRoutes struct {
	Sim       *string           `json:"sim"`
	Version   string            `json:"version"`
	SHA256    string            `json:"sha256"`
	Listeners map[string]string `json:"listeners"`
	Users     []simUser         `json:"users"`
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.client == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the mailstub driver has no connection")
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
	kinds := make([]string, 0, len(rs.Listeners))
	for k, v := range rs.Listeners {
		kinds = append(kinds, k+" "+v)
	}
	sort.Strings(kinds)
	return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("GET %s: %s %s (%s) with %d users, configuration sha256 %s", RoutesPath, SimName, rs.Version, strings.Join(kinds, ", "), len(rs.Users), rs.SHA256)}, nil
}

func (d *Driver) routes(ctx context.Context) (simRoutes, error) {
	status, body, err := d.do(ctx, http.MethodGet, RoutesPath, nil)
	if err != nil {
		return simRoutes{}, err
	}
	if status != http.StatusOK {
		e := protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s answered %d; the endpoint must be %s's control API (its --control address)", RoutesPath, status, SimName)
		e.Data.Lasting = status == http.StatusNotFound
		return simRoutes{}, e
	}
	var rs simRoutes
	if err := json.Unmarshal(body, &rs); err != nil || rs.Sim == nil {
		return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s didn't answer with %s's description; the endpoint must be %s's control API (its --control address)", RoutesPath, SimName, SimName)
	}
	others := map[string]string{"proctor-sim-http": "stub", "proctor-sim-ws": "wsstub", "proctor-sim-oidc": "oidcstub"}
	switch {
	case *rs.Sim == SimName:
		return rs, nil
	case others[*rs.Sim] != "":
		return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered as %s, and the mailstub driver reads %s; read %s with a driver declared as official: %s, or point the endpoint at %s's --control address", RoutesPath, *rs.Sim, SimName, *rs.Sim, others[*rs.Sim], SimName)
	}
	return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered as %q, and the mailstub driver reads %s; point the endpoint at %s's --control address", RoutesPath, *rs.Sim, SimName, SimName)
}

func (d *Driver) do(ctx context.Context, method, path string, payload []byte) (int, []byte, error) {
	what := method + " " + strings.SplitN(path, "?", 2)[0]
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, d.base.Scheme+"://"+d.base.Host+strings.TrimSuffix(d.base.EscapedPath(), "/")+path, rd)
	if err != nil {
		return 0, nil, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %v", what, err)
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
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
		return protocol.Lastingf(protocol.CauseUnreachable, "%s failed: the endpoint doesn't answer HTTP (%v), so it isn't %s's control API; an SMTP or IMAP port answers this way, so give the sim's --control address", what, err, SimName)
	}
	return protocol.Errorf(protocol.CauseUnreachable, "%s failed: %v", what, err)
}

type simError struct {
	Error string         `json:"error"`
	Code  string         `json:"code"`
	Fault map[string]any `json:"fault"`
}

func readSimError(body []byte) simError {
	var e simError
	_ = json.Unmarshal(body, &e)
	return e
}

func (d *Driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	if d.client == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the mailstub driver has no connection")
	}
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	switch p.Op {
	case OpSent:
		return d.sent(ctx, p)
	case OpIMAPLog:
		return d.imapLog(ctx, p)
	case OpSeed:
		return d.seed(ctx, p)
	case OpFail:
		return d.fail(ctx, p)
	}
	return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "unknown operation %q", p.Op)
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	if d.client == nil {
		return protocol.Errorf(protocol.CauseNotConfigured, "the mailstub driver has no connection")
	}
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	err := d.remove(ctx, p.Handle)
	if err == nil {
		delete(d.open, p.Handle)
	}
	return err
}

func (d *Driver) remove(ctx context.Context, id string) error {
	path, unknown := FaultsPath, "unknown_fault"
	if strings.HasPrefix(id, "seed-") {
		path, unknown = SeedsPath, "unknown_seed"
	}
	status, body, err := d.do(ctx, http.MethodDelete, path+"/"+url.PathEscape(id), nil)
	if err != nil {
		return err
	}
	switch status {
	case http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		if readSimError(body).Code == unknown {
			return nil
		}
	}
	return protocol.Errorf(protocol.CauseUnreadableResponse, "DELETE %s/%s answered %d: %s", path, id, status, readSimError(body).Error)
}

func (d *Driver) Shutdown() {
	if d.client == nil || len(d.open) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), CleanupBudget)
	defer cancel()
	ids := make([]string, 0, len(d.open))
	for id := range d.open {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if err := d.remove(ctx, id); err != nil {
			fmt.Fprintf(os.Stderr, "mailstub: couldn't delete %s %s (%s) at shutdown: %v; it ends at its expiry\n", d.open[id].kind, id, d.open[id].what, err)
			continue
		}
		delete(d.open, id)
	}
}
