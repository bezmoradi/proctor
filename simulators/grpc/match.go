package simgrpc

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

type incoming struct {
	method  string
	meta    metadata.MD
	message any
	decoded bool
}

func (rs *Routes) match(in *incoming) *Route {
	for _, r := range rs.List {
		if r.matches(in) {
			return r
		}
	}
	return nil
}

func (r *Route) matches(in *incoming) bool {
	if in.method != r.Full {
		return false
	}
	for _, m := range r.metadata {
		if !m.any(metaValues(in.meta, m.name)) {
			return false
		}
	}
	if r.hasMessage && (!in.decoded || !subset(r.message, in.message)) {
		return false
	}
	return true
}

func metaValues(md metadata.MD, name string) []string {
	values := md.Get(name)
	if !strings.HasSuffix(name, "-bin") {
		return values
	}
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = base64.StdEncoding.EncodeToString([]byte(v))
	}
	return out
}

func (v valueMatch) any(values []string) bool {
	for _, s := range values {
		if v.re != nil && v.re.MatchString(s) || v.re == nil && s == v.exact {
			return true
		}
	}
	return false
}

func (rs *Routes) render(m proto.Message) (any, error) {
	b, err := (protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true, Resolver: rs.types}).Marshal(m)
	if err != nil {
		return nil, err
	}
	return decodeJSON(b)
}

func (rs *Routes) canonicalSubset(md protoreflect.MessageDescriptor, v any) (any, error) {
	want, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("a message is a mapping of its fields")
	}
	b, err := json.Marshal(want)
	if err != nil {
		return nil, err
	}
	msg := dynamicpb.NewMessage(md)
	if err := (protojson.UnmarshalOptions{Resolver: rs.types}).Unmarshal(b, msg); err != nil {
		return nil, cleanProtoErr(err)
	}
	full, err := rs.render(msg)
	if err != nil {
		return nil, err
	}
	got, _ := full.(map[string]any)
	return project(md, want, got), nil
}

func project(md protoreflect.MessageDescriptor, want, got map[string]any) map[string]any {
	out := map[string]any{}
	for k, wv := range want {
		fd := md.Fields().ByJSONName(k)
		if fd == nil {
			fd = md.Fields().ByName(protoreflect.Name(k))
		}
		if fd == nil {
			continue
		}
		name := string(fd.Name())
		gv := got[name]
		wm, wantObject := wv.(map[string]any)
		gm, gotObject := gv.(map[string]any)
		switch {
		case !wantObject || !gotObject:
			out[name] = gv
		case fd.IsMap():
			out[name] = projectMap(fd, wm, gm)
		case fd.Message() != nil && !fd.IsList() && !wellKnown(fd.Message()):
			out[name] = project(fd.Message(), wm, gm)
		default:
			out[name] = gv
		}
	}
	return out
}

func projectMap(fd protoreflect.FieldDescriptor, want, got map[string]any) any {
	out := map[string]any{}
	val := fd.MapValue()
	for k, wv := range want {
		gv, ok := got[k]
		if !ok {
			return got
		}
		wm, wantObject := wv.(map[string]any)
		gm, gotObject := gv.(map[string]any)
		if wantObject && gotObject && val.Message() != nil && !wellKnown(val.Message()) {
			out[k] = project(val.Message(), wm, gm)
			continue
		}
		out[k] = gv
	}
	return out
}

func wellKnown(md protoreflect.MessageDescriptor) bool {
	return md.FullName().Parent() == "google.protobuf"
}

func hasUnknown(m protoreflect.Message) bool {
	if len(m.GetUnknown()) > 0 {
		return true
	}
	found := false
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		switch {
		case fd.IsMap():
			if fd.MapValue().Message() != nil {
				v.Map().Range(func(_ protoreflect.MapKey, mv protoreflect.Value) bool {
					found = hasUnknown(mv.Message())
					return !found
				})
			}
		case fd.IsList():
			if fd.Message() != nil {
				l := v.List()
				for i := 0; i < l.Len() && !found; i++ {
					found = hasUnknown(l.Get(i).Message())
				}
			}
		case fd.Message() != nil:
			found = hasUnknown(v.Message())
		}
		return !found
	})
	return found
}

func subset(want, got any) bool {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return false
		}
		for k, wv := range w {
			gv, ok := g[k]
			if !ok || !subset(wv, gv) {
				return false
			}
		}
		return true
	default:
		return jsonEqual(want, got)
	}
}

func jsonEqual(a, b any) bool {
	switch x := a.(type) {
	case json.Number:
		y, ok := b.(json.Number)
		if !ok {
			return false
		}
		ra, okA := new(big.Rat).SetString(x.String())
		rb, okB := new(big.Rat).SetString(y.String())
		return okA && okB && ra.Cmp(rb) == 0
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, xv := range x {
			yv, ok := y[k]
			if !ok || !jsonEqual(xv, yv) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !jsonEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	default:
		return a == b
	}
}

func decodeJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("trailing data after the JSON value")
	}
	return v, nil
}

func redactPath(v any, path []string) any {
	switch x := v.(type) {
	case map[string]any:
		val, ok := x[path[0]]
		if !ok {
			return v
		}
		if len(path) == 1 {
			x[path[0]] = Redacted
		} else {
			x[path[0]] = redactPath(val, path[1:])
		}
	case []any:
		for i := range x {
			x[i] = redactPath(x[i], path)
		}
	}
	return v
}
