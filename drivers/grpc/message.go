package grpc

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/bezmoradi/proctor/protocol/refs"
)

var jsonPosRE = regexp.MustCompile(`\(line [0-9]+:[0-9]+\): `)

var codeByName = func() map[string]codes.Code {
	m := map[string]codes.Code{}
	for c := codes.OK; c <= codes.Unauthenticated; c++ {
		m[codeName(c)] = c
	}
	return m
}()

var codeNames = map[codes.Code]string{
	codes.OK:                 "OK",
	codes.Canceled:           "CANCELLED",
	codes.Unknown:            "UNKNOWN",
	codes.InvalidArgument:    "INVALID_ARGUMENT",
	codes.DeadlineExceeded:   "DEADLINE_EXCEEDED",
	codes.NotFound:           "NOT_FOUND",
	codes.AlreadyExists:      "ALREADY_EXISTS",
	codes.PermissionDenied:   "PERMISSION_DENIED",
	codes.ResourceExhausted:  "RESOURCE_EXHAUSTED",
	codes.FailedPrecondition: "FAILED_PRECONDITION",
	codes.Aborted:            "ABORTED",
	codes.OutOfRange:         "OUT_OF_RANGE",
	codes.Unimplemented:      "UNIMPLEMENTED",
	codes.Internal:           "INTERNAL",
	codes.Unavailable:        "UNAVAILABLE",
	codes.DataLoss:           "DATA_LOSS",
	codes.Unauthenticated:    "UNAUTHENTICATED",
}

func codeName(c codes.Code) string {
	if n, ok := codeNames[c]; ok {
		return n
	}
	return fmt.Sprintf("CODE_%d", uint32(c))
}

func toMessage(v any, desc protoreflect.MessageDescriptor, types *typeResolver) (*dynamicpb.Message, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	m := dynamicpb.NewMessage(desc)
	if err := (protojson.UnmarshalOptions{Resolver: types}).Unmarshal(b, m); err != nil {
		return nil, fmt.Errorf("%s", jsonPosRE.ReplaceAllString(strings.TrimPrefix(err.Error(), "proto: "), ""))
	}
	return m, nil
}

func fromMessage(m proto.Message, types *typeResolver) (any, int, error) {
	b, err := (protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true, Resolver: types}).Marshal(m)
	if err != nil {
		return nil, 0, err
	}
	var out any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return nil, 0, err
	}
	return out, len(b), nil
}

func detailOf(a *anypb.Any, types *typeResolver) any {
	b, err := (protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true, Resolver: types}).Marshal(a)
	if err == nil {
		var out any
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.UseNumber()
		if dec.Decode(&out) == nil {
			return out
		}
	}
	return map[string]any{"@type": a.GetTypeUrl(), "value_base64": base64.StdEncoding.EncodeToString(a.GetValue())}
}

func placeholders(v any, desc protoreflect.MessageDescriptor) any {
	obj, ok := v.(map[string]any)
	if !ok {
		return v
	}
	if wellKnownJSON(desc) {
		return v
	}
	out := make(map[string]any, len(obj))
	for k, val := range obj {
		fd := fieldByJSONKey(desc, k)
		if fd == nil {
			out[k] = val
			continue
		}
		out[k] = fieldPlaceholder(val, fd)
	}
	return out
}

func fieldPlaceholder(val any, fd protoreflect.FieldDescriptor) any {
	switch {
	case fd.IsMap():
		if s, isText := val.(string); isText && refs.Has(s) {
			return map[string]any{}
		}
		m, isMap := val.(map[string]any)
		if !isMap {
			return val
		}
		out := make(map[string]any, len(m))
		for k, e := range m {
			if refs.Has(k) {
				k = keyPlaceholder(fd.MapKey())
			}
			out[k] = elementPlaceholder(e, fd.MapValue())
		}
		return out
	case fd.IsList():
		if s, isText := val.(string); isText && refs.Has(s) {
			return []any{}
		}
		l, isList := val.([]any)
		if !isList {
			return val
		}
		out := make([]any, len(l))
		for i, e := range l {
			out[i] = elementPlaceholder(e, fd)
		}
		return out
	}
	return elementPlaceholder(val, fd)
}

func elementPlaceholder(val any, fd protoreflect.FieldDescriptor) any {
	s, isText := val.(string)
	if isText && refs.Has(s) {
		return scalarPlaceholder(fd)
	}
	if fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind {
		return placeholders(val, fd.Message())
	}
	return val
}

func keyPlaceholder(fd protoreflect.FieldDescriptor) string {
	switch fd.Kind() {
	case protoreflect.StringKind:
		return "x"
	case protoreflect.BoolKind:
		return "false"
	}
	return "0"
}

func scalarPlaceholder(fd protoreflect.FieldDescriptor) any {
	switch fd.Kind() {
	case protoreflect.StringKind:
		return "x"
	case protoreflect.BytesKind:
		return ""
	case protoreflect.BoolKind:
		return false
	case protoreflect.EnumKind:
		if fd.Enum().FullName() == "google.protobuf.NullValue" {
			return nil
		}
		return 0
	case protoreflect.MessageKind, protoreflect.GroupKind:
		return messagePlaceholder(fd.Message())
	}
	return 0
}

func messagePlaceholder(md protoreflect.MessageDescriptor) any {
	switch md.FullName() {
	case "google.protobuf.Timestamp":
		return "1970-01-01T00:00:00Z"
	case "google.protobuf.Duration":
		return "0s"
	case "google.protobuf.FieldMask":
		return ""
	case "google.protobuf.Value":
		return nil
	case "google.protobuf.ListValue":
		return []any{}
	case "google.protobuf.StringValue":
		return "x"
	case "google.protobuf.BytesValue":
		return ""
	case "google.protobuf.BoolValue":
		return false
	case "google.protobuf.Int32Value", "google.protobuf.Int64Value", "google.protobuf.UInt32Value", "google.protobuf.UInt64Value", "google.protobuf.FloatValue", "google.protobuf.DoubleValue":
		return 0
	}
	return map[string]any{}
}

func wellKnownJSON(md protoreflect.MessageDescriptor) bool {
	return strings.HasPrefix(string(md.FullName()), "google.protobuf.")
}

func fieldByJSONKey(md protoreflect.MessageDescriptor, key string) protoreflect.FieldDescriptor {
	fields := md.Fields()
	if fd := fields.ByJSONName(key); fd != nil {
		return fd
	}
	if fd := fields.ByTextName(key); fd != nil {
		return fd
	}
	return nil
}
