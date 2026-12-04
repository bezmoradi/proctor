package cassandra

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"strconv"
	"strings"
	"time"

	gocql "github.com/apache/cassandra-gocql-driver/v2"
	"gopkg.in/inf.v0"
)

func bindArgs(cols []gocql.ColumnInfo, args []any) ([]any, error) {
	if len(cols) != len(args) {
		return nil, fmt.Errorf("%s", markerProblem(len(cols), len(args)))
	}
	out := make([]any, len(args))
	for i, a := range args {
		v, err := bindValue(cols[i].TypeInfo, a, true)
		if err != nil {
			return nil, fmt.Errorf("args[%d], for the ? that stands for %s (%s): %v", i, markerName(cols[i]), cqlType(cols[i].TypeInfo), err)
		}
		out[i] = v
	}
	return out, nil
}

var cqlNames = map[gocql.Type]string{
	gocql.TypeAscii: "ascii", gocql.TypeBigInt: "bigint", gocql.TypeBlob: "blob", gocql.TypeBoolean: "boolean",
	gocql.TypeCounter: "counter", gocql.TypeDate: "date", gocql.TypeDecimal: "decimal", gocql.TypeDouble: "double",
	gocql.TypeDuration: "duration", gocql.TypeFloat: "float", gocql.TypeInet: "inet", gocql.TypeInt: "int",
	gocql.TypeSmallInt: "smallint", gocql.TypeText: "text", gocql.TypeTime: "time", gocql.TypeTimestamp: "timestamp",
	gocql.TypeTimeUUID: "timeuuid", gocql.TypeTinyInt: "tinyint", gocql.TypeUUID: "uuid", gocql.TypeVarchar: "varchar",
	gocql.TypeVarint: "varint",
}

func cqlType(info gocql.TypeInfo) string {
	switch t := info.(type) {
	case nil:
		return "unknown type"
	case gocql.VectorType:
		return fmt.Sprintf("vector<%s, %d>", cqlType(t.SubType), t.Dimensions)
	case gocql.CollectionType:
		switch t.Type() {
		case gocql.TypeMap:
			return fmt.Sprintf("map<%s, %s>", cqlType(t.Key), cqlType(t.Elem))
		case gocql.TypeSet:
			return fmt.Sprintf("set<%s>", cqlType(t.Elem))
		}
		return fmt.Sprintf("list<%s>", cqlType(t.Elem))
	case gocql.TupleTypeInfo:
		elems := make([]string, len(t.Elems))
		for i, e := range t.Elems {
			elems[i] = cqlType(e)
		}
		return "tuple<" + strings.Join(elems, ", ") + ">"
	case gocql.UDTTypeInfo:
		return t.Name
	}
	if name, ok := cqlNames[info.Type()]; ok {
		return name
	}
	return "custom type"
}

func markerName(c gocql.ColumnInfo) string {
	if c.Name == "" {
		return "a value"
	}
	return c.Name
}

func numberText(v any) (string, bool) {
	switch t := v.(type) {
	case json.Number:
		return t.String(), true
	case string:
		return strings.TrimSpace(t), true
	}
	return "", false
}

func bindValue(info gocql.TypeInfo, v any, top bool) (any, error) {
	if v == nil {
		if !top {
			return nil, fmt.Errorf("a list can't hold null")
		}
		return nil, nil
	}
	if _, ok := info.(gocql.VectorType); ok {
		return nil, fmt.Errorf("a vector can't be bound; compare it in the expectations instead")
	}
	switch info.Type() {
	case gocql.TypeAscii, gocql.TypeText, gocql.TypeVarchar:
		if s, ok := v.(string); ok {
			return s, nil
		}
		return nil, fmt.Errorf("give text")
	case gocql.TypeBoolean:
		switch t := v.(type) {
		case bool:
			return t, nil
		case string:
			if b, err := strconv.ParseBool(t); err == nil && (t == "true" || t == "false") {
				return b, nil
			}
		}
		return nil, fmt.Errorf("give true or false")
	case gocql.TypeTinyInt, gocql.TypeSmallInt, gocql.TypeInt, gocql.TypeBigInt, gocql.TypeCounter:
		s, ok := numberText(v)
		if !ok {
			return nil, fmt.Errorf("give a whole number")
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("give a whole number that fits the column, not %q", s)
		}
		return n, nil
	case gocql.TypeVarint:
		s, ok := numberText(v)
		n, good := new(big.Int).SetString(s, 10)
		if !ok || !good {
			return nil, fmt.Errorf("give a whole number")
		}
		return n, nil
	case gocql.TypeFloat, gocql.TypeDouble:
		s, ok := numberText(v)
		if !ok {
			return nil, fmt.Errorf("give a number")
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return nil, fmt.Errorf("give a number, not %q", s)
		}
		if info.Type() == gocql.TypeFloat {
			return float32(f), nil
		}
		return f, nil
	case gocql.TypeDecimal:
		s, ok := numberText(v)
		d, good := new(inf.Dec).SetString(s)
		if !ok || !good {
			return nil, fmt.Errorf("give a number")
		}
		return d, nil
	case gocql.TypeUUID, gocql.TypeTimeUUID:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("give a UUID as text")
		}
		u, err := gocql.ParseUUID(s)
		if err != nil {
			return nil, fmt.Errorf("give a UUID such as 123e4567-e89b-12d3-a456-426614174000, not %q", s)
		}
		return u, nil
	case gocql.TypeTimestamp:
		switch t := v.(type) {
		case json.Number:
			n, err := strconv.ParseInt(t.String(), 10, 64)
			if err != nil {
				return nil, fmt.Errorf("give milliseconds since 1970 as a whole number, or an RFC 3339 time")
			}
			return time.UnixMilli(n).UTC(), nil
		case string:
			at, err := time.Parse(time.RFC3339Nano, t)
			if err != nil {
				return nil, fmt.Errorf("give an RFC 3339 time such as 2026-01-02T15:04:05.000Z, not %q", t)
			}
			return at, nil
		}
		return nil, fmt.Errorf("give an RFC 3339 time or milliseconds since 1970")
	case gocql.TypeDate:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("give a date such as 2026-01-02")
		}
		at, err := time.Parse(dateFormat, s)
		if err != nil {
			return nil, fmt.Errorf("give a date such as 2026-01-02, not %q", s)
		}
		return at, nil
	case gocql.TypeTime:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("give a time of day such as 15:04:05.123")
		}
		d, err := parseTimeOfDay(s)
		if err != nil {
			return nil, fmt.Errorf("give a time of day such as 15:04:05.123, not %q", s)
		}
		return d, nil
	case gocql.TypeInet:
		s, ok := v.(string)
		ip := net.ParseIP(s)
		if !ok || ip == nil {
			return nil, fmt.Errorf("give an IP address")
		}
		return ip, nil
	case gocql.TypeBlob:
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("give the bytes in standard base64")
		}
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("give the bytes in standard base64")
		}
		return b, nil
	case gocql.TypeList, gocql.TypeSet:
		ct, ok := info.(gocql.CollectionType)
		list, isList := v.([]any)
		if !ok || !isList || !top {
			return nil, fmt.Errorf("give a list")
		}
		out := make([]any, len(list))
		for i, e := range list {
			x, err := bindValue(ct.Elem, e, false)
			if err != nil {
				return nil, fmt.Errorf("[%d]: %v", i, err)
			}
			out[i] = x
		}
		return out, nil
	}
	return nil, fmt.Errorf("a ? of this type can't be bound; compare the column in the expectations instead")
}

func parseTimeOfDay(s string) (time.Duration, error) {
	main, frac, hasFrac := strings.Cut(s, ".")
	parts := strings.Split(main, ":")
	if len(parts) != 3 || hasFrac && (len(frac) == 0 || len(frac) > 9) {
		return 0, fmt.Errorf("bad time")
	}
	limits := []int64{23, 59, 59}
	units := []time.Duration{time.Hour, time.Minute, time.Second}
	var d time.Duration
	for i, p := range parts {
		n, err := strconv.ParseInt(p, 10, 64)
		if err != nil || len(p) != 2 || n < 0 || n > limits[i] {
			return 0, fmt.Errorf("bad time")
		}
		d += time.Duration(n) * units[i]
	}
	if hasFrac {
		n, err := strconv.ParseInt(frac+strings.Repeat("0", 9-len(frac)), 10, 64)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("bad time")
		}
		d += time.Duration(n)
	}
	return d, nil
}
