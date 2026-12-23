package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const oidBoxArray = 1020

type arrayType struct {
	elem  uint32
	delim byte
	array bool
}

func (c *conn) arrayTypes(ctx context.Context, tx pgx.Tx, oids []uint32) (map[uint32]arrayType, error) {
	if c.types == nil {
		c.types = map[uint32]arrayType{}
	}
	out := map[uint32]arrayType{}
	var unknown []uint32
	for _, oid := range oids {
		if _, done := out[oid]; done {
			continue
		}
		if t, ok := c.types[oid]; ok {
			out[oid] = t
			continue
		}
		if scalarOID(oid) {
			out[oid] = arrayType{}
			continue
		}
		if t, ok := c.pg.TypeMap().TypeForOID(oid); ok {
			at := arrayType{}
			if codec, isArray := t.Codec.(*pgtype.ArrayCodec); isArray && codec.ElementType != nil {
				at = arrayType{elem: codec.ElementType.OID, delim: ',', array: true}
				if oid == oidBoxArray {
					at.delim = ';'
				}
			}
			out[oid], c.types[oid] = at, at
			continue
		}
		out[oid] = arrayType{}
		unknown = append(unknown, oid)
	}
	if len(unknown) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT a.oid, a.typelem, e.typdelim FROM pg_catalog.pg_type a JOIN pg_catalog.pg_type e ON e.oid = a.typelem WHERE a.oid = ANY($1) AND a.typcategory = 'A' AND a.typinput = 'pg_catalog.array_in'::regproc`, unknown)
	if err != nil {
		return nil, c.classify(ctx, err, "reading the column types")
	}
	defer rows.Close()
	for rows.Next() {
		var oid, elem uint32
		var delim string
		if err := rows.Scan(&oid, &elem, &delim); err != nil {
			return nil, c.classify(ctx, err, "reading the column types")
		}
		d := byte(',')
		if len(delim) == 1 {
			d = delim[0]
		}
		out[oid] = arrayType{elem: elem, delim: d, array: true}
	}
	if err := rows.Err(); err != nil {
		return nil, c.classify(ctx, err, "reading the column types")
	}
	for _, oid := range unknown {
		c.types[oid] = out[oid]
	}
	return out, nil
}

func scalarOID(oid uint32) bool {
	switch oid {
	case oidBool, oidBytea, oidInt8, oidInt2, oidInt4, oidOID, oidJSON, oidFloat4, oidFloat8, oidNumeric, oidJSONB:
		return true
	}
	return false
}

func convertValue(t arrayType, oid uint32, b []byte) (any, error) {
	if b == nil || !t.array {
		return convert(oid, b)
	}
	tree, err := parseArray(string(b), t.delim)
	if err != nil {
		return nil, err
	}
	return arrayElements(tree, t.elem)
}

func arrayElements(v any, elem uint32) (any, error) {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			c, err := arrayElements(e, elem)
			if err != nil {
				return nil, err
			}
			out[i] = c
		}
		return out, nil
	case string:
		c, err := convert(elem, []byte(x))
		if err != nil {
			return nil, fmt.Errorf("array element: %v", err)
		}
		return c, nil
	}
	return nil, nil
}

type arrayParser struct {
	s     string
	i     int
	delim byte
}

func parseArray(s string, delim byte) (any, error) {
	p := &arrayParser{s: s, delim: delim}
	if strings.HasPrefix(s, "[") {
		eq := strings.IndexByte(s, '=')
		if eq < 0 {
			return nil, fmt.Errorf("unexpected array %q", s)
		}
		p.i = eq + 1
	}
	v, err := p.array()
	if err != nil {
		return nil, err
	}
	if p.i != len(s) {
		return nil, fmt.Errorf("unexpected text after the array at byte %d", p.i)
	}
	return v, nil
}

func (p *arrayParser) fail(what string) error {
	return fmt.Errorf("unexpected array text: %s at byte %d", what, p.i)
}

func (p *arrayParser) array() ([]any, error) {
	if p.i >= len(p.s) || p.s[p.i] != '{' {
		return nil, p.fail("expected {")
	}
	p.i++
	out := []any{}
	if p.i < len(p.s) && p.s[p.i] == '}' {
		p.i++
		return out, nil
	}
	for {
		if p.i >= len(p.s) {
			return nil, p.fail("the array never ends")
		}
		var v any
		var err error
		switch p.s[p.i] {
		case '{':
			v, err = p.array()
		case '"':
			v, err = p.quoted()
		default:
			v, err = p.unquoted()
		}
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		if p.i >= len(p.s) {
			return nil, p.fail("the array never ends")
		}
		switch p.s[p.i] {
		case p.delim:
			p.i++
		case '}':
			p.i++
			return out, nil
		default:
			return nil, p.fail(fmt.Sprintf("expected %q or }", p.delim))
		}
	}
}

func (p *arrayParser) quoted() (any, error) {
	p.i++
	var b strings.Builder
	for p.i < len(p.s) {
		ch := p.s[p.i]
		switch {
		case ch == '\\' && p.i+1 < len(p.s):
			b.WriteByte(p.s[p.i+1])
			p.i += 2
		case ch == '"':
			p.i++
			return b.String(), nil
		default:
			b.WriteByte(ch)
			p.i++
		}
	}
	return nil, p.fail("a quoted element never ends")
}

func (p *arrayParser) unquoted() (any, error) {
	var b strings.Builder
	escaped := false
	for p.i < len(p.s) {
		ch := p.s[p.i]
		if ch == p.delim || ch == '}' {
			break
		}
		if ch == '{' || ch == '"' {
			return nil, p.fail(fmt.Sprintf("unexpected %q", ch))
		}
		if ch == '\\' && p.i+1 < len(p.s) {
			b.WriteByte(p.s[p.i+1])
			p.i += 2
			escaped = true
			continue
		}
		b.WriteByte(ch)
		p.i++
	}
	text := strings.TrimSpace(b.String())
	if !escaped && strings.EqualFold(text, "NULL") {
		return nil, nil
	}
	if text == "" {
		return nil, p.fail("an empty element")
	}
	return text, nil
}
