package mysql

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	gomysql "github.com/go-sql-driver/mysql"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
)

const (
	MaxRows        = 10000
	MaxBytes       = 12 << 20
	QueryTimeout   = 5 * time.Second
	MaxTimeout     = time.Minute
	ConnectTimeout = 5 * time.Second
	deadlineMargin = 250 * time.Millisecond
	minStatement   = 10 * time.Millisecond
)

type conn struct {
	name     string
	cfg      *gomysql.Config
	caBundle bool
	secrets  []string
	objects  []string
	timeout  time.Duration
	db       *sql.DB
	sc       *sql.Conn
	mariadb  bool
	version  string
	broken   bool
}

const (
	errDBAccessDenied   = 1044
	errAccessDenied     = 1045
	errBadDB            = 1049
	errAccessDeniedNoPW = 1698
	errQueryTimeout     = 3024
	errStatementTimeout = 1969
	errQueryInterrupted = 1317
)

func lastingNumber(n uint16) bool {
	return n == errDBAccessDenied || n == errAccessDenied || n == errBadDB || n == errAccessDeniedNoPW
}

var (
	passwordField = regexp.MustCompile(`(?i)password=\S+`)
	dsnPassword   = regexp.MustCompile(`([^:/@\s()]+):[^@\s]*@(tcp|unix|tcp4|tcp6)\(`)
)

func (c *conn) scrub(s string) string {
	for _, secret := range c.secrets {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[redacted]")
		}
	}
	s = passwordField.ReplaceAllString(s, "password=[redacted]")
	return dsnPassword.ReplaceAllString(s, "$1:[redacted]@$2(")
}

func (c *conn) classify(ctx context.Context, err error, what string) *protocol.Error {
	var me *gomysql.MySQLError
	switch {
	case errors.As(err, &me):
		state := ""
		if me.SQLState != [5]byte{} {
			state = ", SQLSTATE " + string(me.SQLState[:])
		}
		if me.Number == errQueryTimeout || me.Number == errStatementTimeout || me.Number == errQueryInterrupted {
			return protocol.Errorf(protocol.CauseTimeout, "%s: %s (error %d%s); the driver stops a query at connection %s's timeout of %s, or sooner when the step's deadline comes first, so give a slower query a longer timeout in the mysql driver's policy in proctor.yaml", what, c.scrub(me.Message), me.Number, state, c.name, duration.Format(c.timeout))
		}
		return protocol.Errorf(protocol.CauseQueryError, "%s: %s (error %d%s)", what, c.scrub(me.Message), me.Number, state)
	case errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil:
		return protocol.Errorf(protocol.CauseTimeout, "%s: timed out", what)
	}
	return protocol.Errorf(protocol.CauseUnreachable, "%s: %s", what, c.scrub(err.Error()))
}

func certProblem(err error) bool {
	var ua x509.UnknownAuthorityError
	var ci x509.CertificateInvalidError
	var he x509.HostnameError
	var ve *tls.CertificateVerificationError
	return errors.As(err, &ve) || errors.As(err, &ua) || errors.As(err, &ci) || errors.As(err, &he) || errors.Is(err, gomysql.ErrNoTLS)
}

func (c *conn) open(ctx context.Context) error {
	if c.sc != nil {
		return nil
	}
	if c.cfg == nil {
		return protocol.Lastingf(protocol.CauseNotConfigured, "connection %s has no DSN from the binding", c.name)
	}
	connector, err := gomysql.NewConnector(c.cfg.Clone())
	if err != nil {
		return protocol.Lastingf(protocol.CauseUnreachable, "connection %s: %s", c.name, c.scrub(err.Error()))
	}
	db := sql.OpenDB(connector)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	ctx, cancel := context.WithTimeout(ctx, ConnectTimeout)
	defer cancel()
	sc, err := db.Conn(ctx)
	if err != nil {
		_ = db.Close()
		var me *gomysql.MySQLError
		e := c.classify(ctx, err, "connection "+c.name)
		if e.Data.Cause != protocol.CauseTimeout {
			e.Data.Cause = protocol.CauseUnreachable
		}
		switch {
		case errors.As(err, &me):
			e.Data.Lasting = lastingNumber(me.Number)
		case certProblem(err):
			e.Data.Lasting = true
			if !c.caBundle {
				e.Message += fmt.Sprintf("; set %s%s in the binding to the CA certificate that signs the server's certificate", c.name, caSuffix)
			}
		}
		return e
	}
	var version string
	setup := []string{
		"SET SESSION TRANSACTION READ ONLY",
		"SET SESSION time_zone = '+00:00'",
	}
	for _, stmt := range setup {
		if _, err := sc.ExecContext(ctx, stmt); err != nil {
			e := c.classify(ctx, err, "connection "+c.name+": "+stmt)
			_ = sc.Close()
			_ = db.Close()
			return e
		}
	}
	if err := sc.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
		e := c.classify(ctx, err, "connection "+c.name+": reading the server version")
		_ = sc.Close()
		_ = db.Close()
		return e
	}
	c.db, c.sc, c.version, c.mariadb = db, sc, version, strings.Contains(strings.ToLower(version), "mariadb")
	return nil
}

func (c *conn) drop() {
	if c.sc != nil {
		_ = c.sc.Close()
	}
	if c.db != nil {
		_ = c.db.Close()
	}
	c.db, c.sc = nil, nil
}

func (c *conn) ping(ctx context.Context) error {
	_, _, err := c.query(ctx, "SELECT 1", nil)
	return err
}

func statementTimeout(ctx context.Context, limit time.Duration) (time.Duration, error) {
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

func (c *conn) query(ctx context.Context, q string, args []any) ([]string, [][]any, error) {
	c.broken = false
	cols, rows, err := c.run(ctx, q, args)
	if c.broken {
		c.drop()
	}
	return cols, rows, err
}

func (c *conn) fail(ctx context.Context, err error, what string) error {
	if _, ok := errors.AsType[*gomysql.MySQLError](err); !ok {
		c.broken = true
	}
	return c.classify(ctx, err, what)
}

func (c *conn) limit(ctx context.Context, timeout time.Duration) error {
	set := fmt.Sprintf("SET SESSION max_execution_time = %d", timeout.Milliseconds())
	if c.mariadb {
		set = fmt.Sprintf("SET SESSION max_statement_time = %.3f", timeout.Seconds())
	}
	_, err := c.sc.ExecContext(ctx, set)
	return err
}

func (c *conn) run(ctx context.Context, q string, args []any) ([]string, [][]any, error) {
	kept := c.sc != nil
	if err := c.open(ctx); err != nil {
		return nil, nil, err
	}
	timeout, err := statementTimeout(ctx, c.timeout)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout+time.Second)
	defer cancel()
	err = c.limit(ctx, timeout)
	if err != nil && kept && ctx.Err() == nil {
		c.drop()
		if err := c.open(ctx); err != nil {
			return nil, nil, err
		}
		err = c.limit(ctx, timeout)
	}
	if err != nil {
		return nil, nil, c.fail(ctx, err, "connection "+c.name+": setting the statement time limit")
	}
	tx, err := c.sc.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted, ReadOnly: true})
	if err != nil {
		return nil, nil, c.fail(ctx, err, "connection "+c.name+": begin")
	}
	defer func() { _ = tx.Rollback() }()
	before, err := c.exceeded(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	start := time.Now()
	cols, out, err := c.read(ctx, tx, q, args)
	elapsed := time.Since(start)
	if err != nil {
		return nil, nil, err
	}
	after, err := c.exceeded(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	switch {
	case after > before:
		return nil, nil, protocol.Errorf(protocol.CauseTimeout, "query: the server stopped the query at its time limit of %s (%s went up), and its answer can be what it had by then, such as 1 from an interrupted SLEEP() or 0 from BENCHMARK(); %s", duration.Format(timeout.Round(time.Millisecond)), c.exceededStatus(), c.limitAdvice())
	case elapsed >= timeout:
		return nil, nil, protocol.Errorf(protocol.CauseTimeout, "query: the query took %s, as long as its time limit of %s, so the server may have cut it short; %s", duration.Format(elapsed.Round(time.Millisecond)), duration.Format(timeout.Round(time.Millisecond)), c.limitAdvice())
	}
	return cols, out, nil
}

func (c *conn) limitAdvice() string {
	return fmt.Sprintf("the driver stops a query at connection %s's timeout of %s, or sooner when the step's deadline comes first, so give a slower query a longer timeout in the mysql driver's policy in proctor.yaml", c.name, duration.Format(c.timeout))
}

func (c *conn) exceededStatus() string {
	if c.mariadb {
		return "Max_statement_time_exceeded"
	}
	return "Max_execution_time_exceeded"
}

func (c *conn) exceeded(ctx context.Context, tx *sql.Tx) (int64, error) {
	status := c.exceededStatus()
	var name, value string
	err := tx.QueryRowContext(ctx, "SHOW SESSION STATUS LIKE '"+status+"'").Scan(&name, &value)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, protocol.Lastingf(protocol.CauseQueryError, "connection %s: the server reports no %s status, so the driver can't tell a query its time limit cut short from one that finished; the mysql driver needs MySQL 5.7.8 or later, or MariaDB 10.1 or later", c.name, status)
	}
	if err != nil {
		return 0, c.fail(ctx, err, "connection "+c.name+": reading "+status)
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, protocol.Errorf(protocol.CauseQueryError, "connection %s: %s is %q, not a number", c.name, status, value)
	}
	return n, nil
}

func (c *conn) read(ctx context.Context, tx *sql.Tx, q string, args []any) ([]string, [][]any, error) {
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, nil, c.fail(ctx, err, "query")
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		return nil, nil, c.fail(ctx, err, "query")
	}
	types, err := rows.ColumnTypes()
	if err != nil {
		return nil, nil, c.fail(ctx, err, "query")
	}
	var out [][]any
	size := 0
	for rows.Next() {
		if len(out) == MaxRows {
			return nil, nil, protocol.Errorf(protocol.CauseUnsupportedResult, "query returned more than %d rows", MaxRows)
		}
		raw := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range raw {
			ptrs[i] = &raw[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, nil, c.fail(ctx, err, "query")
		}
		for _, v := range raw {
			switch t := v.(type) {
			case []byte:
				size += len(t)
			case string:
				size += len(t)
			default:
				size += 8
			}
		}
		if size > MaxBytes {
			return nil, nil, protocol.Errorf(protocol.CauseResponseTooLarge, "query returned more than %d MiB of values; select fewer columns or rows, or a part of a long value, such as LEFT(column, 100) or LENGTH(column)", MaxBytes>>20)
		}
		row := make([]any, len(raw))
		for i, v := range raw {
			cv, err := convert(types[i].DatabaseTypeName(), v)
			if err != nil {
				return nil, nil, protocol.Errorf(protocol.CauseUnsupportedResult, "column %s: %v", cols[i], err)
			}
			row[i] = cv
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, c.fail(ctx, err, "query")
	}
	return cols, out, nil
}

var (
	integerText = regexp.MustCompile(`^-?[0-9]+$`)
	decimalText = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)
)

func convert(dbType string, v any) (any, error) {
	switch t := v.(type) {
	case nil:
		return nil, nil
	case int64:
		return json.Number(strconv.FormatInt(t, 10)), nil
	case uint64:
		return json.Number(strconv.FormatUint(t, 10)), nil
	case float32:
		return floatNumber(float64(t), 32), nil
	case float64:
		return floatNumber(t, 64), nil
	case bool:
		return t, nil
	case string:
		return convertText(dbType, []byte(t))
	case []byte:
		return convertText(dbType, t)
	}
	return nil, fmt.Errorf("unexpected %s value of Go type %T", dbType, v)
}

func convertText(dbType string, b []byte) (any, error) {
	s := string(b)
	switch dbType {
	case "TINYINT", "SMALLINT", "MEDIUMINT", "INT", "BIGINT", "YEAR",
		"UNSIGNED TINYINT", "UNSIGNED SMALLINT", "UNSIGNED MEDIUMINT", "UNSIGNED INT", "UNSIGNED BIGINT":
		if !integerText.MatchString(s) {
			return nil, fmt.Errorf("unexpected %s %q", dbType, s)
		}
		return json.Number(s), nil
	case "FLOAT", "DOUBLE":
		bits := 64
		if dbType == "FLOAT" {
			bits = 32
		}
		f, err := strconv.ParseFloat(s, bits)
		if err != nil {
			return nil, fmt.Errorf("unexpected %s %q", dbType, s)
		}
		return floatNumber(f, bits), nil
	case "DECIMAL":
		if !decimalText.MatchString(s) {
			return nil, fmt.Errorf("unexpected DECIMAL %q", s)
		}
		return json.Number(s), nil
	case "BIT":
		if len(b) > 8 {
			return nil, fmt.Errorf("a BIT value of %d bytes", len(b))
		}
		var n uint64
		for _, x := range b {
			n = n<<8 | uint64(x)
		}
		return json.Number(strconv.FormatUint(n, 10)), nil
	case "JSON":
		dec := json.NewDecoder(strings.NewReader(s))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		return v, nil
	case "BINARY", "VARBINARY", "BLOB", "TINYBLOB", "MEDIUMBLOB", "LONGBLOB", "GEOMETRY":
		return nil, fmt.Errorf("%s can't be compared; select HEX(column) or TO_BASE64(column) instead", dbType)
	}
	if !utf8.Valid(b) {
		return nil, fmt.Errorf("%s isn't valid UTF-8 text; select HEX(column) or TO_BASE64(column) instead", dbType)
	}
	return s, nil
}

func floatNumber(f float64, bits int) any {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	format := byte('f')
	if a := math.Abs(f); a != 0 && (a < 1e-6 || a >= 1e21) {
		format = 'g'
	}
	return json.Number(strconv.FormatFloat(f, format, -1, bits))
}

func argValue(v any) any {
	switch t := v.(type) {
	case nil, string, bool:
		return t
	case json.Number:
		if i, err := strconv.ParseInt(t.String(), 10, 64); err == nil {
			return i
		}
		if u, err := strconv.ParseUint(t.String(), 10, 64); err == nil {
			return u
		}
		return t.String()
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}
