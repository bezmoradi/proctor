package sqlite

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ncruces/go-sqlite3"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	MaxRows        = 10000
	MaxBytes       = 12 << 20
	MaxLength      = 64 << 20
	QueryTimeout   = 5 * time.Second
	MaxTimeout     = time.Minute
	readyTimeout   = 2 * time.Second
	deadlineMargin = 250 * time.Millisecond
	minStatement   = 10 * time.Millisecond
)

var tableFunctions = []string{"generate_series", "json_each", "json_tree"}

type location struct {
	given string
	real  string
}

type database struct {
	name    string
	objects []string
	allowed map[string]bool
	timeout time.Duration
	given   string
	realDir string
}

func (db *database) path() string {
	if db.realDir == "" {
		return db.given
	}
	return filepath.Join(db.realDir, filepath.Base(db.given))
}

func bindPaths(names []string, dbs map[string]*database, raw any) (*location, error) {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "binding: "+fmt.Sprintf(format, args...))
	}
	fail := func() error {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%s (%s)", strings.Join(msgs, "; "), bindingRule)
	}
	if found := schema.Check(ConnectionSchema, raw); len(found) > 0 {
		for _, m := range found {
			bad("%s", m)
		}
		bad("the sqlite binding has only databases: { <name>: <absolute path> }")
		return nil, fail()
	}
	var conn struct {
		Databases  map[string]string `json:"databases"`
		Repository struct {
			Root string `json:"root"`
		} `json:"repository"`
	}
	if err := protocol.Decode(raw, &conn); err != nil {
		bad("%v; the sqlite binding has only databases: { <name>: <absolute path> }", err)
		return nil, fail()
	}
	if !clean(conn.Repository.Root) {
		bad("repository.root is set by Proctor, as the clean absolute path of the repository; this command gave none")
		return nil, fail()
	}
	repo := &location{given: conn.Repository.Root}
	if real, err := filepath.EvalSymlinks(repo.given); err == nil {
		repo.real = real
	} else {
		bad("repository.root %s can't be read: %v", repo.given, pathProblem(err))
	}
	for _, name := range names {
		if _, ok := conn.Databases[name]; !ok {
			bad("databases.%s is required: the policy names database %s, so give the absolute path of its file, such as databases: { %s: /tmp/app/app.db }", name, name, name)
		}
	}
	keys := make([]string, 0, len(conn.Databases))
	for k := range conn.Databases {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, name := range keys {
		p := conn.Databases[name]
		db := dbs[name]
		switch {
		case db == nil:
			bad("databases.%s names a database the policy doesn't (it names %s); remove it, or add it to the sqlite driver's policy in proctor.yaml", name, strings.Join(names, ", "))
		case !clean(p):
			bad("databases.%s %q must be a clean absolute path, with no .., . or repeated separator", name, p)
		default:
			db.given = p
			if _, err := db.outside(repo); err != nil {
				bad("databases.%s: %s", name, err.Error())
			}
		}
	}
	if len(msgs) > 0 {
		return nil, fail()
	}
	return repo, nil
}

func (db *database) linkProblem(repo *location) error {
	realDir, err := db.outside(repo)
	if err != nil || realDir == "" {
		return nil
	}
	full := filepath.Join(realDir, filepath.Base(db.given))
	fi, err := os.Lstat(full)
	if err != nil {
		return nil
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		return protocol.Lastingf(protocol.CauseInvalidRequest, "binding: databases.%s: %s is a symbolic link, which the driver never follows; give the binding the database file itself (%s)", db.name, full, fileRule)
	case !fi.Mode().IsRegular():
		return protocol.Lastingf(protocol.CauseInvalidRequest, "binding: databases.%s: %s isn't a regular file; give the binding the database file itself (%s)", db.name, full, fileRule)
	}
	if n, ok := links(fi); ok && n > 1 {
		return protocol.Lastingf(protocol.CauseInvalidRequest, "binding: databases.%s: %s has %d hard links, so it may share its content with a file elsewhere; the driver reads only a database file with one link; let the application keep a database file of its own (%s)", db.name, full, n, fileRule)
	}
	return nil
}

func (db *database) outside(repo *location) (string, error) {
	dir := filepath.Dir(db.given)
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("the folder %s can't be read: %v", dir, pathProblem(err))
	}
	pairs := [][2]string{{db.given, repo.given}}
	if repo.real != "" {
		resolved := resolvedPart(dir, realDir, err == nil)
		pairs = append(pairs, [2]string{filepath.Join(resolved, filepath.Base(db.given)), repo.real})
	}
	for _, p := range pairs {
		if within(p[0], p[1]) {
			return "", fmt.Errorf("%s is inside the repository (%s), where the tested commit can plant the database a step reads; give a file outside it, such as one under the instance's folder", db.given, p[1])
		}
	}
	if err != nil {
		return "", nil
	}
	return realDir, nil
}

func resolvedPart(given, real string, exists bool) string {
	if exists {
		return real
	}
	rest := ""
	for p := given; ; {
		parent := filepath.Dir(p)
		rest = filepath.Join(filepath.Base(p), rest)
		if parent == p {
			return given
		}
		if r, err := filepath.EvalSymlinks(parent); err == nil {
			return filepath.Join(r, rest)
		}
		p = parent
	}
}

func within(p, dir string) bool {
	if p == dir {
		return true
	}
	if !strings.HasSuffix(dir, string(filepath.Separator)) {
		dir += string(filepath.Separator)
	}
	return strings.HasPrefix(p, dir)
}

func clean(p string) bool {
	return p != "" && filepath.IsAbs(p) && filepath.Clean(p) == p && !strings.ContainsFunc(p, unicode.IsControl)
}

func pathProblem(err error) string {
	var pe *fs.PathError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "it doesn't exist"
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	case errors.As(err, &pe):
		return pe.Err.Error()
	}
	return err.Error()
}

func (db *database) file(repo *location) (string, error) {
	realDir, err := db.outside(repo)
	switch {
	case err != nil:
		return "", protocol.Lastingf(protocol.CauseInvalidRequest, "%v (%s)", err, bindingRule)
	case realDir == "":
		return "", protocol.Errorf(protocol.CauseUnreachable, "the folder of %s doesn't exist; the driver never creates a database, so the application must make it first (%s)", db.given, fileRule)
	case db.realDir != "" && realDir != db.realDir:
		return "", protocol.Lastingf(protocol.CauseQueryError, "the folder of %s is now %s, not %s as when the driver became ready, so a folder on its way became a symbolic link or was moved; keep the folder where it was while Proctor runs (%s)", db.given, realDir, db.realDir, fileRule)
	}
	full := filepath.Join(realDir, filepath.Base(db.given))
	fi, err := os.Lstat(full)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", protocol.Errorf(protocol.CauseUnreachable, "%s doesn't exist; the driver never creates a database, so the application must make it first (%s)", full, fileRule)
	case err != nil:
		return "", protocol.Errorf(protocol.CauseUnreachable, "%s can't be read: %v (%s)", full, pathProblem(err), fileRule)
	case fi.Mode()&fs.ModeSymlink != 0:
		return "", protocol.Lastingf(protocol.CauseQueryError, "%s is a symbolic link, which the driver never follows; give the binding the database file itself (%s)", full, fileRule)
	case !fi.Mode().IsRegular():
		return "", protocol.Lastingf(protocol.CauseQueryError, "%s isn't a regular file; give the binding the database file itself (%s)", full, fileRule)
	}
	if n, ok := links(fi); ok && n > 1 {
		return "", protocol.Lastingf(protocol.CauseQueryError, "%s has %d hard links, so it may share its content with a file elsewhere; the driver reads only a database file with one link; let the application keep a database file of its own (%s)", full, n, fileRule)
	}
	db.realDir = realDir
	return full, nil
}

type session struct {
	c      *sqlite3.Conn
	db     *database
	denied string
	ctes   map[string]bool
	named  map[string]bool
}

func (db *database) open(path string, busy time.Duration) (*session, error) {
	c, err := sqlite3.OpenFlags(path, sqlite3.OPEN_READONLY|sqlite3.OPEN_NOFOLLOW)
	if err != nil {
		if errors.Is(err, sqlite3.CANTOPEN_SYMLINK) {
			return nil, protocol.Lastingf(protocol.CauseQueryError, "%s is reached through a symbolic link, which the driver never follows; give the binding the real path (%s)", path, fileRule)
		}
		return nil, protocol.Errorf(protocol.CauseUnreachable, "opening %s read-only: %v", path, err)
	}
	s := &session{c: c, db: db}
	if err := s.setup(busy); err != nil {
		_ = c.Close()
		return nil, err
	}
	return s, nil
}

func (s *session) setup(busy time.Duration) error {
	if err := s.c.BusyTimeout(busy); err != nil {
		return s.classify(err, "setting the busy timeout")
	}
	s.c.Limit(sqlite3.LIMIT_LENGTH, MaxLength)
	if err := s.c.Exec("PRAGMA query_only=ON"); err != nil {
		return s.classify(err, "turning on query_only")
	}
	if on, err := s.pragmaOn("query_only"); err != nil || !on {
		if err == nil {
			err = protocol.Lastingf(protocol.CauseQueryError, "PRAGMA query_only didn't turn on (%s)", queryRule)
		}
		return err
	}
	if _, err := s.c.Config(sqlite3.DBCONFIG_DEFENSIVE, true); err != nil {
		return s.classify(err, "turning on defensive mode")
	}
	if _, err := s.c.Config(sqlite3.DBCONFIG_TRUSTED_SCHEMA, false); err != nil {
		return s.classify(err, "turning off trusted_schema")
	}
	shadowed, err := s.shadowedFunctions()
	if err != nil {
		return err
	}
	return s.c.SetAuthorizer(func(action sqlite3.AuthorizerActionCode, name3rd, name4th, schemaName, inner string) sqlite3.AuthorizerReturnCode {
		why := s.db.refusal(action, name3rd, name4th, schemaName, shadowed, s.ctes)
		if why == "" {
			return sqlite3.AUTH_OK
		}
		if action == sqlite3.AUTH_READ && s.named[strings.ToLower(name3rd)] {
			why += fmt.Sprintf("; if %s names a CTE of the query, rename it, since the database has a table, view or table-valued function of that name", name3rd)
		}
		if s.denied == "" {
			s.denied = why
		}
		return sqlite3.AUTH_DENY
	})
}

func (s *session) pragmaOn(name string) (bool, error) {
	st, _, err := s.c.Prepare("PRAGMA " + name)
	if err != nil {
		return false, s.classify(err, "reading PRAGMA "+name)
	}
	defer func() { _ = st.Close() }()
	if !st.Step() {
		return false, s.classify(st.Err(), "reading PRAGMA "+name)
	}
	return st.ColumnInt(0) == 1, nil
}

func (s *session) shadowedFunctions() (map[string]bool, error) {
	st, _, err := s.c.Prepare("SELECT lower(name) FROM sqlite_schema WHERE type IN ('table', 'view') AND lower(name) IN ('generate_series', 'json_each', 'json_tree')")
	if err != nil {
		return nil, s.classify(err, "reading the schema")
	}
	defer func() { _ = st.Close() }()
	out := map[string]bool{}
	for st.Step() {
		out[st.ColumnText(0)] = true
	}
	if err := st.Err(); err != nil {
		return nil, s.classify(err, "reading the schema")
	}
	return out, nil
}

func (db *database) refusal(action sqlite3.AuthorizerActionCode, name3rd, name4th, schemaName string, shadowed, ctes map[string]bool) string {
	switch action {
	case sqlite3.AUTH_SELECT, sqlite3.AUTH_RECURSIVE:
		return ""
	case sqlite3.AUTH_FUNCTION:
		if strings.EqualFold(name4th, "load_extension") {
			return "the query calls load_extension; a check can't load an extension, so read with plain SQL"
		}
		return ""
	case sqlite3.AUTH_READ:
		table := strings.ToLower(name3rd)
		if schemaName != "" && schemaName != "main" {
			return fmt.Sprintf("the query reads %s.%s; the driver reads only the database file itself, schema main, so read the table there", schemaName, name3rd)
		}
		if db.allowed[table] || (name4th == "" && schemaName == "" && ctes[table]) {
			return ""
		}
		for _, f := range tableFunctions {
			if table == f && !shadowed[f] {
				return ""
			}
		}
		return fmt.Sprintf("the query reads %s, which database %s's objects in the sqlite driver's policy don't declare (they are %s); a read through a view reads its tables too, so declare each one", name3rd, db.name, strings.Join(db.objects, ", "))
	}
	return fmt.Sprintf("the query would %s; a database check runs one read-only statement", actionName(action, name3rd, name4th))
}

func actionName(action sqlite3.AuthorizerActionCode, name3rd, name4th string) string {
	switch action {
	case sqlite3.AUTH_INSERT:
		return "insert into " + name3rd
	case sqlite3.AUTH_UPDATE:
		return "update " + name3rd
	case sqlite3.AUTH_DELETE:
		return "delete from " + name3rd
	case sqlite3.AUTH_PRAGMA:
		return "run PRAGMA " + name3rd
	case sqlite3.AUTH_ATTACH:
		return "attach another database"
	case sqlite3.AUTH_DETACH:
		return "detach a database"
	case sqlite3.AUTH_TRANSACTION, sqlite3.AUTH_SAVEPOINT:
		return "start or end a transaction"
	case sqlite3.AUTH_CREATE_INDEX, sqlite3.AUTH_CREATE_TABLE, sqlite3.AUTH_CREATE_TEMP_INDEX, sqlite3.AUTH_CREATE_TEMP_TABLE,
		sqlite3.AUTH_CREATE_TEMP_TRIGGER, sqlite3.AUTH_CREATE_TEMP_VIEW, sqlite3.AUTH_CREATE_TRIGGER, sqlite3.AUTH_CREATE_VIEW, sqlite3.AUTH_CREATE_VTABLE:
		return "create " + name3rd
	case sqlite3.AUTH_DROP_INDEX, sqlite3.AUTH_DROP_TABLE, sqlite3.AUTH_DROP_TEMP_INDEX, sqlite3.AUTH_DROP_TEMP_TABLE,
		sqlite3.AUTH_DROP_TEMP_TRIGGER, sqlite3.AUTH_DROP_TEMP_VIEW, sqlite3.AUTH_DROP_TRIGGER, sqlite3.AUTH_DROP_VIEW, sqlite3.AUTH_DROP_VTABLE:
		return "drop " + name3rd
	case sqlite3.AUTH_ALTER_TABLE:
		return "alter " + name4th
	case sqlite3.AUTH_REINDEX:
		return "reindex"
	case sqlite3.AUTH_ANALYZE:
		return "analyze"
	}
	return fmt.Sprintf("do something other than read (authorizer action %d)", int(action))
}

func (s *session) close() {
	_ = s.c.Close()
}

func (s *session) classify(err error, what string) error {
	if e, ok := errors.AsType[*protocol.Error](err); ok {
		return e
	}
	switch {
	case err == nil:
		return protocol.Errorf(protocol.CauseQueryError, "%s: no row came back", what)
	case s.denied != "":
		return protocol.Errorf(protocol.CauseQueryError, "%s: %s (%s)", what, s.denied, queryRule)
	case errors.Is(err, sqlite3.INTERRUPT):
		return protocol.Errorf(protocol.CauseTimeout, "%s: interrupted; the driver stops a query at database %s's timeout of %s, or sooner when the step's deadline comes first, so give a slower query a longer timeout in the sqlite driver's policy in proctor.yaml", what, s.db.name, duration.Format(s.db.timeout))
	case errors.Is(err, sqlite3.BUSY):
		return protocol.Errorf(protocol.CauseTimeout, "%s: the database stayed locked until the deadline: %v", what, err)
	case errors.Is(err, sqlite3.TOOBIG):
		return protocol.Errorf(protocol.CauseResponseTooLarge, "%s: %v; the driver lets SQLite build a text or blob of at most %d MiB, so select a part of a long value, such as substr(column, 1, 100) or length(column)", what, err, MaxLength>>20)
	case errors.Is(err, sqlite3.READONLY):
		return protocol.Errorf(protocol.CauseQueryError, "%s: %v; the driver opens the file read-only, so SQLite can't roll back a write it finds half done: the application stopped in the middle of a write, which its next open of the file rolls back, or it writes the file from another kernel whose locks SQLite can't see, such as from a container under Docker Desktop on macOS, so run it on the same kernel as Proctor (Sharing the file, in Proctor's docs/reference/drivers/databases.md#sharing-the-file)", what, err)
	case errors.Is(err, sqlite3.NOMEM):
		return protocol.Errorf(protocol.CauseResponseTooLarge, "%s: %v; the query needs more memory than the driver has, so read fewer rows or smaller values", what, err)
	}
	return protocol.Errorf(protocol.CauseQueryError, "%s: %v", what, err)
}

func callTimeout(ctx context.Context, limit time.Duration) (time.Duration, error) {
	t := limit
	if dl, ok := ctx.Deadline(); ok {
		if left := time.Until(dl) - deadlineMargin; left < t {
			t = left
		}
	}
	if t < minStatement {
		return 0, protocol.Errorf(protocol.CauseTimeout, "the deadline leaves no time to run the query")
	}
	return t, nil
}

func (db *database) ping(ctx context.Context, repo *location) error {
	path, err := db.file(repo)
	if err != nil {
		return err
	}
	s, err := db.open(path, readyTimeout)
	if err != nil {
		return err
	}
	defer s.close()
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	s.c.SetInterrupt(ctx)
	st, _, err := s.c.Prepare("SELECT 1")
	if err != nil {
		return s.classify(err, "reading the database")
	}
	defer func() { _ = st.Close() }()
	st.Step()
	if err := st.Err(); err != nil {
		return s.classify(err, "reading the database")
	}
	return nil
}

func (db *database) proveReadOnly(ctx context.Context, repo *location) error {
	path, err := db.file(repo)
	if err != nil {
		return err
	}
	s, err := db.open(path, readyTimeout)
	if err != nil {
		return err
	}
	defer s.close()
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	s.c.SetInterrupt(ctx)
	if ro, _ := s.c.ReadOnly("main"); !ro {
		return errors.New("the connection isn't read-only")
	}
	st, _, err := s.c.Prepare("SELECT 1")
	if err != nil {
		return s.classify(err, "reading the database")
	}
	defer func() { _ = st.Close() }()
	if !st.Step() {
		return s.classify(st.Err(), "reading the database")
	}
	if probe, _, err := s.c.Prepare("CREATE TABLE proctor_probe(x)"); err == nil {
		_ = probe.Close()
		return errors.New("the connection could prepare CREATE TABLE")
	}
	s.denied = ""
	return nil
}

func (db *database) query(ctx context.Context, repo *location, sql string, args []any) (cols []string, out [][]any, err error) {
	defer func() {
		if r := recover(); r != nil {
			cols, out = nil, nil
			err = protocol.Errorf(protocol.CauseResponseTooLarge, "query: SQLite stopped: %v; read fewer rows or smaller values, such as substr(column, 1, 100) or length(column)", r)
		}
	}()
	timeout, err := callTimeout(ctx, db.timeout)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	path, err := db.file(repo)
	if err != nil {
		return nil, nil, err
	}
	s, err := db.open(path, timeout)
	if err != nil {
		return nil, nil, err
	}
	defer s.close()
	s.c.SetInterrupt(ctx)
	if err := s.findCTEs(sql); err != nil {
		return nil, nil, err
	}
	st, tail, err := s.c.Prepare(sql)
	if err != nil {
		return nil, nil, s.classify(err, "query")
	}
	if st == nil {
		return nil, nil, protocol.Errorf(protocol.CauseQueryError, "query holds no statement; write one SELECT (%s)", queryRule)
	}
	defer func() { _ = st.Close() }()
	if tail != "" {
		next, _, err := s.c.Prepare(tail)
		if next != nil {
			_ = next.Close()
		}
		if next != nil || err != nil {
			return nil, nil, protocol.Errorf(protocol.CauseQueryError, "query holds more than one statement; a database check runs one (%s)", queryRule)
		}
	}
	if !st.ReadOnly() {
		return nil, nil, protocol.Errorf(protocol.CauseQueryError, "query isn't a read-only statement; write one SELECT, WITH or VALUES that only reads (%s)", queryRule)
	}
	if err := bind(st, args); err != nil {
		return nil, nil, err
	}
	cols = make([]string, st.ColumnCount())
	for i := range cols {
		cols[i] = st.ColumnName(i)
	}
	size := 0
	for st.Step() {
		if len(out) == MaxRows {
			return nil, nil, protocol.Errorf(protocol.CauseUnsupportedResult, "query returned more than %d rows", MaxRows)
		}
		for i := range cols {
			size += 8
			if t := st.ColumnType(i); t == sqlite3.TEXT || t == sqlite3.BLOB {
				size += len(st.ColumnRawBlob(i))
			}
		}
		if size > MaxBytes {
			return nil, nil, protocol.Errorf(protocol.CauseResponseTooLarge, "query returned more than %d MiB of values; select fewer columns or rows, or a part of a long value, such as substr(column, 1, 100) or length(column)", MaxBytes>>20)
		}
		row := make([]any, len(cols))
		for i := range cols {
			v, err := column(st, i)
			if err != nil {
				return nil, nil, protocol.Errorf(protocol.CauseUnsupportedResult, "column %s: %v", cols[i], err)
			}
			row[i] = v
		}
		out = append(out, row)
	}
	if err := st.Err(); err != nil {
		return nil, nil, s.classify(err, "query")
	}
	return cols, out, nil
}

func (s *session) findCTEs(sql string) error {
	s.ctes, s.named = map[string]bool{}, map[string]bool{}
	for _, name := range cteCandidates(sql) {
		if s.db.allowed[name] {
			continue
		}
		s.named[name] = true
		probe, _, err := s.c.Prepare(`SELECT 1 FROM "` + strings.ReplaceAll(name, `"`, `""`) + `"`)
		if probe != nil {
			_ = probe.Close()
		}
		if err != nil && errors.Is(err, sqlite3.INTERRUPT) {
			return s.classify(err, "query")
		}
		if err != nil && strings.Contains(err.Error(), "no such table") {
			s.ctes[name] = true
		}
	}
	s.denied = ""
	return nil
}

func bind(st *sqlite3.Stmt, args []any) error {
	n := st.BindCount()
	numbered := map[int]int{}
	anonymous := false
	for i := 1; i <= n; i++ {
		name := st.BindName(i)
		switch {
		case name == "" || strings.HasPrefix(name, "?"):
			anonymous = true
		case strings.HasPrefix(name, "$"):
			k, err := strconv.Atoi(name[1:])
			if err != nil || k < 1 || strconv.Itoa(k) != name[1:] {
				return protocol.Errorf(protocol.CauseQueryError, "query parameter %s isn't supported; write ?, ?1 or $1 and give the values in args", name)
			}
			numbered[i] = k
		default:
			return protocol.Errorf(protocol.CauseQueryError, "query parameter %s isn't supported; write ?, ?1 or $1 and give the values in args", name)
		}
	}
	if anonymous && len(numbered) > 0 {
		return protocol.Errorf(protocol.CauseQueryError, "query mixes $N parameters with ? or ?N; write them one way")
	}
	if len(numbered) == 0 {
		if n != len(args) {
			return protocol.Errorf(protocol.CauseQueryError, "query takes %d values, but args gives %d", n, len(args))
		}
		for i := 1; i <= n; i++ {
			if err := bindValue(st, i, args[i-1]); err != nil {
				return err
			}
		}
		return nil
	}
	used := map[int]bool{}
	for i, k := range numbered {
		if k > len(args) {
			return protocol.Errorf(protocol.CauseQueryError, "query uses $%d, but args gives %d values", k, len(args))
		}
		used[k] = true
		if err := bindValue(st, i, args[k-1]); err != nil {
			return err
		}
	}
	if len(used) != len(args) {
		return protocol.Errorf(protocol.CauseQueryError, "query uses %d of the %d values args gives; use each of $1 to $%d", len(used), len(args), len(args))
	}
	return nil
}

func bindValue(st *sqlite3.Stmt, i int, v any) error {
	var err error
	switch t := v.(type) {
	case nil:
		err = st.BindNull(i)
	case bool:
		err = st.BindBool(i, t)
	case string:
		err = st.BindText(i, t)
	case json.Number:
		if n, perr := t.Int64(); perr == nil {
			err = st.BindInt64(i, n)
		} else if f, perr := t.Float64(); perr == nil {
			err = st.BindFloat(i, f)
		} else {
			return protocol.Errorf(protocol.CauseInvalidRequest, "args value %s isn't a number SQLite can hold", t)
		}
	case float64:
		if t == math.Trunc(t) && math.Abs(t) < 1<<53 {
			err = st.BindInt64(i, int64(t))
		} else {
			err = st.BindFloat(i, t)
		}
	default:
		return protocol.Errorf(protocol.CauseInvalidRequest, "args value must be a string, number, boolean or null, not %T", v)
	}
	if err != nil {
		return protocol.Errorf(protocol.CauseQueryError, "binding value %d: %v", i, err)
	}
	return nil
}

func column(st *sqlite3.Stmt, i int) (any, error) {
	switch st.ColumnType(i) {
	case sqlite3.NULL:
		return nil, nil
	case sqlite3.INTEGER:
		return json.Number(strconv.FormatInt(st.ColumnInt64(i), 10)), nil
	case sqlite3.FLOAT:
		f := st.ColumnFloat(i)
		switch {
		case math.IsInf(f, 1):
			return "Infinity", nil
		case math.IsInf(f, -1):
			return "-Infinity", nil
		case math.IsNaN(f):
			return "NaN", nil
		}
		return json.Number(strconv.FormatFloat(f, 'g', -1, 64)), nil
	case sqlite3.TEXT:
		s := st.ColumnText(i)
		if !utf8.ValidString(s) {
			return nil, errors.New("the text isn't UTF-8; select hex(column) instead")
		}
		return s, nil
	case sqlite3.BLOB:
		return base64.StdEncoding.EncodeToString(st.ColumnRawBlob(i)), nil
	}
	return nil, fmt.Errorf("unknown SQLite type %d", st.ColumnType(i))
}

func asError(err error) *protocol.Error {
	if e, ok := errors.AsType[*protocol.Error](err); ok {
		return e
	}
	return protocol.Errorf(protocol.CauseDriverFailed, "%v", err)
}
