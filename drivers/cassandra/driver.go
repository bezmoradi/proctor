package cassandra

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/schema"
)

var Version = "0.0.0-dev"

const (
	Name          = "cassandra"
	OpQuery       = "query"
	QueryTimeout  = 5 * time.Second
	MaxTimeout    = time.Minute
	MaxTables     = 200
	ruleQuery     = "DB-01"
	ruleRole      = "DB-04"
	ruleNoTables  = "DB-07"
	ruleTimeout   = "DB-08"
	ruleStatement = "CASSANDRA-01"
	ruleTables    = "CASSANDRA-02"
	rulePolicy    = "CASSANDRA-03"
	ruleBinding   = "CASSANDRA-04"
	entryPrefix   = "connections."
)

var (
	connectionName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	keyspaceName   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)
	tableName      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,221}$`)
)

var levels = []string{"all", "each_quorum", "local_one", "local_quorum", "one", "quorum", "three", "two"}

const defaultLevel = "each_quorum"

var (
	text       = map[string]any{"type": "string"}
	stringList = map[string]any{"type": "array", "items": text}
)

var ArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"connection": text,
		"query":      text,
		"args":       map[string]any{"type": "array"},
	},
	"required":             []string{"connection", "query"},
	"additionalProperties": false,
}

var FactSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"row_count": map[string]any{"type": "integer", "minimum": 0},
		"rows":      map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
	},
	"required":             []string{"row_count", "rows"},
	"additionalProperties": false,
}

var PolicySchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"connections": map[string]any{
			"type": "object",
			"additionalProperties": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"keyspace":    text,
					"tables":      stringList,
					"timeout":     text,
					"consistency": map[string]any{"type": "string", "enum": levels},
				},
				"required":             []string{"keyspace", "tables"},
				"additionalProperties": false,
			},
		},
	},
	"required":             []string{"connections"},
	"additionalProperties": false,
}

var ConnectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"hosts":      stringList,
		"datacenter": text,
		"username":   text,
		"tls":        map[string]any{"type": "boolean"},
		"ca_bundle":  text,
	},
	"additionalProperties": false,
}

type policy struct {
	Connections map[string]struct {
		Keyspace    string   `json:"keyspace"`
		Tables      []string `json:"tables"`
		Timeout     string   `json:"timeout"`
		Consistency string   `json:"consistency"`
	} `json:"connections"`
}

type Driver struct {
	names []string
	conns map[string]*conn
	bind  *binding
}

func New() *Driver {
	return &Driver{conns: map[string]*conn{}}
}

func (d *Driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	return protocol.HelloResult{
		Name:     Name,
		Version:  Version,
		Protocol: protocol.Version,
		Operations: []protocol.Operation{{
			Name:       OpQuery,
			Kind:       protocol.KindObserve,
			ArgsSchema: ArgsSchema,
			FactSchema: FactSchema,
			Credential: protocol.CredentialNone,
		}},
		PolicySchema:     PolicySchema,
		ConnectionSchema: ConnectionSchema,
	}, nil
}

func (d *Driver) Configure(ctx context.Context, p protocol.ConfigureParams) error {
	names, conns, err := parsePolicy(p.Policy)
	if err != nil {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%v", err)
	}
	var b *binding
	switch {
	case p.Connection != nil:
		b, err = parseBinding(p.Connection, p.Secrets, conns)
		if err != nil {
			return protocol.Lastingf(protocol.CauseInvalidRequest, "%v", err)
		}
	case len(p.Secrets) > 0:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "connection: a secret was given without a connection (%s)", ruleBinding)
	}
	d.Shutdown()
	for _, c := range conns {
		c.bind = b
	}
	d.names, d.conns, d.bind = names, conns, b
	return nil
}

func parsePolicy(raw any) ([]string, map[string]*conn, error) {
	if msgs := schema.Check(PolicySchema, raw); len(msgs) > 0 {
		return nil, nil, fmt.Errorf("policy: %s; the cassandra driver's policy is connections: { <name>: { keyspace, tables, timeout, consistency } } (%s)", strings.Join(msgs, "; "), rulePolicy)
	}
	var pol policy
	if err := protocol.Decode(raw, &pol); err != nil {
		return nil, nil, fmt.Errorf("policy: %v (%s)", err, rulePolicy)
	}
	var msgs []string
	bad := func(rule, format string, args ...any) {
		msgs = append(msgs, "policy: "+fmt.Sprintf(format, args...)+" ("+rule+")")
	}
	names := make([]string, 0, len(pol.Connections))
	for name := range pol.Connections {
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) == 0 {
		bad(rulePolicy, "connections is empty; declare at least one, such as main: { keyspace: app, tables: [users] }")
	}
	conns := map[string]*conn{}
	for _, name := range names {
		pc := pol.Connections[name]
		at := "connections." + name
		if !connectionName.MatchString(name) {
			bad(rulePolicy, "invalid Cassandra connection name %q (letters, digits, ., _ and -, starting with a letter or digit, at most 128)", name)
		}
		switch {
		case !keyspaceName.MatchString(pc.Keyspace):
			bad(rulePolicy, "%s.keyspace %q isn't a keyspace name (lower-case, unquoted, a letter then letters, digits or _, at most 48)", at, pc.Keyspace)
		case systemKeyspace(pc.Keyspace):
			bad(rulePolicy, "%s.keyspace %s is one of Cassandra's own keyspaces; the driver reads what the application stored", at, pc.Keyspace)
		}
		if len(pc.Tables) == 0 {
			bad(ruleNoTables, "connection %q declares no tables; list the tables its checks may read", name)
		}
		if len(pc.Tables) > MaxTables {
			bad(rulePolicy, "%s.tables lists %d tables; at most %d are allowed", at, len(pc.Tables), MaxTables)
		}
		seen := map[string]int{}
		for i, t := range pc.Tables {
			switch j, dup := seen[t]; {
			case strings.Contains(t, "."):
				bad(rulePolicy, "%s.tables[%d] %q: name a table of keyspace %s without the keyspace, or declare another connection for another keyspace", at, i, t, pc.Keyspace)
			case !tableName.MatchString(t):
				bad(rulePolicy, "%s.tables[%d] %q isn't a table name (lower-case, unquoted, a letter then letters, digits or _)", at, i, t)
			case dup:
				bad(rulePolicy, "%s.tables[%d] repeats tables[%d] (%s)", at, i, j, t)
			default:
				seen[t] = i
			}
		}
		timeout := QueryTimeout
		if pc.Timeout != "" {
			t, err := duration.Parse(pc.Timeout)
			switch {
			case err != nil:
				bad(ruleTimeout, "connection %q: timeout %q isn't a duration with a unit (ms, s, m or h), such as 30s", name, pc.Timeout)
			case t <= 0 || t > MaxTimeout:
				bad(ruleTimeout, "connection %q: timeout must be above 0 and at most %s, not %s", name, MaxTimeout, t)
			default:
				timeout = t
			}
		}
		level := pc.Consistency
		if level == "" {
			level = defaultLevel
		}
		conns[name] = &conn{name: name, keyspace: pc.Keyspace, tables: pc.Tables, timeout: timeout, level: level}
	}
	if len(msgs) > 0 {
		return nil, nil, errors.New(strings.Join(msgs, "; "))
	}
	return names, conns, nil
}

func tableEntry(conn, table string) string {
	return entryPrefix + conn + ".tables: " + table
}

func (d *Driver) PolicyEntries() []protocol.PolicyEntry {
	var out []protocol.PolicyEntry
	for _, name := range d.names {
		c := d.conns[name]
		for _, t := range c.tables {
			out = append(out, protocol.PolicyEntry{Key: tableEntry(name, t), Rule: ruleTables, Use: fmt.Sprintf("a cassandra.query on connection %s that reads %s.%s", name, c.keyspace, t)})
		}
	}
	return out
}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	if d.bind == nil || len(d.names) == 0 {
		return protocol.ProveResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the cassandra driver has no connection")
	}
	c := d.conns[d.names[0]]
	proof := protocol.Proof{Name: "read_only"}
	problems, err := d.roleProblems(ctx, c)
	if err != nil {
		return protocol.ProveResult{}, wrap(err, "checking the read-only role (%s)", ruleRole)
	}
	if len(problems) == 0 {
		proof.Status = protocol.ProofProven
		proof.Detail = fmt.Sprintf("role %s isn't a superuser, holds no permission but SELECT and DESCRIBE, and can read only the declared tables %s (%s)", d.bind.user, strings.Join(d.declared(), ", "), ruleRole)
		return protocol.ProveResult{Proofs: []protocol.Proof{proof}}, nil
	}
	proof.Status = protocol.ProofFailed
	var lines []string
	for i, p := range problems {
		if i == proofShown {
			lines = append(lines, fmt.Sprintf("and %d more problems with the verification role (%s)", len(problems)-proofShown, ruleRole))
			break
		}
		lines = append(lines, fmt.Sprintf("%s (%s)", p, ruleRole))
	}
	proof.Detail = strings.Join(lines, "; ") + "; grant the role SELECT on the declared tables and nothing else, through no superuser role, and declare only tables that exist"
	return protocol.ProveResult{Proofs: []protocol.Proof{proof}}, nil
}

const proofShown = 50

func (d *Driver) declared() []string {
	var out []string
	seen := map[string]bool{}
	for _, name := range d.names {
		c := d.conns[name]
		for _, t := range c.tables {
			full := c.keyspace + "." + t
			if !seen[full] {
				seen[full] = true
				out = append(out, full)
			}
		}
	}
	sort.Strings(out)
	return out
}

func wrap(err error, format string, args ...any) error {
	var e *protocol.Error
	if !errors.As(err, &e) {
		return protocol.Errorf(protocol.CauseDriverFailed, "%s: %v", fmt.Sprintf(format, args...), err)
	}
	out := *e
	out.Message = fmt.Sprintf(format, args...) + ": " + e.Message
	return &out
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.bind == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the cassandra driver has no connection")
	}
	for _, name := range d.names {
		c := d.conns[name]
		if err := c.ping(ctx); err != nil {
			c.drop()
			var e *protocol.Error
			if !errors.As(err, &e) {
				return protocol.ReadyResult{Detail: fmt.Sprintf("connection %s: %v", name, err)}, nil
			}
			return protocol.ReadyResult{Detail: e.Message, Lasting: e.Data.Lasting}, nil
		}
	}
	return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("connections ready: %s", strings.Join(d.names, ", "))}, nil
}

type queryArgs struct {
	Connection string `json:"connection"`
	Query      string `json:"query"`
	Args       []any  `json:"args"`
}

func (d *Driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	start := time.Now()
	if p.Op != OpQuery {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "unknown operation %q", p.Op)
	}
	var a queryArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "query: %v", err)
	}
	c := d.conns[a.Connection]
	if c == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "connection %q is not declared in the policy", a.Connection)
	}
	sel, err := parseSelect(a.Query)
	if err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%v; nothing was sent (%s)", err, ruleStatement)
	}
	if why := c.tableProblem(sel); why != "" {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s; nothing was sent (%s)", why, ruleTables)
	}
	if sel.markers != len(a.Args) {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s; nothing was sent (%s)", markerProblem(sel.markers, len(a.Args)), ruleQuery)
	}
	cols, rows, err := c.query(ctx, a.Query, a.Args)
	if err != nil {
		return protocol.CallResult{}, err
	}
	seen := map[string]bool{}
	for _, col := range cols {
		if seen[col] {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnsupportedResult, "the query returns two columns named %q; give each column a distinct name with AS", col)
		}
		seen[col] = true
	}
	noun := "rows"
	if len(rows) == 1 {
		noun = "row"
	}
	out := make([]any, len(rows))
	for i, r := range rows {
		out[i] = r
	}
	return protocol.CallResult{
		Fact: map[string]any{"row_count": len(rows), "rows": out},
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("query on %s at %s -> %d %s", a.Connection, strings.ToUpper(c.level), len(rows), noun),
			RequestExcerpt: strings.TrimSpace(a.Query),
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}

func markerProblem(markers, args int) string {
	return fmt.Sprintf("the query has %d ? %s and args has %d %s; give one value in args for each ?", markers, plural(markers, "marker", "markers"), args, plural(args, "value", "values"))
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	return protocol.Errorf(protocol.CauseInvalidRequest, "the cassandra driver opens no handles")
}

func (d *Driver) Shutdown() {
	for _, name := range d.names {
		d.conns[name].drop()
	}
}
