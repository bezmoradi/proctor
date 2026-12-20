package mongodb

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/schema"
)

var Version = "0.0.0-dev"

const (
	Name    = "mongodb"
	OpFind  = "find"
	OpCount = "count"

	ArgRule      = "MONGO-01"
	TargetRule   = "MONGO-02"
	PolicyRule   = "MONGO-03"
	BindingRule  = "MONGO-04"
	RoleRule     = "MONGO-05"
	TimeoutRule  = "DB-08"
	entryPrefix  = "collection/"
	uriSuffix    = "_uri"
	caBundleKey  = "ca_bundle"
	maxCABundle  = 1 << 20
	maxDBName    = 63
	maxCollName  = 255
	maxCollCount = 200
	proofShown   = 50
)

var connectionName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

var stringList = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}

var FindArgs = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"connection": map[string]any{"type": "string"},
		"collection": map[string]any{"type": "string"},
		"filter":     map[string]any{"type": "object"},
		"projection": map[string]any{"type": "object"},
		"sort":       map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
		"limit":      map[string]any{"type": "integer"},
	},
	"required":             []string{"connection", "collection", "filter"},
	"additionalProperties": false,
}

var CountArgs = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"connection": map[string]any{"type": "string"},
		"collection": map[string]any{"type": "string"},
		"filter":     map[string]any{"type": "object"},
	},
	"required":             []string{"connection", "collection", "filter"},
	"additionalProperties": false,
}

var FindFact = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"count":     map[string]any{"type": "integer", "minimum": 0},
		"documents": map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
	},
	"required":             []string{"count", "documents"},
	"additionalProperties": false,
}

var CountFact = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"count": map[string]any{"type": "integer", "minimum": 0},
	},
	"required":             []string{"count"},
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
					"database":    map[string]any{"type": "string"},
					"collections": stringList,
					"timeout":     map[string]any{"type": "string"},
				},
				"required":             []string{"database", "collections"},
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
		caBundleKey: map[string]any{"type": "string"},
	},
	"additionalProperties": false,
}

type policy struct {
	Connections map[string]struct {
		Database    string   `json:"database"`
		Collections []string `json:"collections"`
		Timeout     string   `json:"timeout"`
	} `json:"connections"`
}

type Driver struct {
	names    []string
	conns    map[string]*conn
	problems map[string][]protocol.Problem
}

func New() *Driver {
	return &Driver{conns: map[string]*conn{}, problems: map[string][]protocol.Problem{}}
}

func (d *Driver) Hello(ctx context.Context, p protocol.HelloParams) (protocol.HelloResult, error) {
	return protocol.HelloResult{
		Name:     Name,
		Version:  Version,
		Protocol: protocol.Version,
		Operations: []protocol.Operation{
			{Name: OpCount, Kind: protocol.KindObserve, ArgsSchema: CountArgs, FactSchema: CountFact, Credential: protocol.CredentialNone},
			{Name: OpFind, Kind: protocol.KindObserve, ArgsSchema: FindArgs, FactSchema: FindFact, Credential: protocol.CredentialNone},
		},
		PolicySchema:     PolicySchema,
		ConnectionSchema: ConnectionSchema,
	}, nil
}

func (d *Driver) Configure(ctx context.Context, p protocol.ConfigureParams) error {
	if msgs := schema.Check(PolicySchema, p.Policy); len(msgs) > 0 {
		return protocol.Errorf(protocol.CauseInvalidRequest, "policy: %s (%s)", strings.Join(msgs, "; "), PolicyRule)
	}
	var pol policy
	if err := protocol.Decode(p.Policy, &pol); err != nil {
		return protocol.Errorf(protocol.CauseInvalidRequest, "policy: %v (%s)", err, PolicyRule)
	}
	if len(pol.Connections) == 0 {
		return protocol.Errorf(protocol.CauseInvalidRequest, "policy: connections names no connection; declare each database the checks read, with its database and collections (%s)", PolicyRule)
	}
	names := make([]string, 0, len(pol.Connections))
	for name := range pol.Connections {
		names = append(names, name)
	}
	sort.Strings(names)
	conns := map[string]*conn{}
	problems := map[string][]protocol.Problem{}
	for _, name := range names {
		pc := pol.Connections[name]
		timeout, bad := connTimeout(name, pc.Timeout)
		conns[name] = &conn{name: name, database: pc.Database, collections: pc.Collections, timeout: timeout}
		problems[name] = append(policyProblems(name, pc.Database, pc.Collections), bad...)
	}
	if p.Connection != nil {
		if err := bind(names, conns, p.Connection, p.Secrets); err != nil {
			return err
		}
	}
	d.names, d.conns, d.problems = names, conns, problems
	return nil
}

func (d *Driver) PolicyEntries() []protocol.PolicyEntry {
	var out []protocol.PolicyEntry
	for _, name := range d.names {
		c := d.conns[name]
		seen := map[string]bool{}
		for _, coll := range c.collections {
			if seen[coll] {
				continue
			}
			seen[coll] = true
			out = append(out, protocol.PolicyEntry{Key: entryKey(name, coll), Rule: TargetRule, Use: fmt.Sprintf("a mongodb.find or mongodb.count step on connection %s's collection %s", name, coll)})
		}
	}
	return out
}

func entryKey(conn, coll string) string {
	return entryPrefix + conn + "/" + coll
}

func connTimeout(name, text string) (time.Duration, []protocol.Problem) {
	if text == "" {
		return QueryTimeout, nil
	}
	d, err := duration.Parse(text)
	switch {
	case err != nil:
		return QueryTimeout, []protocol.Problem{{Rule: TimeoutRule, Message: fmt.Sprintf("policy: connection %q: timeout %q isn't a duration with a unit (ms, s, m or h), such as 30s", name, text)}}
	case d <= 0 || d > MaxTimeout:
		return QueryTimeout, []protocol.Problem{{Rule: TimeoutRule, Message: fmt.Sprintf("policy: connection %q: timeout must be above 0 and at most %s, not %s", name, MaxTimeout, d)}}
	}
	return d, nil
}

func policyProblems(name, database string, collections []string) []protocol.Problem {
	var out []protocol.Problem
	add := func(format string, args ...any) {
		out = append(out, protocol.Problem{Rule: PolicyRule, Message: "policy: " + fmt.Sprintf(format, args...)})
	}
	if !connectionName.MatchString(name) {
		add("invalid MongoDB connection name %q (a letter or digit, then letters, digits, ., _ or -, at most 128)", name)
	}
	if why := databaseProblem(database); why != "" {
		add("connection %q: database %q %s", name, database, why)
	}
	switch {
	case len(collections) == 0:
		add("connection %q declares no collections; list the collections its checks may read", name)
	case len(collections) > maxCollCount:
		add("connection %q declares %d collections; at most %d are allowed", name, len(collections), maxCollCount)
	}
	seen := map[string]bool{}
	for _, coll := range collections {
		if why := collectionProblem(coll); why != "" {
			add("connection %q: collection %q %s", name, coll, why)
		}
		if seen[coll] {
			add("connection %q lists collection %q twice", name, coll)
		}
		seen[coll] = true
	}
	return out
}

func databaseProblem(db string) string {
	switch {
	case db == "":
		return "is empty; name the database the application stores its data in"
	case len(db) > maxDBName:
		return fmt.Sprintf("is longer than %d bytes", maxDBName)
	case !utf8.ValidString(db) || strings.ContainsFunc(db, unicode.IsControl) || strings.ContainsAny(db, "/\\. \"$*<>:|?"):
		return "can't hold a control character or any of / \\ . space \" $ * < > : | ?"
	case db == "admin" || db == "local" || db == "config":
		return "is a database MongoDB keeps for itself; name the application's database"
	case refsIn(db):
		return "can't hold ${...}"
	}
	return ""
}

func collectionProblem(coll string) string {
	switch {
	case coll == "":
		return "is empty"
	case len(coll) > maxCollName:
		return fmt.Sprintf("is longer than %d bytes", maxCollName)
	case !utf8.ValidString(coll) || strings.ContainsFunc(coll, unicode.IsControl) || strings.Contains(coll, "$"):
		return "can't hold a control character or $"
	case strings.HasPrefix(coll, "system."):
		return "is a system collection; name a collection the application writes"
	case refsIn(coll):
		return "can't hold ${...}"
	}
	return ""
}

func refsIn(s string) bool {
	return strings.Contains(s, "${")
}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	var out protocol.ProveResult
	for _, name := range d.names {
		c := d.conns[name]
		who, held, problems, err := c.roleProblems(ctx)
		if err != nil {
			return protocol.ProveResult{}, wrap(err, "connection %s: checking the read-only user (%s)", name, RoleRule)
		}
		proof := protocol.Proof{Name: "read_only"}
		if len(problems) == 0 {
			proof.Status = protocol.ProofProven
			proof.Detail = fmt.Sprintf("connection %s: user %s holds only %s, on database %s and its declared collections %s (%s)", name, who, strings.Join(held, ", "), c.database, strings.Join(c.collections, ", "), RoleRule)
		} else {
			proof.Status = protocol.ProofFailed
			var lines []string
			for i, p := range problems {
				if i == proofShown {
					lines = append(lines, fmt.Sprintf("connection %s: and %d more problems with the user (%s)", name, len(problems)-proofShown, RoleRule))
					break
				}
				lines = append(lines, fmt.Sprintf("connection %s: %s (%s)", name, p, RoleRule))
			}
			proof.Detail = strings.Join(lines, "; ")
		}
		out.Proofs = append(out.Proofs, proof)
	}
	return out, nil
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
	for _, name := range d.names {
		c := d.conns[name]
		if err := c.ping(ctx); err != nil {
			var e *protocol.Error
			if !errors.As(err, &e) {
				return protocol.ReadyResult{Detail: fmt.Sprintf("connection %s: %v", name, err)}, nil
			}
			return protocol.ReadyResult{Detail: e.Message, Lasting: e.Data.Lasting}, nil
		}
	}
	return protocol.ReadyResult{Ready: true, Detail: fmt.Sprintf("connections ready: %s", strings.Join(d.names, ", "))}, nil
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	return protocol.Errorf(protocol.CauseInvalidRequest, "the mongodb driver opens no handles")
}

func (d *Driver) Shutdown() {
	for _, name := range d.names {
		d.conns[name].drop()
	}
}
