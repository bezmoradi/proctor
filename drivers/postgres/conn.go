package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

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
	name    string
	cfg     *pgx.ConnConfig
	secrets []string
	schemas []string
	objects []string
	timeout time.Duration
	pg      *pgx.Conn
	types   map[uint32]arrayType
}

func lastingState(code string) bool {
	return strings.HasPrefix(code, "28") || code == "3D000" || code == "42501"
}

func sqlState(err error) string {
	if pe, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pe.Code
	}
	return ""
}

var (
	passwordField = regexp.MustCompile(`(?i)password=\S+`)
	urlPassword   = regexp.MustCompile(`(://[^:/@\s]*):[^@\s]*@`)
)

func (c *conn) scrub(s string) string {
	for _, secret := range c.secrets {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[redacted]")
		}
	}
	s = passwordField.ReplaceAllString(s, "password=[redacted]")
	return urlPassword.ReplaceAllString(s, "$1:[redacted]@")
}

func (c *conn) classify(ctx context.Context, err error, what string) *protocol.Error {
	var pe *pgconn.PgError
	switch {
	case errors.As(err, &pe):
		if pe.Code == "57014" {
			return protocol.Errorf(protocol.CauseTimeout, "%s: %s (SQLSTATE %s); the driver stops a query at connection %s's timeout of %s, or sooner when the step's deadline comes first, so give a slower query a longer timeout in the postgres driver's policy in proctor.yaml", what, c.scrub(pe.Message), pe.Code, c.name, duration.Format(c.timeout))
		}
		return protocol.Errorf(protocol.CauseQueryError, "%s: %s (SQLSTATE %s)", what, c.scrub(pe.Message), pe.Code)
	case errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil || pgconn.Timeout(err):
		return protocol.Errorf(protocol.CauseTimeout, "%s: timed out", what)
	}
	return protocol.Errorf(protocol.CauseUnreachable, "%s: %s", what, c.scrub(err.Error()))
}

func (c *conn) open(ctx context.Context) error {
	if c.pg != nil && !c.pg.IsClosed() {
		return nil
	}
	c.drop()
	if c.cfg == nil {
		return protocol.Lastingf(protocol.CauseUnreachable, "connection %s: the connection string doesn't parse", c.name)
	}
	cfg := c.cfg.Copy()
	cfg.ConnectTimeout = ConnectTimeout
	cfg.DefaultQueryExecMode = pgx.QueryExecModeDescribeExec
	ctx, cancel := context.WithTimeout(ctx, ConnectTimeout)
	defer cancel()
	pg, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		e := c.classify(ctx, err, "connection "+c.name)
		if e.Data.Cause != protocol.CauseTimeout {
			e.Data.Cause = protocol.CauseUnreachable
		}
		e.Data.Lasting = lastingState(sqlState(err))
		return e
	}
	quoted := make([]string, len(c.schemas))
	for i, s := range c.schemas {
		quoted[i] = pgx.Identifier{s}.Sanitize()
	}
	if _, err := pg.Exec(ctx, "SELECT set_config('search_path', $1, false)", strings.Join(quoted, ", ")); err != nil {
		e := c.classify(ctx, err, "connection "+c.name+": setting search_path")
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = pg.Close(closeCtx)
		closeCancel()
		return e
	}
	c.pg = pg
	return nil
}

func (c *conn) drop() {
	c.types = nil
	if c.pg == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = c.pg.Close(ctx)
	c.pg = nil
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

func (c *conn) begin(ctx context.Context) (pgx.Tx, error) {
	return c.pg.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: pgx.ReadOnly})
}

func (c *conn) query(ctx context.Context, sql string, args []any) ([]string, [][]any, error) {
	kept := c.pg != nil && !c.pg.IsClosed()
	if err := c.open(ctx); err != nil {
		return nil, nil, err
	}
	timeout, err := statementTimeout(ctx, c.timeout)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout+time.Second)
	defer cancel()
	tx, err := c.begin(ctx)
	if err != nil && kept && ctx.Err() == nil {
		c.drop()
		if err := c.open(ctx); err != nil {
			return nil, nil, err
		}
		tx, err = c.begin(ctx)
	}
	if err != nil {
		return nil, nil, c.classify(ctx, err, "connection "+c.name+": begin")
	}
	defer func() {
		rctx, rcancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer rcancel()
		_ = tx.Rollback(rctx)
	}()
	if _, err := tx.Exec(ctx, "SELECT set_config('statement_timeout', $1, true)", fmt.Sprintf("%dms", timeout.Milliseconds())); err != nil {
		return nil, nil, c.classify(ctx, err, "connection "+c.name+": setting statement_timeout")
	}
	all := append([]any{pgx.QueryResultFormats{pgx.TextFormatCode}}, args...)
	rows, err := tx.Query(ctx, sql, all...)
	if err != nil {
		return nil, nil, c.classify(ctx, err, "query")
	}
	defer rows.Close()
	fds := rows.FieldDescriptions()
	cols := make([]string, len(fds))
	for i, fd := range fds {
		cols[i] = fd.Name
	}
	oids := make([]uint32, len(fds))
	for i, fd := range fds {
		oids[i] = fd.DataTypeOID
	}
	var raws [][][]byte
	size := 0
	for rows.Next() {
		if len(raws) == MaxRows {
			return nil, nil, protocol.Errorf(protocol.CauseUnsupportedResult, "query returned more than %d rows", MaxRows)
		}
		raw := rows.RawValues()
		for _, b := range raw {
			size += len(b)
		}
		if size > MaxBytes {
			return nil, nil, protocol.Errorf(protocol.CauseResponseTooLarge, "query returned more than %d MiB of values; select fewer columns or rows, or a part of a long value, such as left(column, 100) or length(column)", MaxBytes>>20)
		}
		row := make([][]byte, len(raw))
		for i, b := range raw {
			if b != nil {
				row[i] = append([]byte{}, b...)
			}
		}
		raws = append(raws, row)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, c.classify(ctx, err, "query")
	}
	rows.Close()
	types, err := c.arrayTypes(ctx, tx, oids)
	if err != nil {
		return nil, nil, err
	}
	out := make([][]any, 0, len(raws))
	for _, raw := range raws {
		row := make([]any, len(raw))
		for i, b := range raw {
			v, err := convertValue(types[oids[i]], oids[i], b)
			if err != nil {
				return nil, nil, protocol.Errorf(protocol.CauseUnsupportedResult, "column %s: %v", cols[i], err)
			}
			row[i] = v
		}
		out = append(out, row)
	}
	return cols, out, nil
}

const (
	oidBool    = 16
	oidBytea   = 17
	oidInt8    = 20
	oidInt2    = 21
	oidInt4    = 23
	oidOID     = 26
	oidJSON    = 114
	oidFloat4  = 700
	oidFloat8  = 701
	oidNumeric = 1700
	oidJSONB   = 3802
)

func convert(oid uint32, b []byte) (any, error) {
	if b == nil {
		return nil, nil
	}
	s := string(b)
	switch oid {
	case oidBool:
		switch s {
		case "t":
			return true, nil
		case "f":
			return false, nil
		}
		return nil, fmt.Errorf("unexpected boolean %q", s)
	case oidInt2, oidInt4, oidInt8, oidOID:
		return json.Number(s), nil
	case oidFloat4, oidFloat8, oidNumeric:
		switch s {
		case "NaN", "Infinity", "-Infinity":
			return s, nil
		}
		return json.Number(s), nil
	case oidJSON, oidJSONB:
		dec := json.NewDecoder(strings.NewReader(s))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		return v, nil
	case oidBytea:
		return nil, errors.New("bytea can't be compared; select encode(column, 'hex') instead")
	}
	return s, nil
}

func argValue(v any) any {
	switch t := v.(type) {
	case nil, string, bool:
		return t
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}
