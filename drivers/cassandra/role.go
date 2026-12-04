package cassandra

import (
	"context"
	"fmt"
	"sort"
	"strings"

	gocql "github.com/apache/cassandra-gocql-driver/v2"
)

const authGuide = "run the cluster with authenticator PasswordAuthenticator and authorizer CassandraAuthorizer, and give the driver a role that holds only SELECT on the declared tables"

func quoteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

type grant struct {
	role, resource, permission string
}

func (d *Driver) roleProblems(ctx context.Context, c *conn) ([]string, error) {
	if err := c.open(ctx); err != nil {
		return nil, err
	}
	user := d.bind.user
	if !c.asked.Load() {
		return []string{fmt.Sprintf("the cluster at %s let the driver in without asking for a password, so it runs AllowAllAuthenticator: any client can write, and no role check can prove the driver only reads; %s", d.bind.hostsText(), authGuide)}, nil
	}
	ask := func(stmt string) ([]map[string]any, []string, error) {
		_, rows, err := c.list(ctx, stmt)
		if err == nil {
			return rows, nil, nil
		}
		if re, ok := requestError(err); ok && (re.Code() == gocql.ErrCodeUnauthorized || re.Code() == gocql.ErrCodeInvalid || re.Code() == gocql.ErrCodeSyntax) {
			return nil, []string{fmt.Sprintf("the cluster answered %s with %q, so the driver can't read the role's permissions and can't prove it only reads; %s", stmt, d.bind.scrub(re.Message()), authGuide)}, nil
		}
		return nil, nil, c.classify(ctx, err, stmt)
	}
	roles, refused, err := ask("LIST ROLES OF " + quoteLiteral(user))
	if err != nil || refused != nil {
		return refused, err
	}
	var problems []string
	found := false
	for _, r := range roles {
		name, _ := r["role"].(string)
		if name == user {
			found = true
		}
		if r["super"] == true {
			if name == user {
				problems = append(problems, fmt.Sprintf("role %s is a superuser", user))
			} else {
				problems = append(problems, fmt.Sprintf("role %s is a superuser through role %s, which it holds", user, name))
			}
		}
	}
	if !found {
		problems = append(problems, fmt.Sprintf("LIST ROLES OF %s doesn't list the role itself", quoteLiteral(user)))
	}
	perms, refused, err := ask("LIST ALL PERMISSIONS OF " + quoteLiteral(user))
	if err != nil || refused != nil {
		return refused, err
	}
	var grants []grant
	for _, p := range perms {
		g := grant{}
		g.role, _ = p["role"].(string)
		g.resource, _ = p["resource"].(string)
		g.permission, _ = p["permission"].(string)
		grants = append(grants, g)
	}
	declared := map[string]bool{}
	for _, name := range d.names {
		cn := d.conns[name]
		for _, t := range cn.tables {
			declared[cn.keyspace+"."+t] = true
		}
	}
	existing := map[string]map[string]bool{}
	readAll := func(ks string) (map[string]bool, error) {
		if m, ok := existing[ks]; ok {
			return m, nil
		}
		m := map[string]bool{}
		for _, stmt := range []string{
			"SELECT table_name FROM system_schema.tables WHERE keyspace_name = " + quoteLiteral(ks),
			"SELECT view_name AS table_name FROM system_schema.views WHERE keyspace_name = " + quoteLiteral(ks),
		} {
			_, rows, err := c.list(ctx, stmt)
			if err != nil {
				return nil, c.classify(ctx, err, "reading the tables of keyspace "+ks)
			}
			for _, r := range rows {
				if t, ok := r["table_name"].(string); ok {
					m[t] = true
				}
			}
		}
		existing[ks] = m
		return m, nil
	}
	for _, full := range sortedKeys(declared) {
		ks, t, _ := strings.Cut(full, ".")
		tables, err := readAll(ks)
		if err != nil {
			return nil, err
		}
		if !tables[t] {
			problems = append(problems, fmt.Sprintf("declared table %s doesn't exist", full))
		}
	}
	through := func(g grant) string {
		if g.role == "" || g.role == user {
			return ""
		}
		return fmt.Sprintf(" through role %s, which it holds", g.role)
	}
	for _, g := range grants {
		kind, name := resource(g.resource)
		switch {
		case g.permission == "DESCRIBE":
		case g.permission != "SELECT":
			problems = append(problems, fmt.Sprintf("role %s holds %s on %s%s", user, g.permission, g.resource, through(g)))
		case kind == "table" && declared[name]:
		case kind == "table":
			problems = append(problems, fmt.Sprintf("role %s can read %s%s, which proctor.yaml doesn't declare", user, name, through(g)))
		case kind == "keyspace":
			tables, err := readAll(name)
			if err != nil {
				return nil, err
			}
			var extra []string
			for _, t := range sortedKeys(tables) {
				if !declared[name+"."+t] {
					extra = append(extra, name+"."+t)
				}
			}
			if len(extra) > 0 {
				problems = append(problems, fmt.Sprintf("role %s can read every table of keyspace %s%s, and proctor.yaml doesn't declare %s; grant SELECT on the declared tables instead", user, name, through(g), strings.Join(extra, ", ")))
			}
		default:
			problems = append(problems, fmt.Sprintf("role %s holds SELECT on %s%s, which reaches beyond the declared tables", user, g.resource, through(g)))
		}
	}
	return problems, nil
}

func resource(r string) (string, string) {
	inner, ok := strings.CutPrefix(r, "<")
	if !ok {
		return "", ""
	}
	inner, ok = strings.CutSuffix(inner, ">")
	if !ok {
		return "", ""
	}
	if name, ok := strings.CutPrefix(inner, "table "); ok {
		return "table", name
	}
	if name, ok := strings.CutPrefix(inner, "keyspace "); ok {
		return "keyspace", name
	}
	return "", ""
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (c *conn) list(ctx context.Context, stmt string) ([]string, []map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	iter := c.session.Query(stmt).Consistency(gocql.One).PageSize(PageSize).IterContext(ctx)
	rr := newRowReader(iter.Columns())
	var rows []map[string]any
	for iter.Scan(rr.dest...) {
		row, err := rr.row()
		if err != nil {
			_ = iter.Close()
			return nil, nil, err
		}
		rows = append(rows, row)
	}
	if err := iter.Close(); err != nil {
		return nil, nil, err
	}
	return rr.names, rows, nil
}
