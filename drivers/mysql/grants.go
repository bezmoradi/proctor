package mysql

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
)

type privilege struct {
	name string
}

type grant struct {
	role        string
	privileges  []privilege
	kind        string
	db, table   string
	grantOption bool
}

func (g grant) object() string {
	out := g.db + "." + g.table
	if g.table == "" {
		out = g.db
	}
	if g.kind != "" {
		out = g.kind + " " + out
	}
	return out
}

func (c *conn) rows(ctx context.Context, q string, args ...any) ([][]any, error) {
	_, rows, err := c.query(ctx, q, args)
	return rows, err
}

func text(v any) string {
	s, _ := v.(string)
	return s
}

func (c *conn) grantProblems(ctx context.Context) ([]string, error) {
	var problems []string
	rows, err := c.rows(ctx, `SELECT SUBSTRING_INDEX(USER(), '@', 1), SUBSTRING_INDEX(CURRENT_USER(), '@', 1), CURRENT_ROLE(), DATABASE(), @@lower_case_table_names`)
	if err != nil {
		return nil, err
	}
	if len(rows) != 1 {
		return nil, protocol.Errorf(protocol.CauseUnsupportedResult, "can't read the current user")
	}
	login, account, role, database := text(rows[0][0]), text(rows[0][1]), rows[0][2], text(rows[0][3])
	foldCase := fmt.Sprint(rows[0][4]) != "0"
	if login != account {
		problems = append(problems, fmt.Sprintf("the session logged in as %q but runs as account %q, through a proxy or an anonymous account", login, account))
	}
	if r := text(role); r != "" && r != "NONE" {
		problems = append(problems, fmt.Sprintf("the session has role %s active", r))
	}
	if !c.mariadb {
		rows, err := c.rows(ctx, `SELECT @@GLOBAL.mandatory_roles`)
		if err != nil {
			return nil, err
		}
		if len(rows) == 1 && strings.TrimSpace(text(rows[0][0])) != "" {
			problems = append(problems, fmt.Sprintf("the server's mandatory_roles gives every account the roles %s", text(rows[0][0])))
		}
	}

	allowed := map[string]bool{}
	key := func(db, table string) string {
		k := db + "." + table
		if foldCase {
			k = strings.ToLower(k)
		}
		return k
	}
	for _, o := range c.objects {
		db, table, qualified := strings.Cut(o, ".")
		if !qualified {
			db, table = database, o
		}
		if db == "" {
			problems = append(problems, fmt.Sprintf("declared object %s isn't database-qualified, and the session has no database", o))
			continue
		}
		rows, err := c.rows(ctx, `SELECT TABLE_SCHEMA, TABLE_NAME, TABLE_TYPE FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?`, db, table)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			problems = append(problems, fmt.Sprintf("declared object %s.%s doesn't exist, or the user holds no privilege on it", db, table))
			continue
		}
		gotDB, gotTable, kind := text(rows[0][0]), text(rows[0][1]), text(rows[0][2])
		switch {
		case !foldCase && (gotDB != db || gotTable != table):
			problems = append(problems, fmt.Sprintf("declared object %s.%s doesn't exist; the server has %s.%s, and its names are case-sensitive", db, table, gotDB, gotTable))
		case kind != "BASE TABLE" && kind != "VIEW" && kind != "SYSTEM VERSIONED":
			problems = append(problems, fmt.Sprintf("declared object %s.%s is not a table or view (%s)", db, table, kind))
		default:
			allowed[key(gotDB, gotTable)] = true
		}
	}

	type sourced struct{ line, who string }
	var lines []sourced
	own, err := c.grantLines(ctx, "SHOW GRANTS FOR CURRENT_USER()")
	if err != nil {
		return nil, err
	}
	for _, l := range own {
		lines = append(lines, sourced{l, "the user"})
	}
	if c.mariadb && atLeast(c.version, 10, 11) {
		public, err := c.grantLines(ctx, "SHOW GRANTS FOR PUBLIC")
		if err != nil {
			return nil, err
		}
		for _, l := range public {
			lines = append(lines, sourced{l, "PUBLIC, and so every account,"})
		}
	}
	for _, sl := range lines {
		line, who := sl.line, sl.who
		upper := strings.ToUpper(line)
		if strings.HasPrefix(upper, "REVOKE ") || strings.HasPrefix(upper, "SET DEFAULT ROLE ") {
			continue
		}
		g, ok := parseGrant(line)
		if !ok {
			problems = append(problems, fmt.Sprintf("SHOW GRANTS returned a line the driver can't read: %s", grantHead(line)))
			continue
		}
		if g.role != "" {
			problems = append(problems, fmt.Sprintf("%s is granted role %s; grant SELECT on the declared objects to the user itself", who, g.role))
			continue
		}
		for _, p := range g.privileges {
			switch {
			case p.name == "USAGE":
			case p.name == "SELECT" && g.kind == "" && g.db == "*":
				problems = append(problems, fmt.Sprintf("%s holds SELECT on every database (*.*)", who))
			case p.name == "SELECT" && g.kind == "" && g.table == "*":
				problems = append(problems, fmt.Sprintf("%s holds SELECT on every table of database %s, wider than the declared objects", who, g.db))
			case p.name == "SELECT" && g.kind == "" && g.table != "" && allowed[key(g.db, g.table)]:
			case p.name == "SELECT" && g.kind == "" && g.table != "":
				problems = append(problems, fmt.Sprintf("%s can read %s.%s, which proctor.yaml doesn't declare", who, g.db, g.table))
			default:
				problems = append(problems, fmt.Sprintf("%s holds %s on %s", who, p.name, g.object()))
			}
		}
		if g.grantOption {
			problems = append(problems, fmt.Sprintf("%s holds GRANT OPTION on %s", who, g.object()))
		}
	}
	if len(problems) > 0 {
		return problems, nil
	}
	return c.unlistedGrants(ctx, func(db, table string) bool { return allowed[key(db, table)] })
}

const systemSchemas = `('information_schema', 'mysql', 'performance_schema', 'sys')`

func (c *conn) unlistedGrants(ctx context.Context, declared func(db, table string) bool) ([]string, error) {
	const why = "through a grant SHOW GRANTS doesn't list, such as one to the anonymous user ''@'%', which every account gets: revoke it, or drop that user"
	tables, err := c.rows(ctx, `SELECT TABLE_SCHEMA, TABLE_NAME FROM information_schema.TABLES WHERE LOWER(TABLE_SCHEMA) NOT IN `+systemSchemas+` ORDER BY 1, 2`)
	if err != nil {
		return nil, err
	}
	var problems []string
	seen := map[string]bool{}
	for _, r := range tables {
		db, table := text(r[0]), text(r[1])
		seen[db] = true
		if !declared(db, table) {
			problems = append(problems, fmt.Sprintf("the user has a privilege on %s.%s, which proctor.yaml doesn't declare, %s", db, table, why))
		}
	}
	schemas, err := c.rows(ctx, `SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE LOWER(SCHEMA_NAME) NOT IN `+systemSchemas+` ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	for _, r := range schemas {
		if db := text(r[0]); !seen[db] {
			problems = append(problems, fmt.Sprintf("the user has a privilege on database %s, which holds no declared object, %s", db, why))
		}
	}
	return problems, nil
}

func (c *conn) grantLines(ctx context.Context, q string) ([]string, error) {
	rows, err := c.rows(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		if len(r) != 1 {
			return nil, protocol.Errorf(protocol.CauseUnsupportedResult, "%s returned %d columns", q, len(r))
		}
		out = append(out, text(r[0]))
	}
	return out, nil
}

func grantHead(line string) string {
	if i := topLevel(line, " TO "); i >= 0 {
		return line[:i]
	}
	if len(line) > 40 {
		return line[:40] + "..."
	}
	return line
}

func topLevel(s, word string) int {
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case quote != 0:
			if ch == '\\' && quote == '\'' {
				i++
			} else if ch == quote {
				if i+1 < len(s) && s[i+1] == quote {
					i++
				} else {
					quote = 0
				}
			}
		case ch == '`' || ch == '\'' || ch == '"':
			quote = ch
		case ch == '(':
			depth++
		case ch == ')':
			depth--
		case depth == 0 && strings.HasPrefix(strings.ToUpper(s[i:]), word):
			return i
		}
	}
	return -1
}

func splitTop(s string) []string {
	var out []string
	for {
		i := topLevel(s, ",")
		if i < 0 {
			return append(out, strings.TrimSpace(s))
		}
		out = append(out, strings.TrimSpace(s[:i]))
		s = s[i+1:]
	}
}

func blankQuoted(s string) string {
	b := []byte(s)
	var quote byte
	for i := 0; i < len(b); i++ {
		ch := b[i]
		switch {
		case quote != 0:
			if ch == '\\' && quote == '\'' && i+1 < len(b) {
				b[i], b[i+1] = ' ', ' '
				i++
				continue
			}
			if ch == quote {
				if i+1 < len(b) && b[i+1] == quote {
					b[i], b[i+1] = ' ', ' '
					i++
					continue
				}
				quote = 0
				continue
			}
			b[i] = ' '
		case ch == '`' || ch == '\'' || ch == '"':
			quote = ch
		}
	}
	return string(b)
}

func parseGrant(line string) (grant, bool) {
	var g grant
	if !strings.HasPrefix(strings.ToUpper(line), "GRANT ") {
		return g, false
	}
	rest := line[len("GRANT "):]
	to := topLevel(rest, " TO ")
	if to < 0 {
		return g, false
	}
	on := topLevel(rest[:to], " ON ")
	if on < 0 {
		g.role = strings.TrimSpace(rest[:to])
		return g, g.role != ""
	}
	g.grantOption = strings.Contains(strings.ToUpper(blankQuoted(rest[to:])), " GRANT OPTION")
	for _, p := range splitTop(rest[:on]) {
		name, _, _ := strings.Cut(p, "(")
		name = strings.ToUpper(strings.Join(strings.Fields(name), " "))
		if name == "" {
			return g, false
		}
		g.privileges = append(g.privileges, privilege{name: name})
	}
	obj := strings.TrimSpace(rest[on+len(" ON ") : to])
	upper := strings.ToUpper(obj)
	for _, kind := range []string{"PACKAGE BODY ", "PACKAGE ", "PROCEDURE ", "FUNCTION ", "TABLE "} {
		if strings.HasPrefix(upper, kind) {
			if kind != "TABLE " {
				g.kind = strings.TrimSpace(kind)
			}
			obj = strings.TrimSpace(obj[len(kind):])
			break
		}
	}
	for _, p := range g.privileges {
		if p.name == "PROXY" {
			g.kind, g.db = "account", obj
			return g, true
		}
	}
	first, rest2, ok := identifier(obj)
	if !ok {
		return g, false
	}
	g.db = first
	if rest2 == "" {
		return g, true
	}
	if rest2[0] != '.' {
		return g, false
	}
	second, tail, ok := identifier(rest2[1:])
	if !ok || tail != "" {
		return g, false
	}
	g.table = second
	return g, true
}

func identifier(s string) (string, string, bool) {
	if s == "" {
		return "", "", false
	}
	if s[0] == '*' {
		return "*", s[1:], true
	}
	if s[0] == '`' {
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			if s[i] == '`' {
				if i+1 < len(s) && s[i+1] == '`' {
					b.WriteByte('`')
					i++
					continue
				}
				return b.String(), s[i+1:], true
			}
			b.WriteByte(s[i])
		}
		return "", "", false
	}
	end := strings.IndexAny(s, ". ")
	if end < 0 {
		end = len(s)
	}
	if end == 0 {
		return "", "", false
	}
	return s[:end], s[end:], true
}

func atLeast(version string, major, minor int) bool {
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 2 {
		return true
	}
	ma, err1 := strconv.Atoi(parts[0])
	mi, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return true
	}
	return ma > major || ma == major && mi >= minor
}
