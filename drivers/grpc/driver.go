package grpc

import (
	"context"
	"crypto/tls"
	"fmt"
	"sort"
	"strings"
	"time"

	grpclib "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/simprobe"
)

var Version = "0.0.0-dev"

const (
	Name   = "grpc"
	OpCall = "call"

	ArgRule     = "GRPC-01"
	DeclareRule = "GRPC-02"
	PolicyRule  = "GRPC-03"
	BindingRule = "GRPC-04"

	MaxMessage      = 4 << 20
	MaxSend         = 16 << 20
	MaxFact         = 8 << 20
	MaxResponses    = 1000
	MaxEntries      = 200
	ExcerptBytes    = 4 << 10
	defaultTimeout  = 10 * time.Second
	readyTimeout    = 3 * time.Second
	timingArg       = "timing"
	maxResponsesArg = "max_responses"
)

var stringLists = map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}

func closed(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var CallArgs = closed(map[string]any{
	"service":       map[string]any{"type": "string"},
	"method":        map[string]any{"type": "string"},
	"message":       map[string]any{"type": "object"},
	"messages":      map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
	"metadata":      map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
	maxResponsesArg: map[string]any{"type": "integer", "minimum": 1, "maximum": MaxResponses},
	timingArg:       map[string]any{"type": "boolean"},
}, "service", "method")

var CallFact = closed(map[string]any{
	"code":            map[string]any{"type": "string"},
	"code_number":     map[string]any{"type": "integer", "minimum": 0, "maximum": 16},
	"message":         map[string]any{"type": "string"},
	"details":         map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
	"response":        map[string]any{"type": "object"},
	"responses":       map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
	"count":           map[string]any{"type": "integer", "minimum": 0},
	"overflow":        map[string]any{"type": "boolean"},
	"overflow_reason": map[string]any{"type": "string"},
	"headers":         stringLists,
	"trailers":        stringLists,
	"duration_ms":     map[string]any{"type": "integer", "minimum": 0},
}, "code", "code_number", "message", "details", "headers", "trailers")

var entrySchema = closed(map[string]any{
	"kind":        map[string]any{"type": "string", "enum": []any{protocol.KindAct, protocol.KindObserve}},
	"targets":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
	"destructive": map[string]any{"type": "boolean"},
}, "kind")

var PolicySchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		protoRootKey:  map[string]any{"type": "string"},
		protosKey:     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		protoFilesKey: map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
		"methods":     map[string]any{"type": "object", "additionalProperties": entrySchema},
		"health":      closed(map[string]any{"service": map[string]any{"type": "string"}}),
		simprobe.Key:  map[string]any{"type": "boolean"},
	},
	"additionalProperties": false,
}

var ConnectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"target":          map[string]any{"type": "string"},
		"plaintext":       map[string]any{"type": "boolean"},
		"ca_bundle":       map[string]any{"type": "string"},
		"server_name":     map[string]any{"type": "string"},
		"user_agent":      map[string]any{"type": "string"},
		"metadata":        map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
		"secret_metadata": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
	},
	"required":             []string{"target", "user_agent"},
	"additionalProperties": false,
}

type Driver struct {
	policy  policy
	schema  *schemaSet
	conn    *grpclib.ClientConn
	target  string
	tls     bool
	tlsConf *tls.Config
	agent   string
	binding []defaultEntry
}

func New() *Driver {
	return &Driver{}
}

func operations() []protocol.Operation {
	return []protocol.Operation{{
		Name: OpCall, Kind: protocol.KindByArgs, ArgsSchema: CallArgs, FactSchema: CallFact,
		Credential: protocol.CredentialOptional,
		Data:       []string{"$.message", "$.messages"},
		SecretArgs: []string{"$.metadata", "$.message", "$.messages"},
	}}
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
	pol, set, err := parsePolicy(p.Policy)
	if err != nil {
		return err
	}
	d.policy, d.schema = pol, set
	if p.Connection == nil {
		if len(p.Secrets) > 0 {
			return ruleError([]string{"connection: secrets were given without a connection"}, BindingRule)
		}
		return nil
	}
	return d.parseBinding(p.Connection, p.Secrets)
}

func (d *Driver) PolicyEntries() []protocol.PolicyEntry {
	var out []protocol.PolicyEntry
	for _, key := range sortedKeys(d.policy.Methods) {
		use := "a grpc.call step on method " + key
		if svc, ok := strings.CutSuffix(key, "/*"); ok {
			use = "a grpc.call step on a method of service " + svc + " that no entry of its own declares"
		}
		out = append(out, protocol.PolicyEntry{Key: methodKey(key), Rule: DeclareRule, Use: use})
	}
	return out
}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	if d.conn == nil {
		return protocol.ProveResult{Proofs: []protocol.Proof{}}, nil
	}
	return protocol.ProveResult{Proofs: []protocol.Proof{d.probeSim(ctx)}}, nil
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.conn == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the grpc driver has no connection")
	}
	if d.policy.Health == nil {
		return protocol.ReadyResult{Ready: true, Detail: "the policy sets no health check, so there is nothing to wait for"}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	ctx = metadata.NewOutgoingContext(ctx, d.bindingMetadata())
	svc := d.policy.Health.Service
	what := fmt.Sprintf("grpc.health.v1.Health/Check for service %q", svc)
	if svc == "" {
		what = "grpc.health.v1.Health/Check for the whole server"
	}
	resp, err := grpc_health_v1.NewHealthClient(d.conn).Check(ctx, &grpc_health_v1.HealthCheckRequest{Service: svc})
	if err != nil {
		st := statusOf(err)
		if st.Code() == codes.Unimplemented {
			return protocol.ReadyResult{Detail: fmt.Sprintf("%s: the server doesn't serve the gRPC health service (UNIMPLEMENTED); serve grpc.health.v1, or remove health from the grpc driver's policy", what), Lasting: true}, nil
		}
		return protocol.ReadyResult{Detail: fmt.Sprintf("%s failed: %s: %s%s", what, codeName(st.Code()), st.Message(), tlsHint(st.Message()))}, nil
	}
	state := resp.GetStatus().String()
	return protocol.ReadyResult{Ready: resp.GetStatus() == grpc_health_v1.HealthCheckResponse_SERVING, Detail: fmt.Sprintf("%s answered %s", what, state)}, nil
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	return protocol.Errorf(protocol.CauseInvalidRequest, "the grpc driver opens no handles, so there is no %q to close", p.Handle)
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
