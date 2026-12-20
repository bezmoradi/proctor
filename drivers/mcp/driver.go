package mcp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/simprobe"
	"github.com/bezmoradi/proctor/protocol/urlport"
)

var Version = "0.0.0-dev"

const (
	Name            = "mcp"
	OpConnect       = "connect"
	OpListTools     = "list_tools"
	OpListResources = "list_resources"
	OpListPrompts   = "list_prompts"
	OpReadResource  = "read_resource"
	OpCallTool      = "call_tool"
	OpRequest       = "request"

	ArgRule     = "MCP-01"
	DeclareRule = "MCP-02"
	PolicyRule  = "MCP-03"
	BindingRule = "MCP-04"
	HeaderRule  = "MCP-05"

	DefaultVersion   = "2025-11-25"
	MaxAnswer        = 10 << 20
	MaxNotifications = 1000
	MaxPages         = 100
	MaxEntries       = 200
	TextBytes        = 64 << 10
	ExcerptBytes     = 4 << 10
	maxCABundle      = 1 << 20
	readyTimeout     = 3 * time.Second
	clientName       = "proctor-driver-mcp"
	sessionHeader    = "mcp-session-id"
)

var errorSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"code":    map[string]any{"type": "integer"},
		"message": map[string]any{"type": "string"},
		"data":    true,
	},
	"additionalProperties": false,
}

var notificationsSchema = map[string]any{
	"type": "array",
	"items": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"method": map[string]any{"type": "string"},
			"params": true,
		},
		"additionalProperties": false,
	},
}

var stringMap = map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}}

var stringLists = map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}

var redactHeaders = []string{"$.headers.set-cookie"}

func closed(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func answerFact(extra map[string]any) map[string]any {
	props := map[string]any{
		"status":         map[string]any{"type": "integer"},
		"headers":        stringLists,
		"error":          errorSchema,
		"body_text":      map[string]any{"type": "string"},
		"body_truncated": map[string]any{"type": "boolean"},
		"notifications":  notificationsSchema,
	}
	maps.Copy(props, extra)
	return closed(props, "status", "headers", "error")
}

var metaArg = map[string]any{"type": "object"}

var ConnectArgs = closed(map[string]any{
	"path":             map[string]any{"type": "string"},
	"protocol_version": map[string]any{"type": "string"},
	"headers":          stringMap,
}, "path")

var ListArgs = closed(map[string]any{"meta": metaArg})

var ReadResourceArgs = closed(map[string]any{
	"uri":  map[string]any{"type": "string"},
	"meta": metaArg,
}, "uri")

var CallToolArgs = closed(map[string]any{
	"name":      map[string]any{"type": "string"},
	"arguments": map[string]any{"type": "object"},
	"meta":      metaArg,
}, "name")

var RequestArgs = closed(map[string]any{
	"method": map[string]any{"type": "string"},
	"params": map[string]any{"type": "object"},
}, "method")

var ConnectFact = closed(map[string]any{
	"status":           map[string]any{"type": "integer"},
	"headers":          stringLists,
	"connected":        map[string]any{"type": "boolean"},
	"session":          map[string]any{"type": "boolean"},
	"protocol_version": map[string]any{"type": "string"},
	"server_info":      map[string]any{"type": "object"},
	"capabilities":     map[string]any{"type": "object"},
	"instructions":     map[string]any{"type": "string"},
	"error":            errorSchema,
	"body_text":        map[string]any{"type": "string"},
	"body_truncated":   map[string]any{"type": "boolean"},
}, "status", "headers", "connected", "session", "error")

var ToolsFact = answerFact(map[string]any{
	"count": map[string]any{"type": "integer"},
	"names": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	"tools": map[string]any{"type": "array", "items": closed(map[string]any{
		"name":          map[string]any{"type": "string"},
		"title":         map[string]any{"type": "string"},
		"description":   map[string]any{"type": "string"},
		"input_schema":  map[string]any{"type": "object"},
		"output_schema": map[string]any{"type": "object"},
		"annotations":   map[string]any{"type": "object"},
	})},
})

var ResourcesFact = answerFact(map[string]any{
	"count": map[string]any{"type": "integer"},
	"uris":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	"resources": map[string]any{"type": "array", "items": closed(map[string]any{
		"uri":         map[string]any{"type": "string"},
		"name":        map[string]any{"type": "string"},
		"title":       map[string]any{"type": "string"},
		"description": map[string]any{"type": "string"},
		"mime_type":   map[string]any{"type": "string"},
		"size":        map[string]any{"type": "integer"},
	})},
})

var PromptsFact = answerFact(map[string]any{
	"count": map[string]any{"type": "integer"},
	"names": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	"prompts": map[string]any{"type": "array", "items": closed(map[string]any{
		"name":        map[string]any{"type": "string"},
		"title":       map[string]any{"type": "string"},
		"description": map[string]any{"type": "string"},
		"arguments": map[string]any{"type": "array", "items": closed(map[string]any{
			"name":        map[string]any{"type": "string"},
			"description": map[string]any{"type": "string"},
			"required":    map[string]any{"type": "boolean"},
		})},
	})},
})

var ReadResourceFact = answerFact(map[string]any{
	"contents": map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
	"text":     map[string]any{"type": "string"},
	"json":     true,
})

var CallToolFact = answerFact(map[string]any{
	"is_error":   map[string]any{"type": "boolean"},
	"text":       map[string]any{"type": "string"},
	"json":       true,
	"content":    map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
	"structured": true,
	"meta":       map[string]any{"type": "object"},
})

var RequestFact = answerFact(map[string]any{
	"result": true,
})

var entrySchema = closed(map[string]any{
	"kind":        map[string]any{"type": "string", "enum": []any{protocol.KindAct, protocol.KindObserve}},
	"targets":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	"destructive": map[string]any{"type": "boolean"},
}, "kind")

var PolicySchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"tools":      map[string]any{"type": "object", "additionalProperties": entrySchema},
		"methods":    map[string]any{"type": "object", "additionalProperties": entrySchema},
		simprobe.Key: map[string]any{"type": "boolean"},
	},
	"additionalProperties": false,
}

var ConnectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"base_url":   map[string]any{"type": "string"},
		"user_agent": map[string]any{"type": "string"},
		"ca_bundle":  map[string]any{"type": "string"},
	},
	"required":             []string{"base_url", "user_agent"},
	"additionalProperties": false,
}

type binding struct {
	BaseURL   string `json:"base_url"`
	UserAgent string `json:"user_agent"`
	CABundle  string `json:"ca_bundle"`
}

type Driver struct {
	policy    policy
	base      *url.URL
	userAgent string
	client    *http.Client

	mu       sync.Mutex
	sessions map[string]*session
	opened   int
}

func New() *Driver {
	return &Driver{sessions: map[string]*session{}}
}

func operations() []protocol.Operation {
	return []protocol.Operation{
		{
			Name: OpConnect, Kind: protocol.KindAct, ArgsSchema: ConnectArgs, FactSchema: ConnectFact,
			OpensHandle: true, Credential: protocol.CredentialOptional,
			Escape:     map[string]string{"$.path": protocol.EscapePathSegment},
			SecretArgs: []string{"$.headers"}, Redact: redactHeaders,
		},
		{Name: OpListTools, Kind: protocol.KindObserve, ArgsSchema: ListArgs, FactSchema: ToolsFact, UsesHandle: true, Credential: protocol.CredentialNone, Redact: redactHeaders},
		{Name: OpListResources, Kind: protocol.KindObserve, ArgsSchema: ListArgs, FactSchema: ResourcesFact, UsesHandle: true, Credential: protocol.CredentialNone, Redact: redactHeaders},
		{Name: OpListPrompts, Kind: protocol.KindObserve, ArgsSchema: ListArgs, FactSchema: PromptsFact, UsesHandle: true, Credential: protocol.CredentialNone, Redact: redactHeaders},
		{Name: OpReadResource, Kind: protocol.KindObserve, ArgsSchema: ReadResourceArgs, FactSchema: ReadResourceFact, UsesHandle: true, Credential: protocol.CredentialNone, Redact: redactHeaders},
		{
			Name: OpCallTool, Kind: protocol.KindByArgs, ArgsSchema: CallToolArgs, FactSchema: CallToolFact,
			UsesHandle: true, Credential: protocol.CredentialNone,
			Data: []string{"$.arguments"}, SecretArgs: []string{"$.arguments"}, Redact: redactHeaders,
		},
		{
			Name: OpRequest, Kind: protocol.KindByArgs, ArgsSchema: RequestArgs, FactSchema: RequestFact,
			UsesHandle: true, Credential: protocol.CredentialNone,
			Data: []string{"$.params"}, SecretArgs: []string{"$.params"}, Redact: redactHeaders,
		},
	}
}

func (d *Driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	return protocol.HelloResult{
		Name:             Name,
		Version:          Version,
		Protocol:         protocol.Version,
		Operations:       operations(),
		PolicySchema:     PolicySchema,
		ConnectionSchema: ConnectionSchema,
	}, nil
}

func (d *Driver) Configure(ctx context.Context, p protocol.ConfigureParams) error {
	if len(p.Secrets) > 0 {
		return ruleError([]string{"connection: the mcp driver takes no secrets from the binding, so no key may end in _env; a step's identity gives the credential, and a header the server needs beside it goes in mcp.connect's headers as ${secret.<name>}"}, BindingRule)
	}
	pol, err := parsePolicy(p.Policy)
	if err != nil {
		return err
	}
	d.policy = pol
	if p.Connection == nil {
		return nil
	}
	return d.parseBinding(p.Connection)
}

func (d *Driver) parseBinding(raw any) error {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "connection: "+fmt.Sprintf(format, args...))
	}
	var b binding
	if err := protocol.Decode(raw, &b); err != nil {
		return ruleError([]string{"connection: " + err.Error() + "; the mcp binding has base_url, user_agent and ca_bundle"}, BindingRule)
	}
	base, why := checkBaseURL(b.BaseURL)
	if why != "" {
		bad("base_url %q %s", b.BaseURL, why)
	}
	switch {
	case strings.TrimSpace(b.UserAgent) == "":
		bad("user_agent is required, such as user_agent: proctor-e2e, so the server's log can tell Proctor's requests apart")
	case hasControl(b.UserAgent):
		bad("user_agent holds a control character")
	}
	var roots *x509.CertPool
	if b.CABundle != "" {
		switch {
		case base != nil && base.Scheme != "https":
			bad("ca_bundle applies only to an https base_url; leave it out, or use https")
		default:
			pool, err := loadCABundle(b.CABundle)
			if err != nil {
				bad("ca_bundle %s %v", b.CABundle, err)
			}
			roots = pool
		}
	}
	if len(msgs) > 0 {
		return ruleError(msgs, BindingRule)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DisableCompression = true
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
	d.base, d.userAgent = base, b.UserAgent
	d.client = &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return nil
}

func checkBaseURL(text string) (*url.URL, string) {
	u, err := url.Parse(text)
	switch {
	case text == "":
		return nil, "is required: give the server's address, such as http://127.0.0.1:8080"
	case err != nil:
		return nil, "isn't a URL"
	case u.Scheme != "http" && u.Scheme != "https":
		return nil, "must start with http:// or https://; the driver speaks MCP's Streamable HTTP transport"
	case u.Host == "" || u.Hostname() == "":
		return nil, "names no host"
	case urlport.Check(u) != nil:
		return nil, "has an invalid " + urlport.Check(u).Error()
	case u.User != nil:
		return nil, "can't hold a user or password; credentials come from identities"
	case u.RawQuery != "" || u.Fragment != "" || u.Opaque != "":
		return nil, "can't hold a query or fragment"
	case hasControl(text) || strings.ContainsAny(text, " \\"):
		return nil, "holds a space, a backslash or a control character"
	}
	return u, ""
}

func loadCABundle(path string) (*x509.CertPool, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("must be an absolute path")
	}
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return nil, errors.New("can't be read")
	case !info.Mode().IsRegular():
		return nil, errors.New("isn't a regular file")
	case info.Size() > maxCABundle:
		return nil, fmt.Errorf("is larger than %d bytes", maxCABundle)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("can't be read")
	}
	defer f.Close()
	pem, err := io.ReadAll(io.LimitReader(f, maxCABundle+1))
	switch {
	case err != nil:
		return nil, errors.New("can't be read")
	case len(pem) > maxCABundle:
		return nil, fmt.Errorf("is larger than %d bytes", maxCABundle)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("holds no PEM certificate")
	}
	return pool, nil
}

func (d *Driver) PolicyEntries() []protocol.PolicyEntry {
	var out []protocol.PolicyEntry
	for _, name := range sortedKeys(d.policy.Tools) {
		out = append(out, protocol.PolicyEntry{Key: toolKey(name), Rule: DeclareRule, Use: "an mcp.call_tool step on tool " + name})
	}
	for _, name := range sortedKeys(d.policy.Methods) {
		out = append(out, protocol.PolicyEntry{Key: methodKey(name), Rule: DeclareRule, Use: "an mcp.request step with method " + name})
	}
	return out
}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	if d.client == nil {
		return protocol.ProveResult{Proofs: []protocol.Proof{}}, nil
	}
	return protocol.ProveResult{Proofs: []protocol.Proof{simprobe.Probe(ctx, simprobe.Target{Origin: simprobe.Origin(d.base), Clients: []*http.Client{d.client}, UserAgent: d.userAgent, Allowed: d.policy.SimTarget, Field: "base_url"})}}, nil
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.client == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the mcp driver has no connection")
	}
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.base.String(), nil)
	if err != nil {
		return protocol.ReadyResult{Ready: false, Detail: err.Error(), Lasting: true}, nil
	}
	req.Header.Set("User-Agent", d.userAgent)
	resp, err := d.client.Do(req)
	if err != nil {
		return protocol.ReadyResult{Ready: false, Detail: fmt.Sprintf("GET %s: %s%s", d.base, scrubErr(err), tlsHint(err))}, nil
	}
	_ = resp.Body.Close()
	return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("GET %s answered %d", d.base, resp.StatusCode)}, nil
}

func ruleError(msgs []string, rule string) error {
	return protocol.Lastingf(protocol.CauseInvalidRequest, "%s (%s)", strings.Join(msgs, "; "), rule)
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
