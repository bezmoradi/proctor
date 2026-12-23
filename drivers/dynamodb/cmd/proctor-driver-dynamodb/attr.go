package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"regexp"
	"slices"
	"sort"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/bezmoradi/proctor/protocol/refs"
)

const (
	tagStringSet = "$ss"
	tagNumberSet = "$ns"
	tagBinarySet = "$bs"
)

var (
	jsonNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)
	setTags    = map[string]bool{tagStringSet: true, tagNumberSet: true, tagBinarySet: true}
)

type attrError struct {
	at  string
	msg string
}

func (e *attrError) Error() string {
	return e.at + ": " + e.msg
}

func attrErr(at, format string, args ...any) error {
	return &attrError{at: at, msg: fmt.Sprintf(format, args...)}
}

type converter struct {
	deferRefs bool
}

var (
	toCall     = converter{}
	toValidate = converter{deferRefs: true}
)

func toAttr(v any, at string) (types.AttributeValue, error) {
	return toCall.attr(v, at)
}

func toAttrMap(m map[string]any, at string) (map[string]types.AttributeValue, error) {
	return toCall.attrMap(m, at)
}

func (c converter) attr(v any, at string) (types.AttributeValue, error) {
	switch t := v.(type) {
	case nil:
		return &types.AttributeValueMemberNULL{Value: true}, nil
	case bool:
		return &types.AttributeValueMemberBOOL{Value: t}, nil
	case string:
		return &types.AttributeValueMemberS{Value: t}, nil
	case json.Number:
		if !jsonNumber.MatchString(t.String()) {
			return nil, attrErr(at, "%q isn't a JSON number", t.String())
		}
		return &types.AttributeValueMemberN{Value: t.String()}, nil
	case map[string]any:
		if tag, isSet := setTag(t); isSet {
			if len(t) != 1 {
				return nil, attrErr(at, "a set is written as an object with the single key %s, but this one has the keys %s", tag, joinKeys(t))
			}
			return c.set(tag, t[tag], tagPath(at, tag))
		}
		m, err := c.attrMap(t, at)
		if err != nil {
			return nil, err
		}
		return &types.AttributeValueMemberM{Value: m}, nil
	case []any:
		l := make([]types.AttributeValue, len(t))
		for i, e := range t {
			av, err := c.attr(e, fmt.Sprintf("%s[%d]", at, i))
			if err != nil {
				return nil, err
			}
			l[i] = av
		}
		return &types.AttributeValueMemberL{Value: l}, nil
	}
	return nil, attrErr(at, "unsupported value of type %T", v)
}

func (c converter) attrMap(m map[string]any, at string) (map[string]types.AttributeValue, error) {
	out := make(map[string]types.AttributeValue, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		av, err := c.attr(m[k], at+"."+k)
		if err != nil {
			return nil, err
		}
		out[k] = av
	}
	return out, nil
}

func setTag(m map[string]any) (string, bool) {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if setTags[k] {
			return k, true
		}
	}
	return "", false
}

func tagPath(at, tag string) string {
	return at + "['" + tag + "']"
}

func joinKeys(m map[string]any) string {
	b, err := json.Marshal(append([]string{}, slices.Sorted(maps.Keys(m))...))
	if err != nil {
		return ""
	}
	return string(b)
}

func (c converter) set(tag string, v any, at string) (types.AttributeValue, error) {
	list, isList := v.([]any)
	if !isList {
		return nil, attrErr(at, "a set is a list of its elements, not %s", describe(v))
	}
	if len(list) == 0 {
		return nil, attrErr(at, "a set needs at least one element; DynamoDB has no empty set, so leave the attribute out instead")
	}
	deferred := func(e any) bool {
		s, isText := e.(string)
		return c.deferRefs && isText && refs.Has(s)
	}
	switch tag {
	case tagStringSet:
		out := make([]string, 0, len(list))
		seen := map[string]bool{}
		for i, e := range list {
			s, isText := e.(string)
			if !isText {
				return nil, attrErr(fmt.Sprintf("%s[%d]", at, i), "a string set holds only text, not %s", describe(e))
			}
			if seen[s] {
				return nil, attrErr(fmt.Sprintf("%s[%d]", at, i), "%q is in the set twice; a set holds each element once", s)
			}
			seen[s] = true
			out = append(out, s)
		}
		return &types.AttributeValueMemberSS{Value: out}, nil
	case tagNumberSet:
		out := make([]string, 0, len(list))
		var seen []*big.Rat
		for i, e := range list {
			if deferred(e) {
				continue
			}
			n, isNumber := e.(json.Number)
			if !isNumber || !jsonNumber.MatchString(n.String()) {
				return nil, attrErr(fmt.Sprintf("%s[%d]", at, i), "a number set holds only JSON numbers, not %s", describe(e))
			}
			r, ok := new(big.Rat).SetString(n.String())
			if !ok {
				return nil, attrErr(fmt.Sprintf("%s[%d]", at, i), "%s isn't a number DynamoDB can store; give at most 38 significant digits, between 1E-130 and 1E+126", n)
			}
			for _, o := range seen {
				if o.Cmp(r) == 0 {
					return nil, attrErr(fmt.Sprintf("%s[%d]", at, i), "%s is in the set twice (DynamoDB compares numbers by value, so 1 and 1.0 are the same); a set holds each element once", n)
				}
			}
			seen = append(seen, r)
			out = append(out, n.String())
		}
		return &types.AttributeValueMemberNS{Value: out}, nil
	default:
		out := make([][]byte, 0, len(list))
		for i, e := range list {
			if deferred(e) {
				continue
			}
			s, isText := e.(string)
			if !isText {
				return nil, attrErr(fmt.Sprintf("%s[%d]", at, i), "a binary set holds base64 text, not %s", describe(e))
			}
			b, err := base64.StdEncoding.DecodeString(s)
			if err != nil {
				return nil, attrErr(fmt.Sprintf("%s[%d]", at, i), "%q isn't standard base64 with padding", s)
			}
			for _, o := range out {
				if bytes.Equal(o, b) {
					return nil, attrErr(fmt.Sprintf("%s[%d]", at, i), "%q is in the set twice; a set holds each element once", s)
				}
			}
			out = append(out, b)
		}
		return &types.AttributeValueMemberBS{Value: out}, nil
	}
}

func describe(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "a boolean"
	case string:
		return "text"
	case json.Number:
		return "a number"
	case map[string]any:
		return "an object"
	case []any:
		return "a list"
	}
	return fmt.Sprintf("%T", v)
}

func fromAttr(av types.AttributeValue, at string) (any, error) {
	switch t := av.(type) {
	case *types.AttributeValueMemberS:
		return t.Value, nil
	case *types.AttributeValueMemberN:
		return number(t.Value, at)
	case *types.AttributeValueMemberBOOL:
		return t.Value, nil
	case *types.AttributeValueMemberNULL:
		return nil, nil
	case *types.AttributeValueMemberB:
		return base64.StdEncoding.EncodeToString(t.Value), nil
	case *types.AttributeValueMemberM:
		for _, k := range slices.Sorted(maps.Keys(t.Value)) {
			if setTags[k] {
				return nil, fmt.Errorf("%s: the driver can't read a map with the key %s, since it would read the same as a set", at, k)
			}
		}
		return fromAttrMap(t.Value, at)
	case *types.AttributeValueMemberL:
		out := make([]any, len(t.Value))
		for i, e := range t.Value {
			v, err := fromAttr(e, fmt.Sprintf("%s[%d]", at, i))
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	case *types.AttributeValueMemberSS:
		s := append([]string(nil), t.Value...)
		sort.Strings(s)
		out := make([]any, len(s))
		for i, e := range s {
			out[i] = e
		}
		return map[string]any{tagStringSet: out}, nil
	case *types.AttributeValueMemberNS:
		type num struct {
			text json.Number
			r    *big.Rat
		}
		ns := make([]num, len(t.Value))
		for i, s := range t.Value {
			n, err := number(s, fmt.Sprintf("%s[%d]", tagPath(at, tagNumberSet), i))
			if err != nil {
				return nil, err
			}
			r, ok := new(big.Rat).SetString(s)
			if !ok {
				return nil, fmt.Errorf("%s[%d]: the number %q can't be read", tagPath(at, tagNumberSet), i, s)
			}
			ns[i] = num{n, r}
		}
		sort.SliceStable(ns, func(i, j int) bool { return ns[i].r.Cmp(ns[j].r) < 0 })
		out := make([]any, len(ns))
		for i, n := range ns {
			out[i] = n.text
		}
		return map[string]any{tagNumberSet: out}, nil
	case *types.AttributeValueMemberBS:
		bs := append([][]byte(nil), t.Value...)
		sort.Slice(bs, func(i, j int) bool { return bytes.Compare(bs[i], bs[j]) < 0 })
		out := make([]any, len(bs))
		for i, b := range bs {
			out[i] = base64.StdEncoding.EncodeToString(b)
		}
		return map[string]any{tagBinarySet: out}, nil
	}
	return nil, fmt.Errorf("%s: unsupported attribute value %T", at, av)
}

func fromAttrMap(m map[string]types.AttributeValue, at string) (map[string]any, error) {
	out := make(map[string]any, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		v, err := fromAttr(m[k], at+"."+k)
		if err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}

func number(s, at string) (json.Number, error) {
	if !jsonNumber.MatchString(s) {
		return "", fmt.Errorf("%s: the number %q can't be written as JSON", at, s)
	}
	return json.Number(s), nil
}
