package fake

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/cabundle"
	"github.com/bezmoradi/proctor/protocol/plural"
	"github.com/bezmoradi/proctor/protocol/schema"
	"github.com/bezmoradi/proctor/protocol/urlport"
)

var Version = "0.0.0-dev"

const (
	Name          = "fake"
	SimName       = "proctor-sim"
	RuleArgs      = "FAKE-01"
	RuleUnknown   = "FAKE-02"
	RuleOverlap   = "FAKE-03"
	RuleLine      = "FAKE-04"
	RuleBinding   = "FAKE-05"
	RuleFile      = "FAKE-06"
	RuleExpired   = "FAKE-07"
	RuleUnbuilt   = "FAKE-08"
	RuleSimFile   = "SIM-01"
	CallTimeout   = 10 * time.Second
	ReadyAttempt  = 3 * time.Second
	CleanupBudget = 1500 * time.Millisecond
)

type opened struct {
	path    string
	what    string
	left    bool
	answers bool
	since   uint64
	unasked bool
}

type Driver struct {
	mode   string
	spec   modeSpec
	named  string
	redact []redaction

	base   *url.URL
	client *http.Client
	want   *simFile
	open   map[string]opened

	repo   *location
	book   *book
	folder *folder
}

func New() *Driver {
	return &Driver{open: map[string]opened{}}
}

func (d *Driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	control := func(name string, args argsSchema) protocol.Operation {
		return protocol.Operation{Name: name, Kind: protocol.KindAct, ArgsSchema: args.compiled, FactSchema: ControlFactSchema, OpensHandle: true, Credential: protocol.CredentialNone}
	}
	return protocol.HelloResult{
		Name:     Name,
		Version:  Version,
		Protocol: protocol.Version,
		Operations: []protocol.Operation{{
			Name:        OpReceived,
			Kind:        protocol.KindObserve,
			ArgsSchema:  ReceivedArgsSchema.compiled,
			FactSchema:  ReceivedFactSchema,
			Credential:  protocol.CredentialNone,
			Accumulates: true,
			Scan:        []string{"$.entries[*]"},
		},
			control(OpFail, failArgsSchema),
			control(OpRespond, RespondArgsSchema),
			control(OpScript, scriptArgsSchema),
			control(OpLogin, LoginArgsSchema),
			control(OpSeed, SeedArgsSchema),
		},
		PolicySchema:     PolicySchema,
		ConnectionSchema: ConnectionSchema,
	}, nil
}

func (d *Driver) Configure(ctx context.Context, p protocol.ConfigureParams) error {
	pol, err := parsePolicy(p.Policy)
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%v", err)
	}
	d.mode, d.spec, d.named, d.redact = pol.mode, modes[pol.mode], pol.file, pol.redact
	if p.Connection == nil {
		return nil
	}
	if len(p.Secrets) > 0 {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: the fake driver takes no secrets; remove each <NAME>_env key from its binding (%s)", RuleBinding)
	}
	if msgs := schema.Check(ConnectionSchema, p.Connection); len(msgs) > 0 {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %s (%s)", strings.Join(msgs, "; "), RuleBinding)
	}
	if d.spec.sim {
		return d.configureSim(p.Connection)
	}
	return d.configureFile(p.Connection)
}

func (d *Driver) configureSim(raw any) error {
	var c struct {
		Endpoint   string   `json:"endpoint"`
		CABundle   string   `json:"ca_bundle"`
		SimFile    *simFile `json:"sim_file"`
		File       *string  `json:"file"`
		Folder     *string  `json:"folder"`
		Repository any      `json:"repository"`
	}
	if err := protocol.Decode(raw, &c); err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %v (%s)", err, RuleBinding)
	}
	switch {
	case c.File != nil || c.Folder != nil:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: file and folder name the JSONL file of mode custom or spy, and this fake's mode is %s, which reads %s %s at endpoint (%s)", d.mode, SimName, d.mode, RuleBinding)
	case c.Repository != nil:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: repository is set by Proctor, and only for mode custom or spy; remove it (%s)", RuleBinding)
	case c.Endpoint == "":
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint is required: the address of %s %s's control API, such as http://127.0.0.1:18194 (%s)", SimName, d.mode, RuleBinding)
	}
	if err := checkSimFile(d.named, d.spec.settings, c.SimFile); err != nil {
		return err
	}
	d.want = c.SimFile
	base, err := url.Parse(c.Endpoint)
	switch {
	case err != nil:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint: %v (%s)", err, RuleBinding)
	case base.Scheme != "http" && base.Scheme != "https":
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint must be an http or https URL (%s)", RuleBinding)
	case base.Scheme == "https" && !d.spec.tls:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint must be an http URL: %s %s serves its control API over plain HTTP (%s)", SimName, d.mode, RuleBinding)
	case base.Host == "":
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint has no host (%s)", RuleBinding)
	case urlport.Check(base) != nil:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint has an invalid %v (%s)", urlport.Check(base), RuleBinding)
	case base.User != nil || base.RawQuery != "" || base.Fragment != "" || base.ForceQuery:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint can't contain credentials, a query or a fragment (%s)", RuleBinding)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	if c.CABundle != "" {
		if !d.spec.tls {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: ca_bundle is set, and %s %s serves its control API over plain HTTP; remove it (%s)", SimName, d.mode, RuleBinding)
		}
		if base.Scheme != "https" {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: ca_bundle is set but the endpoint is not https (%s)", RuleBinding)
		}
		pool, err := cabundle.Load(c.CABundle)
		if err != nil {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: ca_bundle %s %v (%s)", c.CABundle, err, RuleBinding)
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	d.base = base
	d.client = &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return nil
}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	switch {
	case d.spec.sim && d.client != nil && d.spec.settings:
		return proveSimFile(ctx, d.named, d.want, func(ctx context.Context) (string, map[string]string, bool, error) {
			ctx, cancel := context.WithTimeout(ctx, CallTimeout)
			defer cancel()
			rs, err := d.routes(ctx)
			if err != nil {
				return "", nil, false, err
			}
			if rs.Files == nil {
				return rs.SHA256, nil, false, nil
			}
			return rs.SHA256, *rs.Files, true, nil
		})
	case !d.spec.sim && d.settled():
		return protocol.ProveResult{Proofs: []protocol.Proof{d.rootedProof()}}, nil
	}
	return protocol.ProveResult{Proofs: []protocol.Proof{}}, nil
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if !d.spec.sim {
		return d.readyFile()
	}
	if d.client == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the fake driver has no connection")
	}
	ctx, cancel := context.WithTimeout(ctx, ReadyAttempt)
	defer cancel()
	rs, err := d.routes(ctx)
	if err != nil {
		if e, ok := errors.AsType[*protocol.Error](err); ok {
			return protocol.ReadyResult{Detail: e.Message, Lasting: e.Data.Lasting}, nil
		}
		return protocol.ReadyResult{Detail: err.Error()}, nil
	}
	return protocol.ReadyResult{Ready: true, Detail: d.readyDetail(rs)}, nil
}

func (d *Driver) readyDetail(rs simRoutes) string {
	head := fmt.Sprintf("GET %s: %s %s %s", RoutesPath, SimName, d.mode, rs.Version)
	switch d.mode {
	case ModeHTTP, ModeWS:
		return fmt.Sprintf("%s with %s, route file sha256 %s", head, plural.Count(len(rs.Routes), "route"), rs.SHA256)
	case ModeGRPC:
		return fmt.Sprintf("%s with %s over %s, route file sha256 %s", head, plural.Count(len(rs.Routes), "route"), plural.Count(len(rs.Methods), "method"), rs.SHA256)
	case ModeOIDC:
		return fmt.Sprintf("%s, issuer %s, with %s and %s, configuration sha256 %s", head, rs.Issuer, plural.Count(len(rs.Clients), "client"), plural.Count(len(rs.userNames()), "user"), rs.SHA256)
	case ModeMail:
		kinds := make([]string, 0, len(rs.Listeners))
		for k, v := range rs.Listeners {
			kinds = append(kinds, k+" "+v)
		}
		sort.Strings(kinds)
		return fmt.Sprintf("%s (%s) with %s, configuration sha256 %s", head, strings.Join(kinds, ", "), plural.Count(len(rs.userNames()), "user"), rs.SHA256)
	case ModeMCP:
		return fmt.Sprintf("%s with %s, file sha256 %s", head, plural.Count(len(rs.Servers), "server"), rs.SHA256)
	case ModeSES:
		ids := "any sender"
		if len(rs.Identities) > 0 {
			ids = strings.Join(rs.Identities, ", ")
		}
		return fmt.Sprintf("%s (verified identities: %s)", head, ids)
	}
	return head
}

func (d *Driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	if d.mode == "" {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the fake driver has no policy")
	}
	if !d.spec.has(p.Op) {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: mode %s has no operation %q; it has %s", RuleArgs, d.mode, p.Op, strings.Join(d.spec.ops, ", "))
	}
	if p.Credential != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "fake.%s takes no credential", p.Op)
	}
	if !d.spec.sim {
		return d.receivedFile(ctx, p)
	}
	if d.client == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the fake driver has no connection")
	}
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	switch p.Op {
	case OpReceived:
		return d.receivedSim(ctx, p)
	case OpFail:
		switch d.mode {
		case ModeHTTP:
			return d.httpFail(ctx, p)
		case ModeGRPC:
			return d.grpcFail(ctx, p)
		}
		return d.mailFail(ctx, p)
	case OpRespond:
		return d.respond(ctx, p)
	case OpScript:
		if d.mode == ModeMCP {
			return d.mcpScript(ctx, p)
		}
		return d.script(ctx, p)
	case OpLogin:
		return d.login(ctx, p)
	case OpSeed:
		return d.seed(ctx, p)
	}
	return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "unknown operation %q", p.Op)
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	if d.client == nil {
		return protocol.Errorf(protocol.CauseInvalidRequest, "mode %s opens no handles", d.mode)
	}
	o, known := d.open[p.Handle]
	if !known {
		o = opened{path: d.controlPath()}
	}
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	unbuilt := d.unbuiltSinceOpen(ctx, o)
	err := d.deleteControl(ctx, o, p.Handle)
	if err != nil {
		if known {
			o = d.open[p.Handle]
			o.left = true
			d.open[p.Handle] = o
		}
		if failed, ok := errors.AsType[*protocol.Error](err); ok && unbuilt != nil {
			failed.Message += fmt.Sprintf("; before that, %v", unbuilt)
		}
		return err
	}
	delete(d.open, p.Handle)
	return unbuilt
}

func (d *Driver) controlPath() string {
	switch d.mode {
	case ModeWS, ModeMCP:
		return ScriptsPath
	case ModeOIDC:
		return LoginsPath
	}
	return FaultsPath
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
		o := d.open[id]
		if err := d.deleteControl(ctx, o, id); err != nil {
			fmt.Fprintf(os.Stderr, "fake: couldn't delete %s on %s at shutdown: %v; it ends at its expiry\n", id, o.what, err)
			continue
		}
		delete(d.open, id)
	}
}
