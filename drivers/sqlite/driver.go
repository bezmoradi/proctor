package sqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/jsonpath"
	"github.com/bezmoradi/proctor/protocol/refs"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	secretRefusal = "${%s} can't stand in %s: the sqlite driver takes a secret in no argument; a declared secret may stand only in an argument that takes one, as the key of ${hmac...}, and in excludes and differs (Proctor's docs/reference/specifications.md, \"Where a secret may stand\")"
	fillRefusal   = "${%s} can't stand in %s: ${fill(N)} may stand only in an http request's body or headers, a ws.connect's headers, a ws.send's json or text, or a browser.fill value"
)

var Version = "0.0.0-dev"

const (
	Name        = "sqlite"
	OpQuery     = "query"
	bindingRule = "SQLITE-01"
	fileRule    = "SQLITE-02"
	queryRule   = "SQLITE-03"
)

var (
	databaseName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	objectName   = regexp.MustCompile(`^[a-z_][a-z0-9_$]*$`)
	varName      = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	fillRE       = regexp.MustCompile(`^fill\(([1-9][0-9]{0,7})\)$`)
	secretRE     = regexp.MustCompile(`^secret\.([A-Za-z_][A-Za-z0-9_]*)$`)
)

var (
	text       = map[string]any{"type": "string"}
	stringList = map[string]any{"type": "array", "items": text}
)

var ArgsSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"database": text,
		"query":    text,
		"args":     map[string]any{"type": "array"},
	},
	"required":             []string{"database", "query"},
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
		"databases": map[string]any{
			"type": "object",
			"additionalProperties": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"objects": stringList,
					"timeout": text,
				},
				"additionalProperties": false,
			},
		},
	},
	"required":             []string{"databases"},
	"additionalProperties": false,
}

var ConnectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"databases": map[string]any{"type": "object", "additionalProperties": text},
		"repository": map[string]any{
			"type":                 "object",
			"properties":           map[string]any{"root": text},
			"required":             []string{"root"},
			"additionalProperties": false,
		},
	},
	"required":             []string{"databases", "repository"},
	"additionalProperties": false,
}

type policy struct {
	Databases map[string]struct {
		Objects []string `json:"objects"`
		Timeout string   `json:"timeout"`
	} `json:"databases"`
}

type Driver struct {
	names    []string
	dbs      map[string]*database
	problems map[string][]protocol.Problem
	repo     *location
}

func New() *Driver {
	return &Driver{dbs: map[string]*database{}, problems: map[string][]protocol.Problem{}}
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
	if msgs := schema.Check(PolicySchema, p.Policy); len(msgs) > 0 {
		return protocol.Errorf(protocol.CauseInvalidRequest, "policy: %s (%s)", strings.Join(msgs, "; "), bindingRule)
	}
	var pol policy
	if err := protocol.Decode(p.Policy, &pol); err != nil {
		return protocol.Errorf(protocol.CauseInvalidRequest, "policy: %v (%s)", err, bindingRule)
	}
	if len(pol.Databases) == 0 {
		return protocol.Errorf(protocol.CauseInvalidRequest, "policy: databases is empty; name each SQLite database the checks read, as databases: { <name>: { objects: [...] } } (%s)", bindingRule)
	}
	names := make([]string, 0, len(pol.Databases))
	for name := range pol.Databases {
		names = append(names, name)
	}
	sort.Strings(names)
	dbs := map[string]*database{}
	problems := map[string][]protocol.Problem{}
	for _, name := range names {
		pd := pol.Databases[name]
		timeout, bad := dbTimeout(name, pd.Timeout)
		db := &database{name: name, objects: pd.Objects, allowed: map[string]bool{}, timeout: timeout}
		for _, o := range pd.Objects {
			db.allowed[o] = true
			if o == "sqlite_schema" {
				db.allowed["sqlite_master"] = true
			}
		}
		dbs[name] = db
		problems[name] = append(policyProblems(name, pd.Objects), bad...)
	}
	if len(p.Secrets) > 0 {
		return protocol.Errorf(protocol.CauseInvalidRequest, "binding: the sqlite driver takes no secrets; remove each <name>_env key from its binding (%s)", bindingRule)
	}
	var repo *location
	if p.Connection != nil {
		var err error
		if repo, err = bindPaths(names, dbs, p.Connection); err != nil {
			return err
		}
		for _, name := range names {
			if err := dbs[name].linkProblem(repo); err != nil {
				return err
			}
		}
	}
	d.names, d.dbs, d.problems, d.repo = names, dbs, problems, repo
	return nil
}

func (d *Driver) PolicyEntries() []protocol.PolicyEntry {
	out := make([]protocol.PolicyEntry, 0, len(d.names))
	for _, name := range d.names {
		out = append(out, protocol.PolicyEntry{Key: "databases." + name, Rule: bindingRule, Use: fmt.Sprintf("a step that reads it, sqlite.query with database: %s", name)})
	}
	return out
}

func dbTimeout(name, text string) (time.Duration, []protocol.Problem) {
	if text == "" {
		return QueryTimeout, nil
	}
	d, err := time.ParseDuration(text)
	switch {
	case err != nil:
		return QueryTimeout, []protocol.Problem{{Rule: "DB-08", Message: fmt.Sprintf("policy: database %q: timeout %q isn't a duration such as 30s", name, text)}}
	case d <= 0 || d > MaxTimeout:
		return QueryTimeout, []protocol.Problem{{Rule: "DB-08", Message: fmt.Sprintf("policy: database %q: timeout must be above 0 and at most %s, not %s", name, MaxTimeout, d)}}
	}
	return d, nil
}

func policyProblems(name string, objects []string) []protocol.Problem {
	var out []protocol.Problem
	add := func(rule, format string, args ...any) {
		out = append(out, protocol.Problem{Rule: rule, Message: "policy: " + fmt.Sprintf(format, args...)})
	}
	if !databaseName.MatchString(name) {
		add("INT-12", "invalid SQLite database name %q", name)
	}
	if len(objects) == 0 {
		add("DB-07", "database %q declares no objects; list the tables and views its checks may read", name)
	}
	seen := map[string]bool{}
	for _, o := range objects {
		switch {
		case !objectName.MatchString(o):
			add("DB-07", "database %q: invalid object name %q (a table or view name, lower-case and unquoted, without a schema)", name, o)
		case seen[o]:
			add("DB-07", "database %q: object %q is listed twice", name, o)
		}
		seen[o] = true
	}
	return out
}

func (d *Driver) Validate(ctx context.Context, p protocol.ValidateParams) (protocol.ValidateResult, error) {
	r := protocol.ValidateResult{Kind: protocol.KindObserve}
	add := func(rule, path, format string, args ...any) {
		r.Problems = append(r.Problems, protocol.Problem{Rule: rule, Message: fmt.Sprintf(format, args...), Path: path})
	}
	if p.Op != OpQuery {
		add("EXE-01", "$.do", "unknown operation %q; the sqlite driver has only %q", p.Op, OpQuery)
		return r, nil
	}
	r.Refs = refs.NamesIn(p.Args)
	for _, msg := range schema.Check(ArgsSchema, p.Args, schema.AllowRefs) {
		add("DB-01", "$.with", "%s", msg)
	}
	if p.Setup {
		add("FIX-03", "$.do", "database checks are verification steps; setup goes through the application")
	}
	m, _ := p.Args.(map[string]any)
	if name, ok := m["database"].(string); ok {
		if _, declared := d.dbs[name]; !declared {
			add("INT-12", "$.with.database", "SQLite database %q is not declared in the driver's policy in proctor.yaml", name)
		} else {
			r.Problems = append(r.Problems, d.problems[name]...)
			r.Targets = []string{name}
			r.Uses = []string{"databases." + name}
			r.TimeoutMS, r.TimeoutFrom = d.dbs[name].timeout.Milliseconds(), fmt.Sprintf("database %s's timeout", name)
		}
	}
	if q, ok := m["query"].(string); ok {
		switch {
		case strings.TrimSpace(q) == "":
			add("DB-01", "$.with.query", "query is required")
		case refs.Has(q):
			add("DB-01", "$.with.query", "query can't contain ${...}; pass values as args (?, ?1 or $1, ...)")
		case strings.ContainsRune(q, 0):
			add("DB-01", "$.with.query", "query contains a NUL character")
		default:
			if kw := firstKeyword(q); kw != "SELECT" && kw != "WITH" && kw != "VALUES" {
				add(queryRule, "$.with.query", "query starts with %s; a database check runs one read-only SELECT, WITH or VALUES statement", shownKeyword(kw))
			}
			if name, _ := m["database"].(string); d.dbs[name] != nil {
				if named := namedObjects(q, d.dbs[name].objects); len(named) > 0 {
					r.Targets = nil
					for _, o := range named {
						r.Targets = append(r.Targets, name+"/"+o)
					}
				}
			}
		}
	}
	args, _ := m["args"].([]any)
	for i, a := range args {
		path := fmt.Sprintf("$.with.args[%d]", i)
		switch t := a.(type) {
		case nil, bool, json.Number:
		case string:
			names, err := references(t)
			if err != nil {
				add("HTTP-02", path, "%v", err)
				continue
			}
			for _, n := range names {
				switch {
				case secretRE.MatchString(n):
					add("HTTP-02", path, secretRefusal, n, "a database query's args")
				case isFill(n):
					add("HTTP-02", path, fillRefusal, n, "a database query's args")
				}
			}
		default:
			add("DB-01", path, "args[%d] must be a string, number, boolean or null", i)
		}
	}
	if matchers(p.Expect) == 0 {
		add("EXE-03", "$.expect", "a database check needs at least one expectation")
	}
	if len(p.Save) > 0 && !oneRow(p.Expect) {
		add("EXE-02", "$.save", "a database check can save values only when it expects exactly one row (expect.equal[%q]: 1)", rowCountPath)
	}
	for _, name := range sortedNames(p.Save) {
		if !firstRowColumn(p.Save[name]) {
			add("EXE-02", "$.save", "save %s: %q must name a column of the only row, as %s<column> or %s['<column>']", name, p.Save[name], firstRowPrefix, strings.TrimSuffix(firstRowPrefix, "."))
		}
	}
	return r, nil
}

func firstKeyword(q string) string {
	for {
		q = strings.TrimLeft(q, " \t\r\n\f\v")
		switch {
		case strings.HasPrefix(q, "--"):
			i := strings.IndexByte(q, '\n')
			if i < 0 {
				return ""
			}
			q = q[i+1:]
		case strings.HasPrefix(q, "/*"):
			i := strings.Index(q[2:], "*/")
			if i < 0 {
				return ""
			}
			q = q[i+4:]
		default:
			end := strings.IndexFunc(q, func(r rune) bool {
				return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
			})
			if end < 0 {
				end = len(q)
			}
			return strings.ToUpper(q[:end])
		}
	}
}

func shownKeyword(kw string) string {
	if kw == "" {
		return "no keyword"
	}
	return kw
}

const (
	rowCountPath   = "$.row_count"
	firstRowPrefix = "$.rows[0]."
)

func firstRowColumn(path string) bool {
	segs, err := jsonpath.Parse(path)
	return err == nil && len(segs) >= 3 && jsonpath.String(segs[:2])+"." == firstRowPrefix && !segs[2].IsIndex
}

func oneRow(expect any) bool {
	m, _ := expect.(map[string]any)
	equal, _ := m["equal"].(map[string]any)
	n, ok := equal[rowCountPath].(json.Number)
	if !ok {
		return false
	}
	i, err := strconv.ParseInt(n.String(), 10, 64)
	return err == nil && i == 1
}

func sortedNames(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func matchers(expect any) int {
	m, _ := expect.(map[string]any)
	n := 0
	for _, v := range m {
		switch t := v.(type) {
		case map[string]any:
			n += len(t)
		case []any:
			n += len(t)
		}
	}
	return n
}

func references(s string) ([]string, error) {
	var names []string
	found, err := refs.Names(s)
	if err != nil {
		return nil, err
	}
	for _, m := range found {
		if m != "run.id" && !varName.MatchString(m) && !isFill(m) && !secretRE.MatchString(m) && !refs.Computed(m) {
			return nil, fmt.Errorf("unsupported reference ${%s}: supported are ${run.id}, ${fill(N)}, ${secret.name} and ${name} for values saved by earlier steps", m)
		}
		names = append(names, m)
	}
	return names, nil
}

func isFill(ref string) bool {
	m := fillRE.FindStringSubmatch(ref)
	if m == nil {
		return false
	}
	n, err := strconv.Atoi(m[1])
	return err == nil && n <= 16<<20
}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	if d.repo == nil {
		return protocol.ProveResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the sqlite driver has no binding")
	}
	var shown, failed []string
	for _, name := range d.names {
		db := d.dbs[name]
		if err := db.proveReadOnly(ctx, d.repo); err != nil {
			failed = append(failed, fmt.Sprintf("database %s: %s", name, err.Error()))
			continue
		}
		shown = append(shown, fmt.Sprintf("%s (%s, objects %s)", name, db.path(), strings.Join(db.objects, ", ")))
	}
	proof := protocol.Proof{Name: "read_only"}
	if len(failed) > 0 {
		proof.Status = protocol.ProofFailed
		proof.Detail = strings.Join(failed, "; ")
	} else {
		proof.Status = protocol.ProofProven
		proof.Detail = fmt.Sprintf("the driver opens each database read-only, never creating it and never through a symbolic link, with PRAGMA query_only on, and runs only single read-only statements that read only the declared objects: %s (%s)", strings.Join(shown, "; "), queryRule)
	}
	return protocol.ProveResult{Proofs: []protocol.Proof{proof}}, nil
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.repo == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the sqlite driver has no binding")
	}
	var shown []string
	for _, name := range d.names {
		db := d.dbs[name]
		if err := db.ping(ctx, d.repo); err != nil {
			e := asError(err)
			return protocol.ReadyResult{Detail: fmt.Sprintf("database %s: %s", name, e.Message), Lasting: e.Data.Lasting}, nil
		}
		shown = append(shown, fmt.Sprintf("%s (%s)", name, db.path()))
	}
	return protocol.ReadyResult{Ready: true, Detail: "databases ready: " + strings.Join(shown, ", ")}, nil
}

type queryArgs struct {
	Database string `json:"database"`
	Query    string `json:"query"`
	Args     []any  `json:"args"`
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
	db := d.dbs[a.Database]
	if db == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "database %q is not declared in the policy", a.Database)
	}
	if d.repo == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the sqlite driver has no binding")
	}
	cols, rows, err := db.query(ctx, d.repo, a.Query, a.Args)
	if err != nil {
		return protocol.CallResult{}, err
	}
	seen := map[string]bool{}
	for _, col := range cols {
		if seen[col] {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnsupportedResult, "the query returns two columns named %q; give each column a distinct name", col)
		}
		seen[col] = true
	}
	out := make([]any, len(rows))
	for i, row := range rows {
		m := make(map[string]any, len(cols))
		for j, col := range cols {
			m[col] = row[j]
		}
		out[i] = m
	}
	noun := "rows"
	if len(rows) == 1 {
		noun = "row"
	}
	return protocol.CallResult{
		Fact: map[string]any{"row_count": len(rows), "rows": out},
		Evidence: protocol.Evidence{
			Summary:        fmt.Sprintf("query on %s -> %d %s", a.Database, len(rows), noun),
			RequestExcerpt: strings.TrimSpace(a.Query),
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}

func (d *Driver) Close(ctx context.Context, p protocol.CloseParams) error {
	return protocol.Errorf(protocol.CauseInvalidRequest, "the sqlite driver opens no handles")
}
