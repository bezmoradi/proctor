package cassandra

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	gocql "github.com/apache/cassandra-gocql-driver/v2"
	"gopkg.in/inf.v0"
)

const (
	timestampFormat = "2006-01-02T15:04:05.000Z"
	dateFormat      = "2006-01-02"
)

type cell struct {
	v   any
	err error
}

func (c *cell) UnmarshalCQL(info gocql.TypeInfo, data []byte) error {
	c.v, c.err = decode(info, data)
	return nil
}

func decode(info gocql.TypeInfo, data []byte) (any, error) {
	if data == nil {
		return nil, nil
	}
	if vt, ok := info.(gocql.VectorType); ok {
		var elems []cell
		if err := vt.Unmarshal(data, &elems); err != nil {
			return nil, err
		}
		out := make([]any, len(elems))
		for i, e := range elems {
			if e.err != nil {
				return nil, e.err
			}
			out[i] = e.v
		}
		return out, nil
	}
	switch info.Type() {
	case gocql.TypeAscii, gocql.TypeText, gocql.TypeVarchar:
		if !utf8.Valid(data) {
			return nil, errors.New("holds text that isn't UTF-8")
		}
		return string(data), nil
	case gocql.TypeBoolean:
		var b bool
		err := gocql.Unmarshal(info, data, &b)
		return b, err
	case gocql.TypeTinyInt, gocql.TypeSmallInt, gocql.TypeInt, gocql.TypeBigInt, gocql.TypeCounter:
		var n int64
		if err := gocql.Unmarshal(info, data, &n); err != nil {
			return nil, err
		}
		return json.Number(strconv.FormatInt(n, 10)), nil
	case gocql.TypeVarint:
		n := new(big.Int)
		if err := gocql.Unmarshal(info, data, n); err != nil {
			return nil, err
		}
		return json.Number(n.String()), nil
	case gocql.TypeFloat:
		var f float32
		if err := gocql.Unmarshal(info, data, &f); err != nil {
			return nil, err
		}
		return floatValue(float64(f), 32), nil
	case gocql.TypeDouble:
		var f float64
		if err := gocql.Unmarshal(info, data, &f); err != nil {
			return nil, err
		}
		return floatValue(f, 64), nil
	case gocql.TypeDecimal:
		d := new(inf.Dec)
		if err := gocql.Unmarshal(info, data, d); err != nil {
			return nil, err
		}
		return json.Number(d.String()), nil
	case gocql.TypeUUID, gocql.TypeTimeUUID:
		var u gocql.UUID
		if err := gocql.Unmarshal(info, data, &u); err != nil {
			return nil, err
		}
		return u.String(), nil
	case gocql.TypeTimestamp:
		var t time.Time
		if err := gocql.Unmarshal(info, data, &t); err != nil {
			return nil, err
		}
		return t.UTC().Format(timestampFormat), nil
	case gocql.TypeDate:
		var t time.Time
		if err := gocql.Unmarshal(info, data, &t); err != nil {
			return nil, err
		}
		return t.UTC().Format(dateFormat), nil
	case gocql.TypeTime:
		var d time.Duration
		if err := gocql.Unmarshal(info, data, &d); err != nil {
			return nil, err
		}
		return timeOfDay(d), nil
	case gocql.TypeDuration:
		var d gocql.Duration
		if err := gocql.Unmarshal(info, data, &d); err != nil {
			return nil, err
		}
		return durationText(d), nil
	case gocql.TypeInet:
		var ip net.IP
		if err := gocql.Unmarshal(info, data, &ip); err != nil {
			return nil, err
		}
		return ip.String(), nil
	case gocql.TypeBlob:
		return base64.StdEncoding.EncodeToString(data), nil
	case gocql.TypeList, gocql.TypeSet:
		ct, ok := info.(gocql.CollectionType)
		if !ok {
			return nil, fmt.Errorf("type %s can't be read", info)
		}
		parts, err := split(data, -1)
		if err != nil {
			return nil, err
		}
		out := make([]any, len(parts))
		for i, p := range parts {
			if out[i], err = decode(ct.Elem, p); err != nil {
				return nil, err
			}
		}
		return out, nil
	case gocql.TypeMap:
		ct, ok := info.(gocql.CollectionType)
		if !ok {
			return nil, fmt.Errorf("type %s can't be read", info)
		}
		parts, err := splitPairs(data)
		if err != nil {
			return nil, err
		}
		out := make(map[string]any, len(parts)/2)
		for i := 0; i < len(parts); i += 2 {
			k, err := decode(ct.Key, parts[i])
			if err != nil {
				return nil, err
			}
			v, err := decode(ct.Elem, parts[i+1])
			if err != nil {
				return nil, err
			}
			key, err := keyText(k)
			if err != nil {
				return nil, err
			}
			out[key] = v
		}
		return out, nil
	case gocql.TypeTuple:
		tt, ok := info.(gocql.TupleTypeInfo)
		if !ok {
			return nil, fmt.Errorf("type %s can't be read", info)
		}
		parts, err := fields(data, len(tt.Elems))
		if err != nil {
			return nil, err
		}
		out := make([]any, len(tt.Elems))
		for i, e := range tt.Elems {
			if out[i], err = decode(e, parts[i]); err != nil {
				return nil, err
			}
		}
		return out, nil
	case gocql.TypeUDT:
		ut, ok := info.(gocql.UDTTypeInfo)
		if !ok {
			return nil, fmt.Errorf("type %s can't be read", info)
		}
		parts, err := fields(data, len(ut.Elements))
		if err != nil {
			return nil, err
		}
		out := make(map[string]any, len(ut.Elements))
		for i, f := range ut.Elements {
			if out[f.Name], err = decode(f.Type, parts[i]); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("type %s can't be read; select a column of another type, or cast it with CAST(... AS text)", info)
}

func floatValue(f float64, bits int) any {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	}
	return json.Number(strconv.FormatFloat(f, 'g', -1, bits))
}

func timeOfDay(d time.Duration) string {
	ns := int64(d)
	h, ns := ns/int64(time.Hour), ns%int64(time.Hour)
	m, ns := ns/int64(time.Minute), ns%int64(time.Minute)
	s, ns := ns/int64(time.Second), ns%int64(time.Second)
	out := fmt.Sprintf("%02d:%02d:%02d", h, m, s)
	if ns > 0 {
		out += strings.TrimRight(fmt.Sprintf(".%09d", ns), "0")
	}
	return out
}

func durationText(d gocql.Duration) string {
	neg := d.Months < 0 || d.Days < 0 || d.Nanoseconds < 0
	abs := func(n int64) int64 {
		if n < 0 {
			return -n
		}
		return n
	}
	var sb strings.Builder
	if neg {
		sb.WriteByte('-')
	}
	months, days, ns := abs(int64(d.Months)), abs(int64(d.Days)), abs(d.Nanoseconds)
	put := func(n int64, unit string) {
		if n > 0 {
			sb.WriteString(strconv.FormatInt(n, 10))
			sb.WriteString(unit)
		}
	}
	put(months/12, "y")
	put(months%12, "mo")
	put(days, "d")
	put(ns/int64(time.Hour), "h")
	ns %= int64(time.Hour)
	put(ns/int64(time.Minute), "m")
	ns %= int64(time.Minute)
	put(ns/int64(time.Second), "s")
	ns %= int64(time.Second)
	put(ns/int64(time.Millisecond), "ms")
	ns %= int64(time.Millisecond)
	put(ns/int64(time.Microsecond), "us")
	put(ns%int64(time.Microsecond), "ns")
	if sb.Len() == 0 || sb.String() == "-" {
		return "0s"
	}
	return sb.String()
}

func keyText(k any) (string, error) {
	switch t := k.(type) {
	case string:
		return t, nil
	case json.Number:
		return t.String(), nil
	case bool:
		return strconv.FormatBool(t), nil
	}
	b, err := json.Marshal(k)
	return string(b), err
}

var errShort = errors.New("the value ends before its encoding says")

func readLen(data []byte) (int, []byte, error) {
	if len(data) < 4 {
		return 0, nil, errShort
	}
	return int(int32(binary.BigEndian.Uint32(data))), data[4:], nil
}

func readItem(data []byte) ([]byte, []byte, error) {
	n, rest, err := readLen(data)
	if err != nil {
		return nil, nil, err
	}
	if n < 0 {
		return nil, rest, nil
	}
	if n > len(rest) {
		return nil, nil, errShort
	}
	return rest[:n:n], rest[n:], nil
}

func split(data []byte, per int) ([][]byte, error) {
	n, rest, err := readLen(data)
	if err != nil {
		return nil, err
	}
	if per < 0 {
		per = 1
	}
	if n < 0 || n > len(rest)/4/per {
		return nil, errShort
	}
	out := make([][]byte, 0, n*per)
	for i := 0; i < n*per; i++ {
		var item []byte
		if item, rest, err = readItem(rest); err != nil {
			return nil, err
		}
		if item == nil {
			return nil, errors.New("a collection holds a null element")
		}
		out = append(out, item)
	}
	return out, nil
}

func splitPairs(data []byte) ([][]byte, error) {
	return split(data, 2)
}

func fields(data []byte, count int) ([][]byte, error) {
	out := make([][]byte, count)
	for i := 0; i < count && len(data) > 0; i++ {
		var err error
		if out[i], data, err = readItem(data); err != nil {
			return nil, err
		}
	}
	return out, nil
}

type rowReader struct {
	names  []string
	spans  []int
	tuples []bool
	cells  []cell
	dest   []any
}

func newRowReader(cols []gocql.ColumnInfo) *rowReader {
	r := &rowReader{names: make([]string, len(cols)), spans: make([]int, len(cols)), tuples: make([]bool, len(cols))}
	total := 0
	for i, col := range cols {
		r.names[i] = col.Name
		r.spans[i] = 1
		if tt, ok := col.TypeInfo.(gocql.TupleTypeInfo); ok {
			r.spans[i], r.tuples[i] = len(tt.Elems), true
		}
		total += r.spans[i]
	}
	r.cells = make([]cell, total)
	r.dest = make([]any, total)
	for i := range r.cells {
		r.dest[i] = &r.cells[i]
	}
	return r
}

func (r *rowReader) row() (map[string]any, error) {
	defer func() {
		for i := range r.cells {
			r.cells[i] = cell{}
		}
	}()
	out := make(map[string]any, len(r.names))
	at := 0
	for i, name := range r.names {
		cells := r.cells[at : at+r.spans[i]]
		at += r.spans[i]
		for _, c := range cells {
			if c.err != nil {
				return nil, fmt.Errorf("column %s: %v", name, c.err)
			}
		}
		if !r.tuples[i] {
			out[name] = cells[0].v
			continue
		}
		elems := make([]any, len(cells))
		null := true
		for j, c := range cells {
			elems[j] = c.v
			if c.v != nil {
				null = false
			}
		}
		if null {
			out[name] = nil
		} else {
			out[name] = elems
		}
	}
	return out, nil
}
