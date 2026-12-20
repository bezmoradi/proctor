package lambda

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/schema"
	"github.com/bezmoradi/proctor/protocol/simprobe"
	"github.com/bezmoradi/proctor/protocol/urlport"
)

var Version = "0.0.0-dev"

const (
	Name     = "lambda"
	OpInvoke = "invoke"
	OpURL    = "url"

	ArgRule      = "LAMBDA-01"
	URLRule      = "LAMBDA-02"
	FunctionRule = "LAMBDA-03"
	PolicyRule   = "LAMBDA-04"
	EndpointRule = "LAMBDA-05"
	BusyRule     = "LAMBDA-06"

	MaxTimeout    = 15 * time.Minute
	AnswerMargin  = 2 * time.Second
	MaxEvent      = 6 << 20
	MaxPayload    = MaxEvent + 64<<10
	ExcerptBytes  = 2048
	InvokePath    = "/2015-03-31/functions/function/invocations"
	entryPrefix   = "functions: "
	targetPrefix  = "function/"
	maxFunctions  = 64
	dialTimeout   = 2 * time.Second
	unboundedWait = MaxTimeout + AnswerMargin
)

var (
	aliasRE     = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	hostLabelRE = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	digitsRE    = regexp.MustCompile(`^[0-9]+$`)
	awsSuffixes = []string{"amazonaws.com", "amazonaws.com.cn", "api.aws", "on.aws", "aws"}
)

var errorSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"type":    map[string]any{"type": "string"},
		"message": map[string]any{"type": "string"},
	},
	"required":             []string{"type", "message"},
	"additionalProperties": false,
}

var stringMap = map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}}

var InvokeArgs = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"function": map[string]any{"type": "string"},
		"event":    true,
	},
	"required":             []string{"function"},
	"additionalProperties": false,
}

var InvokeFact = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"status":      map[string]any{"type": "integer"},
		"result":      true,
		"result_text": map[string]any{"type": "string"},
		"error":       errorSchema,
	},
	"required":             []string{"status"},
	"additionalProperties": false,
}

var URLArgs = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"function":  map[string]any{"type": "string"},
		"method":    map[string]any{"type": "string", "enum": []any{"GET", "HEAD", "OPTIONS", "POST", "PUT", "PATCH", "DELETE"}},
		"path":      map[string]any{"type": "string"},
		"query":     stringMap,
		"headers":   stringMap,
		"body":      true,
		"body_text": map[string]any{"type": "string"},
	},
	"required":             []string{"function", "path"},
	"additionalProperties": false,
}

var URLFact = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"status":       map[string]any{"type": "integer"},
		"headers":      stringMap,
		"cookies":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"body":         true,
		"body_text":    map[string]any{"type": "string"},
		"body_invalid": map[string]any{"type": "string"},
		"error":        errorSchema,
	},
	"required":             []string{"status", "headers"},
	"additionalProperties": false,
}

var PolicySchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"functions": map[string]any{
			"type": "object",
			"additionalProperties": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"url":     map[string]any{"type": "boolean"},
					"shows":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"timeout": map[string]any{"type": "string"},
				},
				"additionalProperties": false,
			},
		},
		simprobe.Key: map[string]any{"type": "boolean"},
	},
	"required":             []string{"functions"},
	"additionalProperties": false,
}

var ConnectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"functions": map[string]any{
			"type": "object",
			"additionalProperties": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"endpoint": map[string]any{"type": "string"},
				},
				"required":             []string{"endpoint"},
				"additionalProperties": false,
			},
		},
	},
	"required":             []string{"functions"},
	"additionalProperties": false,
}

type function struct {
	URL     bool     `json:"url"`
	Shows   []string `json:"shows"`
	Timeout string   `json:"timeout"`

	timeout time.Duration
}

type policy struct {
	Functions map[string]*function `json:"functions"`
	SimTarget bool                 `json:"sim_target"`
}

type binding struct {
	Functions map[string]struct {
		Endpoint string `json:"endpoint"`
	} `json:"functions"`
}

type endpoint struct {
	alias  string
	origin string
	invoke string
	host   string
	addr   string
	slot   *slot
}

type Driver struct {
	policy    policy
	aliases   []string
	endpoints map[string]*endpoint
	client    *http.Client
	now       func() time.Time
}

func New() *Driver {
	return &Driver{now: time.Now}
}

func (d *Driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	return protocol.HelloResult{
		Name:     Name,
		Version:  Version,
		Protocol: protocol.Version,
		Operations: []protocol.Operation{{
			Name:       OpInvoke,
			Kind:       protocol.KindAct,
			ArgsSchema: InvokeArgs,
			FactSchema: InvokeFact,
			Credential: protocol.CredentialNone,
			Data:       []string{"$.event"},
			SecretArgs: []string{"$.event"},
		}, {
			Name:       OpURL,
			Kind:       protocol.KindByArgs,
			ArgsSchema: URLArgs,
			FactSchema: URLFact,
			Credential: protocol.CredentialOptional,
			Escape:     map[string]string{"$.path": protocol.EscapePathSegment},
			Redact:     []string{"$.cookies", "$.headers.set-cookie"},
			Data:       []string{"$.body", "$.body_text"},
			SecretArgs: []string{"$.headers", "$.body", "$.body_text"},
		}},
		PolicySchema:     PolicySchema,
		ConnectionSchema: ConnectionSchema,
	}, nil
}

func (d *Driver) Configure(ctx context.Context, p protocol.ConfigureParams) error {
	if len(p.Secrets) > 0 {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: the lambda driver takes no secrets from the binding, so no key may end in _env; the functions it invokes run without AWS credentials from Proctor (%s)", EndpointRule)
	}
	if err := d.parsePolicy(p.Policy); err != nil {
		return err
	}
	if p.Connection == nil {
		return nil
	}
	if err := d.parseBinding(p.Connection); err != nil {
		return err
	}
	dialer := &net.Dialer{Timeout: dialTimeout, Control: localOnly}
	d.client = &http.Client{
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         dialer.DialContext,
			DisableCompression:  true,
			MaxIdleConnsPerHost: 1,
			IdleConnTimeout:     30 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return nil
}

func (d *Driver) parsePolicy(raw any) error {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "policy: "+fmt.Sprintf(format, args...))
	}
	if raw == nil {
		return ruleError([]string{"policy: is required: name each function the driver may invoke, as functions: { <alias>: {} }"}, PolicyRule)
	}
	if found := schema.Check(PolicySchema, raw); len(found) > 0 {
		for _, m := range found {
			bad("%s", m)
		}
		return ruleError(msgs, PolicyRule)
	}
	var pol policy
	if err := protocol.Decode(raw, &pol); err != nil {
		return ruleError([]string{"policy: " + err.Error()}, PolicyRule)
	}
	if _, err := simprobe.Allowed(raw); err != nil {
		bad("%s", strings.TrimPrefix(err.Error(), "policy: "))
	}
	switch {
	case len(pol.Functions) == 0:
		bad("functions is empty; name at least one function, such as functions: { api: { url: true } }")
	case len(pol.Functions) > maxFunctions:
		bad("functions names %d functions; at most %d are allowed", len(pol.Functions), maxFunctions)
	}
	aliases := sortedKeys(pol.Functions)
	for _, alias := range aliases {
		f := pol.Functions[alias]
		if f == nil {
			f = &function{}
			pol.Functions[alias] = f
		}
		if !aliasRE.MatchString(alias) {
			bad("function alias %q must match %s", alias, aliasRE)
		}
		seen := map[string]bool{}
		for i, s := range f.Shows {
			switch {
			case s == alias:
				bad("functions.%s.shows[%d] names the function itself; a read of a function already counts for its own invocations", alias, i)
			case pol.Functions[s] == nil:
				bad("functions.%s.shows[%d] %q isn't a function the policy names (it names %s); name one of them", alias, i, s, strings.Join(aliases, ", "))
			case seen[s]:
				bad("functions.%s.shows names %q twice", alias, s)
			}
			seen[s] = true
		}
		if len(f.Shows) > 0 && !f.URL {
			bad("functions.%s.shows needs url: true: only a lambda.url read can show another function's invocations", alias)
		}
		if f.Timeout != "" {
			t, err := duration.Parse(f.Timeout)
			switch {
			case err != nil:
				bad("functions.%s.timeout %q isn't a duration with a unit (ms, s, m or h), such as 15s", alias, f.Timeout)
			case t < time.Second || t > MaxTimeout || t%time.Second != 0:
				bad("functions.%s.timeout must be a whole number of seconds from 1s to %s, as a Lambda function's timeout is, not %s", alias, "15m", f.Timeout)
			default:
				f.timeout = t
			}
		}
	}
	if len(msgs) > 0 {
		return ruleError(msgs, PolicyRule)
	}
	d.policy, d.aliases = pol, aliases
	return nil
}

func (d *Driver) parseBinding(raw any) error {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "connection: "+fmt.Sprintf(format, args...))
	}
	var b binding
	if err := protocol.Decode(raw, &b); err != nil {
		return ruleError([]string{"connection: " + err.Error() + "; the lambda binding has only functions: { <alias>: { endpoint: http://127.0.0.1:<port> } }"}, EndpointRule)
	}
	out := map[string]*endpoint{}
	slots := map[string]*slot{}
	for _, alias := range d.aliases {
		e, ok := b.Functions[alias]
		if !ok {
			bad("functions.%s is required: the policy names function %s, so give the address its emulator listens on, such as %s: { endpoint: \"http://127.0.0.1:9001\" }", alias, alias, alias)
			continue
		}
		u, why := checkEndpoint(e.Endpoint)
		if why != "" {
			bad("functions.%s.endpoint %q %s", alias, e.Endpoint, why)
			continue
		}
		addr := u.Host
		if u.Port() == "" {
			addr = net.JoinHostPort(u.Hostname(), "80")
		}
		if slots[addr] == nil {
			slots[addr] = newSlot()
		}
		out[alias] = &endpoint{alias: alias, origin: "http://" + u.Host, invoke: "http://" + u.Host + InvokePath, host: u.Hostname(), addr: addr, slot: slots[addr]}
	}
	for _, alias := range sortedKeys(b.Functions) {
		if d.policy.Functions[alias] == nil {
			bad("functions.%s names a function the policy doesn't (it names %s); remove it, or add it to the lambda driver's policy in proctor.yaml", alias, strings.Join(d.aliases, ", "))
		}
	}
	if len(msgs) > 0 {
		return ruleError(msgs, EndpointRule)
	}
	d.endpoints = out
	return nil
}

func checkEndpoint(text string) (*url.URL, string) {
	u, err := url.Parse(text)
	if err != nil {
		return nil, "isn't a URL"
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	for _, s := range awsSuffixes {
		if host == s || strings.HasSuffix(host, "."+s) {
			return nil, "is an AWS address; the lambda driver invokes only functions that run locally under the Lambda Runtime Interface Emulator, never AWS itself, so give the address of the emulator's container, such as http://127.0.0.1:9001"
		}
	}
	switch {
	case u.Scheme != "http":
		return nil, "must start with http://: the Runtime Interface Emulator serves plain HTTP, and the driver reaches nothing else"
	case u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Opaque != "":
		return nil, "must be only http://<host>:<port>, with no user, path, query or fragment; the driver adds the emulator's invocation path itself"
	case host == "":
		return nil, "names no host"
	}
	if err := urlport.Check(u); err != nil {
		return nil, "has an invalid " + err.Error()
	}
	if ip := net.ParseIP(host); ip != nil {
		if !ip.IsLoopback() {
			return nil, "is an IP address that isn't a loopback one; give 127.0.0.1 with the emulator's published port, or the container's service name on a shared network"
		}
		return u, ""
	}
	if !localName(host) {
		return nil, "names a host that isn't local: give a loopback address, localhost, a single-label container or service name such as api, or a name under .localhost or .internal"
	}
	return u, ""
}

func localName(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return validLabels(host)
	}
	if strings.HasSuffix(host, ".internal") {
		return validLabels(host)
	}
	return hostLabelRE.MatchString(host) && !digitsRE.MatchString(host)
}

func validLabels(host string) bool {
	for l := range strings.SplitSeq(host, ".") {
		if !hostLabelRE.MatchString(l) {
			return false
		}
	}
	return true
}

func localIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate()
}

func localOnly(network, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil || !localIP(ip) {
		return fmt.Errorf("the endpoint resolved to %s, which is neither a loopback nor a private address, so the driver didn't connect; point the endpoint at an emulator on this machine or a private network (%s)", host, EndpointRule)
	}
	return nil
}

func (d *Driver) PolicyEntries() []protocol.PolicyEntry {
	out := make([]protocol.PolicyEntry, 0, len(d.aliases))
	for _, a := range d.aliases {
		out = append(out, protocol.PolicyEntry{Key: entryPrefix + a, Rule: FunctionRule, Use: "a lambda.invoke or lambda.url step on function " + a})
	}
	return out
}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	var outside []string
	for _, alias := range sortedKeys(d.endpoints) {
		e := d.endpoints[alias]
		if ip := net.ParseIP(e.host); ip != nil {
			continue
		}
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, e.host)
		if err != nil {
			return protocol.ProveResult{Proofs: []protocol.Proof{{Name: "local_endpoints", Status: protocol.ProofFailed,
				Detail: fmt.Sprintf("function %s: host %s can't be resolved: %v", alias, e.host, err)}}}, nil
		}
		for _, a := range addrs {
			if !localIP(a.IP) {
				outside = append(outside, fmt.Sprintf("function %s: %s resolves to %s", alias, e.host, a.IP))
			}
		}
	}
	if len(outside) > 0 {
		return protocol.ProveResult{Proofs: []protocol.Proof{{Name: "local_endpoints", Status: protocol.ProofFailed,
			Detail: strings.Join(outside, "; ") + ", which is neither a loopback nor a private address; the driver invokes only functions that run locally, so point each endpoint at an emulator on this machine or a private network (" + EndpointRule + ")"}}}, nil
	}
	local := protocol.Proof{Name: "local_endpoints", Status: protocol.ProofProven,
		Detail: "every function's endpoint is a loopback address or a local name that resolves only to loopback or private addresses, and the driver sends no AWS credentials or signatures"}
	if len(d.endpoints) == 0 {
		return protocol.ProveResult{Proofs: []protocol.Proof{local}}, nil
	}
	return protocol.ProveResult{Proofs: []protocol.Proof{local, d.notSim(ctx)}}, nil
}

func (d *Driver) notSim(ctx context.Context) protocol.Proof {
	byOrigin := map[string][]string{}
	for _, alias := range sortedKeys(d.endpoints) {
		e := d.endpoints[alias]
		byOrigin[e.origin] = append(byOrigin[e.origin], alias)
	}
	found := map[string][]string{}
	for _, origin := range sortedKeys(byOrigin) {
		aliases := byOrigin[origin]
		p := simprobe.Probe(ctx, simprobe.Target{Origin: origin, Clients: []*http.Client{d.client}, Allowed: d.policy.SimTarget, Field: "the binding's " + fieldNames(aliases)})
		noun := "function "
		if len(aliases) > 1 {
			noun = "functions "
		}
		found[p.Status] = append(found[p.Status], noun+strings.Join(aliases, ", ")+": "+p.Detail)
	}
	for _, status := range []string{protocol.ProofFailed, protocol.ProofUnproven} {
		if len(found[status]) > 0 {
			return protocol.Proof{Name: simprobe.ProofName, Status: status, Detail: strings.Join(found[status], "; ")}
		}
	}
	return protocol.Proof{Name: simprobe.ProofName, Status: protocol.ProofProven, Detail: strings.Join(found[protocol.ProofProven], "; ")}
}

func fieldNames(aliases []string) string {
	names := make([]string, len(aliases))
	for i, a := range aliases {
		names[i] = "functions." + a + ".endpoint"
	}
	return strings.Join(names, " and ")
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	dialer := net.Dialer{Timeout: dialTimeout, Control: localOnly}
	for _, alias := range sortedKeys(d.endpoints) {
		e := d.endpoints[alias]
		c, err := dialer.DialContext(ctx, "tcp", e.addr)
		if err != nil {
			return protocol.ReadyResult{Ready: false, Detail: fmt.Sprintf("function %s: nothing accepts connections at %s: %v", alias, e.addr, err)}, nil
		}
		_ = c.Close()
	}
	return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("every function's emulator accepts connections (%s)", strings.Join(sortedKeys(d.endpoints), ", "))}, nil
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	return protocol.Errorf(protocol.CauseInvalidRequest, "the lambda driver opens no handles, so it has no %q to close", p.Handle)
}

func ruleError(msgs []string, rule string) error {
	return protocol.Lastingf(protocol.CauseInvalidRequest, "%s (%s)", strings.Join(msgs, "; "), rule)
}

func show(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
