package totp

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

var Version = "0.0.0-dev"

const (
	Name     = "totp"
	OpCode   = "code"
	ArgRule  = "TOTP-01"
	WaitRule = "TOTP-02"
	Margin   = 500 * time.Millisecond

	DefaultMaxCall = 60
)

var ArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"seed":      map[string]any{"type": "string"},
		"uri":       map[string]any{"type": "string"},
		"algorithm": map[string]any{"type": "string", "enum": []any{AlgSHA1, AlgSHA256, AlgSHA512}},
		"digits":    map[string]any{"type": "integer", "minimum": MinDigits, "maximum": MaxDigits},
		"period":    map[string]any{"type": "integer", "minimum": 1, "maximum": MaxPeriod},
	},
	"additionalProperties": false,
}

var FactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"code":      map[string]any{"type": "string"},
		"step":      map[string]any{"type": "integer", "minimum": 0},
		"waited_ms": map[string]any{"type": "integer", "minimum": 0},
	},
	"required":             []string{"code", "step", "waited_ms"},
	"additionalProperties": false,
}

var ConnectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"used_until": map[string]any{
			"type":                 "object",
			"additionalProperties": map[string]any{"type": "integer", "minimum": 0},
		},
	},
	"additionalProperties": false,
}

type connection struct {
	UsedUntil map[string]int64 `json:"used_until"`
}

type used struct {
	name  string
	until int64
}

type args struct {
	Seed      string `json:"seed"`
	URI       string `json:"uri"`
	Algorithm string `json:"algorithm"`
	Digits    int    `json:"digits"`
	Period    int    `json:"period"`
}

type Driver struct {
	mu   sync.Mutex
	used map[string]used
	last map[string]int64
	now  func() time.Time
}

func New() *Driver {
	return &Driver{used: map[string]used{}, last: map[string]int64{}, now: time.Now}
}

func (d *Driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	return protocol.HelloResult{
		Name:     Name,
		Version:  Version,
		Protocol: protocol.Version,
		Operations: []protocol.Operation{{
			Name:       OpCode,
			Kind:       protocol.KindCompute,
			ArgsSchema: ArgsSchema,
			FactSchema: FactSchema,
			Credential: protocol.CredentialNone,
			Redact:     []string{"$.code"},
			SecretArgs: []string{"$.seed", "$.uri"},
		}},
		ConnectionSchema: ConnectionSchema,
	}, nil
}

func (d *Driver) Configure(ctx context.Context, p protocol.ConfigureParams) error {
	if p.Policy != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "the totp driver takes no policy")
	}
	var c connection
	if p.Connection != nil {
		if msgs := schema.Check(ConnectionSchema, p.Connection); len(msgs) > 0 {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %s", strings.Join(msgs, "; "))
		}
		if err := protocol.Decode(p.Connection, &c); err != nil {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %v", err)
		}
	}
	var msgs []string
	for _, name := range sortedKeys(p.Secrets) {
		if _, ok := c.UsedUntil[name]; !ok {
			msgs = append(msgs, fmt.Sprintf("%s_env gives a shared secret that used_until doesn't name; the driver takes a secret from the binding only to know until when the environment's scripts used its codes, so add used_until.%s, a Unix time, or leave %s_env out", name, name, name))
		}
	}
	got := map[string]used{}
	for _, name := range sortedKeys(c.UsedUntil) {
		text, ok := p.Secrets[name]
		if !ok {
			msgs = append(msgs, fmt.Sprintf("used_until.%s names no secret; give %s_env, the environment variable that holds the shared secret whose codes the environment's scripts used", name, name))
			continue
		}
		s, err := bindingSecret(name, text)
		if err != nil {
			msgs = append(msgs, err.Error())
			continue
		}
		if first, dup := got[s.keyID()]; dup {
			msgs = append(msgs, fmt.Sprintf("%s_env and %s_env hold the same shared secret; give it once, with the later used_until", first.name, name))
			continue
		}
		got[s.keyID()] = used{name: name, until: c.UsedUntil[name]}
	}
	if len(msgs) > 0 {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: %s", strings.Join(msgs, "; "))
	}
	d.mu.Lock()
	d.used = got
	d.mu.Unlock()
	return nil
}

func bindingSecret(name, text string) (secret, error) {
	what := "the value of " + name + "_env"
	if scheme, _, found := strings.Cut(text, "://"); found && strings.EqualFold(scheme, "otpauth") {
		return fromURI(what, text)
	}
	key, err := decodeKey(what, text)
	return secret{key: key}, err
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func (d *Driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	r := protocol.ValidateResult{Kind: protocol.KindCompute, OutsideApp: true}
	add := func(rule, path, format string, args ...any) {
		r.Problems = append(r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
	}
	if p.Op != OpCode {
		add("EXE-01", "$.do", "unknown operation %q; the totp driver has only %q", p.Op, OpCode)
		return r, nil
	}
	r.Refs = refs.NamesIn(p.Args)
	refuseFill(add, "$.with", p.Args, "a TOTP step")
	m, ok := p.Args.(map[string]any)
	if !ok {
		add(ArgRule, "$.with", "with must be an object with seed or uri")
		return r, nil
	}
	if len(schema.Check(ArgsSchema, m, schema.AllowRefs)) > 0 {
		return r, nil
	}
	seed, hasSeed := m["seed"].(string)
	uri, hasURI := m["uri"].(string)
	switch {
	case hasSeed == hasURI:
		add(ArgRule, "$.with", "give exactly one of seed (the shared secret in base32, such as ${secret.<name>}) and uri (an otpauth://totp/ URI, such as a value an earlier step saved with secret: true)")
		return r, nil
	case hasURI:
		for _, k := range []string{"algorithm", "digits", "period"} {
			if _, set := m[k]; set {
				add(ArgRule, "$.with."+k, "%s comes from the URI's own %s parameter; leave it out, or give the secret as seed", k, k)
			}
		}
	}
	for _, k := range []string{"algorithm", "digits", "period"} {
		if s, isText := m[k].(string); isText && refs.Has(s) {
			add(ArgRule, "$.with."+k, "%s is written as a value, not a reference; to take it from a saved value, use a uri that carries it", k)
		}
	}
	if len(r.Problems) > 0 {
		return r, nil
	}
	var err error
	switch {
	case hasSeed && !refs.Has(seed):
		a := args{}
		if protocol.Decode(m, &a) == nil {
			_, err = fromSeed(refs.Literal(seed), a.Algorithm, a.Digits, a.Period)
		}
	case hasURI && !refs.Has(uri):
		_, err = fromURI("uri", refs.Literal(uri))
	}
	if err != nil {
		path := "$.with.seed"
		if hasURI {
			path = "$.with.uri"
		}
		add(ArgRule, path, "%v", err)
	}
	return r, nil
}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	return protocol.ProveResult{Proofs: []protocol.Proof{}}, nil
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	return protocol.ReadyResult{Ready: true, Detail: "computes codes from each step's secret and the clock; it reaches no system"}, nil
}

func (d *Driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := d.now()
	if p.Op != OpCode {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "unknown operation %q; the totp driver has only %q", p.Op, OpCode)
	}
	var a args
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: the arguments can't be read: %v", ArgRule, err)
	}
	var s secret
	var err error
	switch {
	case (a.Seed == "") == (a.URI == ""):
		err = fmt.Errorf("give exactly one of seed and uri, and not an empty one")
	case a.Seed != "":
		s, err = fromSeed(a.Seed, a.Algorithm, a.Digits, a.Period)
	default:
		s, err = fromURI("uri", a.URI)
	}
	if err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: %v", ArgRule, err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	id := s.id()
	now := d.now()
	current := now.Unix() / s.period
	step := max(current, d.last[id]+1)
	why := "this run already handed out the code of the time step before it"
	future := ""
	if u, seeded := d.used[s.keyID()]; seeded && u.until/s.period+1 > step {
		step = u.until/s.period + 1
		why = fmt.Sprintf("the binding's used_until.%s says the environment's scripts used codes until %s", u.name, time.Unix(u.until, 0).UTC().Format(time.RFC3339))
		if u.until > now.Unix() {
			future = fmt.Sprintf("; that time is later than now, so set used_until.%s to when the scripts last used a code", u.name)
		}
	}
	due := time.Unix(step*s.period, 0)
	wait := due.Sub(now)
	if wait > 0 {
		if deadline, ok := ctx.Deadline(); ok && due.After(deadline.Add(-Margin)) {
			need := s.period + 5
			limit := ""
			if need > DefaultMaxCall {
				limit = fmt.Sprintf(", and raise time_limits.max_call in proctor.yaml to it if that is lower (%ds unless it is set)", DefaultMaxCall)
			}
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseTimeout, "%s: the next unused code for this secret is for the time step that starts in %s, after this step's deadline in %s. The driver hands out each time step's code at most once per run, since a server may refuse a code used before, and %s%s; give the step a timeout of at least %ds (the %ds period and a margin), such as timeout: %ds%s",
				WaitRule, wait.Round(100*time.Millisecond), time.Until(deadline).Round(100*time.Millisecond), why, future, need, s.period, need, limit)
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseTimeout, "%s: the step's deadline came while the driver waited for the time step that starts at %s", WaitRule, due.UTC().Format(time.RFC3339))
		case <-timer.C:
		}
	}
	d.last[id] = step
	waited := d.now().Sub(start).Milliseconds()
	fact := map[string]any{"code": s.code(step), "step": step, "waited_ms": waited}
	summary := fmt.Sprintf("code for time step %d (%s)", step, s.describe())
	if wait > 0 {
		summary += fmt.Sprintf(", after waiting %dms for the time step to start, since %s", waited, why)
	}
	return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{Summary: summary, DurationMS: waited}}, nil
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	return protocol.Errorf(protocol.CauseInvalidRequest, "the totp driver opens no handles, so it has no %q to close", p.Handle)
}

const fillRefusal = "${%s} can't stand in %s: ${fill(N)} may stand only in an http request's body or headers, a ws.connect's headers, a ws.send's json or text, or a browser.fill value"

var fillRE = regexp.MustCompile(`^fill\([0-9]+\)$`)

func refuseFill(add func(rule, path, format string, args ...any), at string, value any, place string) {
	switch x := value.(type) {
	case string:
		for _, n := range refs.NamesIn(x) {
			if fillRE.MatchString(n) {
				add("HTTP-02", at, fillRefusal, n, place)
			}
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			refuseFill(add, jsonpath.Child(at, k), k, place)
			refuseFill(add, jsonpath.Child(at, k), x[k], place)
		}
	case []any:
		for i, e := range x {
			refuseFill(add, fmt.Sprintf("%s[%d]", at, i), e, place)
		}
	}
}
