package oidcstub

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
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
	Name          = "oidcstub"
	SimName       = "proctor-sim-oidc"
	OpReceived    = "received"
	OpLogin       = "login"
	RoutesPath    = "/__proctor/routes"
	ReceivedPath  = "/__proctor/received"
	LoginsPath    = "/__proctor/logins"
	ClientsTarget = "clients"
	MaxResponse   = 15 << 20
	CallTimeout   = 10 * time.Second
	ReadyAttempt  = 3 * time.Second
	CleanupBudget = 1500 * time.Millisecond
)

var (
	clientIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~-]{0,127}$`)
	userIDRE   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
)

var ConnectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"endpoint":  map[string]any{"type": "string", "pattern": `^https?://`},
		"ca_bundle": map[string]any{"type": "string"},
		simFileConn: simFileSchema,
	},
	"required":             []string{"endpoint"},
	"additionalProperties": false,
}

type connection struct {
	Endpoint string   `json:"endpoint"`
	CABundle string   `json:"ca_bundle"`
	SimFile  *simFile `json:"sim_file"`
}

type Driver struct {
	base   *url.URL
	client *http.Client
	open   map[string]string
	named  string
	want   *simFile
}

func New() *Driver {
	return &Driver{open: map[string]string{}}
}

func (d *Driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	return protocol.HelloResult{
		Name:     Name,
		Version:  Version,
		Protocol: protocol.Version,
		Operations: []protocol.Operation{{
			Name:        OpReceived,
			Kind:        protocol.KindObserve,
			ArgsSchema:  ReceivedArgsSchema,
			FactSchema:  ReceivedFactSchema,
			Credential:  protocol.CredentialNone,
			Accumulates: true,
			Scan:        []string{"$.requests[*].path", "$.requests[*].query", "$.requests[*].headers", "$.requests[*].form", "$.requests[*].body_text"},
		}, {
			Name:        OpLogin,
			Kind:        protocol.KindAct,
			ArgsSchema:  LoginArgsSchema,
			FactSchema:  LoginFactSchema,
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
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: the oidcstub driver takes no secrets, so no key may end in _env")
	}
	if msgs := schema.Check(ConnectionSchema, p.Connection); len(msgs) > 0 {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %s", strings.Join(msgs, "; "))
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
	case base.Scheme != "http" && base.Scheme != "https":
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint must be an http or https URL, the sim's control API, not the issuer URL the application uses (though both may be the same address)")
	case base.Host == "":
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint has no host")
	case base.User != nil || base.RawQuery != "" || base.Fragment != "" || base.ForceQuery:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: endpoint can't contain credentials, a query or a fragment")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	if c.CABundle != "" {
		if base.Scheme != "https" {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: ca_bundle is set but the endpoint is not https")
		}
		pem, err := os.ReadFile(c.CABundle)
		if err != nil {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: ca_bundle can't be read: %v", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: ca_bundle %s holds no PEM certificate", c.CABundle)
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

func (d *Driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	switch p.Op {
	case OpReceived:
		return validateReceived(p), nil
	case OpLogin:
		return validateLogin(p), nil
	}
	r := protocol.ValidateResult{Kind: protocol.KindObserve}
	r.Problems = append(r.Problems, protocol.Problem{Rule: "EXE-01", Path: "$.do", Message: fmt.Sprintf("unknown operation %q; the oidcstub driver has %q and %q", p.Op, OpLogin, OpReceived)})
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

type simRoutes struct {
	Sim     *string  `json:"sim"`
	Version string   `json:"version"`
	SHA256  string   `json:"sha256"`
	Issuer  string   `json:"issuer"`
	Clients []string `json:"clients"`
	Users   []string `json:"users"`
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.client == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the oidcstub driver has no connection")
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
	return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("GET %s: %s %s, issuer %s, with %d clients and %d users, configuration sha256 %s", RoutesPath, SimName, rs.Version, rs.Issuer, len(rs.Clients), len(rs.Users), rs.SHA256)}, nil
}

func (d *Driver) routes(ctx context.Context) (simRoutes, error) {
	status, body, err := d.do(ctx, http.MethodGet, RoutesPath, nil)
	if err != nil {
		return simRoutes{}, err
	}
	if status == http.StatusBadRequest && bytes.Contains(body, []byte("HTTP request to an HTTPS server")) {
		return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered 400: the endpoint serves HTTPS, and the binding's endpoint is http://; write it as https:// and give the sim's CA (its --ca-out file) as ca_bundle", RoutesPath)
	}
	if status != http.StatusOK {
		e := protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s answered %d; the endpoint must be %s", RoutesPath, status, SimName)
		e.Data.Lasting = status == http.StatusNotFound
		return simRoutes{}, e
	}
	var rs simRoutes
	if err := json.Unmarshal(body, &rs); err != nil || rs.Sim == nil {
		return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s didn't answer with %s's route list; the endpoint must be %s", RoutesPath, SimName, SimName)
	}
	switch *rs.Sim {
	case SimName:
		return rs, nil
	case "proctor-sim-http":
		return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered as %s, and the oidcstub driver reads %s; read %s with a driver declared as official: stub, or point the endpoint at %s", RoutesPath, *rs.Sim, SimName, *rs.Sim, SimName)
	case "proctor-sim-ws":
		return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered as %s, and the oidcstub driver reads %s; read %s with a driver declared as official: wsstub, or point the endpoint at %s", RoutesPath, *rs.Sim, SimName, *rs.Sim, SimName)
	}
	return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered as %q, and the oidcstub driver reads %s; point the endpoint at %s", RoutesPath, *rs.Sim, SimName, SimName)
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
	var rh tls.RecordHeaderError
	var cv *tls.CertificateVerificationError
	var ua x509.UnknownAuthorityError
	var he x509.HostnameError
	var ci x509.CertificateInvalidError
	switch {
	case strings.Contains(err.Error(), "server gave HTTP response to HTTPS client"):
		return protocol.Lastingf(protocol.CauseUnreachable, "%s failed: the endpoint answered plain HTTP, and the binding's endpoint is https://, so it isn't %s serving TLS; write it as http://, or start the sim with --tls-name or --cert", what, SimName)
	case errors.As(err, &rh):
		return protocol.Lastingf(protocol.CauseUnreachable, "%s failed: the endpoint doesn't speak TLS (%v), so it isn't %s serving TLS; check the endpoint's port and scheme", what, err, SimName)
	case errors.As(err, &cv), errors.As(err, &ua), errors.As(err, &he), errors.As(err, &ci):
		return protocol.Lastingf(protocol.CauseUnreachable, "%s failed: %v; give the CA that signs the sim's certificate (its --ca-out file) as ca_bundle, and name the endpoint by a host name the certificate holds", what, err)
	case strings.Contains(err.Error(), "malformed HTTP"):
		return protocol.Lastingf(protocol.CauseUnreachable, "%s failed: the endpoint doesn't answer HTTP (%v), so it isn't %s; if it serves TLS, write the endpoint as https://", what, err, SimName)
	}
	return protocol.Errorf(protocol.CauseUnreachable, "%s failed: %v", what, err)
}

type simError struct {
	Error string `json:"error"`
	Code  string `json:"code"`
	Login *struct {
		ID        string `json:"id"`
		Client    string `json:"client"`
		ExpiresAt string `json:"expires_at"`
	} `json:"login"`
}

func readSimError(body []byte) simError {
	var e simError
	_ = json.Unmarshal(body, &e)
	return e
}

func (d *Driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	if d.client == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the oidcstub driver has no connection")
	}
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	switch p.Op {
	case OpReceived:
		return d.received(ctx, p)
	case OpLogin:
		return d.login(ctx, p)
	}
	return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "unknown operation %q", p.Op)
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	if d.client == nil {
		return protocol.Errorf(protocol.CauseNotConfigured, "the oidcstub driver has no connection")
	}
	ctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	err := d.deleteLogin(ctx, p.Handle)
	if err == nil {
		delete(d.open, p.Handle)
	}
	return err
}

func (d *Driver) deleteLogin(ctx context.Context, id string) error {
	status, body, err := d.do(ctx, http.MethodDelete, LoginsPath+"/"+url.PathEscape(id), nil)
	if err != nil {
		return err
	}
	switch status {
	case http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		if readSimError(body).Code == "unknown_login" {
			return nil
		}
	}
	return protocol.Errorf(protocol.CauseUnreadableResponse, "DELETE %s/%s answered %d: %s", LoginsPath, id, status, readSimError(body).Error)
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
		if err := d.deleteLogin(ctx, id); err != nil {
			fmt.Fprintf(os.Stderr, "oidcstub: couldn't delete login %s on client %s at shutdown: %v; it ends at its expiry\n", id, d.open[id], err)
			continue
		}
		delete(d.open, id)
	}
}
