package fake

import (
	"encoding/json"
	"slices"
	"sort"

	"github.com/bezmoradi/proctor/protocol/fakerec"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	ModeHTTP   = "http"
	ModeWS     = "ws"
	ModeGRPC   = "grpc"
	ModeOIDC   = "oidc"
	ModeMail   = "mail"
	ModeSES    = "ses"
	ModeMCP    = "mcp"
	ModeCustom = "custom"
	ModeSpy    = "spy"

	OpReceived = "received"
	OpFail     = "fail"
	OpRespond  = "respond"
	OpScript   = "script"
	OpLogin    = "login"
	OpSeed     = "seed"
)

var Modes = []string{ModeHTTP, ModeWS, ModeGRPC, ModeOIDC, ModeMail, ModeSES, ModeMCP, ModeCustom, ModeSpy}

var (
	str          = map[string]any{"type": "string"}
	boolSchema   = map[string]any{"type": "boolean"}
	count        = map[string]any{"type": "integer", "minimum": 0}
	intSchema    = map[string]any{"type": "integer"}
	stringList   = map[string]any{"type": "array", "items": str}
	stringLists  = map[string]any{"type": "object", "additionalProperties": stringList}
	nullableText = map[string]any{"type": []string{"string", "null"}}
	afterSchema  = map[string]any{"type": []string{"integer", "string"}, "minimum": 0}
)

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

type argsSchema struct {
	properties map[string]any
	compiled   *schema.Schema
}

func argsOf(properties map[string]any, required ...string) argsSchema {
	return argsSchema{properties: properties, compiled: schema.Compile(obj(properties, required...))}
}

type modeSpec struct {
	sim      bool
	settings bool
	tls      bool
	ops      []string
	kinds    []string
	fields   map[string]any
	noun     string
	target   string
}

var wsMessageSchema = obj(map[string]any{
	"type":           map[string]any{"type": "string", "enum": []string{"text", "binary"}},
	"bytes":          count,
	"text":           str,
	"json":           true,
	"text_truncated": boolSchema,
	"json_truncated": boolSchema,
}, "type", "bytes")

var attachmentSchema = obj(map[string]any{
	"filename":       str,
	"content_type":   str,
	"bytes":          count,
	"text":           str,
	"text_truncated": boolSchema,
}, "filename", "content_type", "bytes")

var modes = map[string]modeSpec{
	ModeHTTP: {sim: true, settings: true, tls: true, ops: []string{OpReceived, OpFail, OpRespond}, kinds: []string{"request"}, noun: "request", target: routesTarget, fields: map[string]any{
		"route": str, "method": str, "host": str, "path": str, "tls": boolSchema, "query": stringLists, "headers": stringLists,
		"body": true, "body_text": str, "body_truncated": boolSchema, "body_invalid": str, "body_bytes": count, "body_sha256": map[string]any{"type": "object"}, "status": count, "fault": boolSchema, "fault_id": str, "refused": str, unbuiltField: str,
	}},
	ModeWS: {sim: true, settings: true, tls: true, ops: []string{OpReceived, OpScript}, kinds: []string{"session"}, noun: "session", target: routesTarget, fields: map[string]any{
		"route": str, "path": str, "tls": boolSchema, "query": stringLists, "headers": stringLists, "status": count, "upgraded": boolSchema,
		"subprotocol": str, "script": str, "open": boolSchema, "messages": map[string]any{"type": "array", "items": wsMessageSchema},
		"messages_truncated": boolSchema, "text_frames": count, "binary_frames": count, "binary_bytes": count, "min_binary_bytes": count,
		"max_binary_bytes": count, "matched": map[string]any{"type": "array", "items": count},
		"closed_by": map[string]any{"type": "string", "enum": []string{"", "client", "server", "dropped"}}, "close_code": count, "close_reason": str,
	}},
	ModeGRPC: {sim: true, settings: true, tls: true, ops: []string{OpReceived, OpFail}, kinds: []string{"call"}, noun: "call", target: methodsTarget, fields: map[string]any{
		"route": str, "method": str, "tls": boolSchema, "metadata": stringLists, "message": true, "message_text": str, "message_truncated": boolSchema,
		"message_invalid": str, "message_bytes": count, "unknown_fields": boolSchema, "code": str, "sent": count, "fault": boolSchema, "fault_id": str,
	}},
	ModeOIDC: {sim: true, settings: true, tls: true, ops: []string{OpReceived, OpLogin}, kinds: []string{"request"}, noun: "request", target: clientsTarget, fields: map[string]any{
		"endpoint": str, "method": str, "host": str, "path": str, "tls": boolSchema, "query": stringLists, "headers": stringLists, "form": stringLists,
		"body_text": str, "body_bytes": count, "body_truncated": boolSchema, "client": str, "user": str, "status": count, "error": str, "login": str,
	}},
	ModeMail: {sim: true, settings: true, ops: []string{OpReceived, OpFail, OpSeed}, kinds: []string{"email", "refusal", "imap"}, noun: "entry", target: smtpTarget, fields: map[string]any{
		"session": count, "auth_user": str, "tls": boolSchema, "envelope_from": str, "envelope_to": stringList, "from": stringList, "to": stringList,
		"cc": stringList, "reply_to": stringList, "subject": str, "message_id": str, "date": str, "text": true, "html": nullableText,
		"attachments": map[string]any{"type": "array", "items": attachmentSchema}, "headers": stringLists, "size": count, "text_truncated": boolSchema,
		"html_truncated": boolSchema, "delivered": stringList, "stage": map[string]any{"type": "string", "enum": []string{"connect", "auth", "mail", "rcpt", "data"}}, "code": intSchema,
		"fault": boolSchema, "fault_id": str, "user": str, "tag": str, "command": str, "args": str, "mailbox": str, "status": true,
	}},
	ModeSES: {sim: true, ops: []string{OpReceived}, kinds: []string{"email"}, noun: "email", target: sentTarget, fields: map[string]any{
		"message_id": str, "from": str, "to": stringList, "cc": stringList, "bcc": stringList, "reply_to": stringList, "subject": str, "text": str, "html": str,
	}},
	ModeMCP: {sim: true, settings: true, ops: []string{OpReceived, OpScript}, kinds: []string{"message", "session"}, noun: "entry", target: serversTarget, fields: map[string]any{
		"server": str, "session": str, "transport": map[string]any{"type": "string", "enum": []string{"http", "stdio"}},
		"type": map[string]any{"type": "string", "enum": []string{"request", "notification", "response", "invalid"}}, "id": map[string]any{"type": []string{"string", "integer"}},
		"method": str, "params": true, "result": true, "error": true, "reply_to_method": str, "rule": intSchema, "unmatched": boolSchema, "script": str,
		"refused": str, "text": str, "text_truncated": boolSchema, "status": count, "cancelled": boolSchema,
		"headers": stringLists, "client_info": true, "protocol_version": str, "capabilities": true, "open": boolSchema,
		"closed_by": map[string]any{"type": "string", "enum": []string{"", "client", "server", "dropped"}}, "get_streams": count,
	}},
	ModeCustom: {ops: []string{OpReceived}, kinds: []string{"message"}, noun: "message", target: messagesTarget, fields: map[string]any{
		"to": str, "from": str, "headers": map[string]any{"type": "object", "additionalProperties": stringList}, "body": true, "body_base64": str, "meta": map[string]any{"type": "object"},
	}},
	ModeSpy: {ops: []string{OpReceived}, kinds: []string{"exec"}, noun: "run", target: execsTarget, fields: map[string]any{
		"pid": intSchema, "program": str, "dir": str, "argv": stringList, "env_names": stringList, "secret_count": count, "secret_hits": stringList,
		"secret_places": map[string]any{"type": "array", "items": obj(map[string]any{"name": str, "place": str}, "name", "place")},
	}},
}

const (
	routesTarget   = "routes"
	methodsTarget  = "methods"
	clientsTarget  = "clients"
	smtpTarget     = "smtp"
	imapTarget     = "imap"
	sentTarget     = "sent"
	messagesTarget = "messages"
	execsTarget    = "execs"
)

func (m modeSpec) has(op string) bool {
	return slices.Contains(m.ops, op)
}

func (m modeSpec) field(name string) bool {
	if _, ok := m.fields[name]; ok {
		return true
	}
	return slices.Contains(fakerec.CommonFields, name)
}

func (m modeSpec) fieldNames() []string {
	out := append([]string(nil), fakerec.CommonFields...)
	for k := range m.fields {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func entrySchema() map[string]any {
	props := map[string]any{
		fakerec.FieldSeq:   map[string]any{"type": "integer", "minimum": 1},
		fakerec.FieldTrunc: boolSchema,
		fakerec.FieldAt:    str,
		fakerec.FieldKind:  str,
	}
	for _, name := range Modes {
		for k, v := range modes[name].fields {
			if old, has := props[k]; has && !same(old, v) {
				props[k] = true
				continue
			}
			props[k] = v
		}
	}
	return map[string]any{"type": "object", "properties": props, "required": []string{fakerec.FieldSeq, fakerec.FieldTrunc}, "additionalProperties": true}
}

func same(a, b any) bool {
	ja, errA := json.Marshal(a)
	jb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ja) == string(jb)
}

var ReceivedArgsSchema = argsOf(map[string]any{
	"after":         afterSchema,
	"where":         map[string]any{"type": "object"},
	"text_contains": str,
	"file":          str,
})

var ReceivedFactSchema = obj(map[string]any{
	fakerec.FieldCount:     count,
	fakerec.FieldEntries:   map[string]any{"type": "array", "items": entrySchema()},
	fakerec.FieldUnmatched: count,
	fakerec.FieldLastSeq:   count,
	fakerec.FieldPartial:   count,
	fakerec.FieldOverflow:  boolSchema,
	fakerec.FieldReason:    str,
}, fakerec.FieldCount, fakerec.FieldEntries, fakerec.FieldUnmatched, fakerec.FieldLastSeq, fakerec.FieldPartial, fakerec.FieldOverflow)

var ControlFactSchema = obj(map[string]any{
	"id":         str,
	"target":     str,
	"active":     boolSchema,
	"expires_at": str,
	"last_seq":   count,
}, "id", "target", "active", "expires_at", "last_seq")

var simFileSchema = obj(map[string]any{
	"path":   map[string]any{"type": "string", "minLength": 1},
	"sha256": map[string]any{"type": "string", "pattern": "^[0-9a-f]{64}$"},
	"files":  map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string", "pattern": "^[0-9a-f]{64}$"}},
}, "path", "sha256")

var PolicySchema = obj(map[string]any{
	"mode":   map[string]any{"type": "string", "enum": Modes},
	"file":   map[string]any{"type": "string", "minLength": 1},
	"redact": stringList,
}, "mode")

var ConnectionSchema = map[string]any{
	"type": []string{"object", "null"},
	"properties": map[string]any{
		"endpoint":   map[string]any{"type": "string", "pattern": `^https?://`},
		"ca_bundle":  str,
		"sim_file":   simFileSchema,
		"file":       str,
		"folder":     str,
		"repository": obj(map[string]any{"root": str}, "root"),
	},
	"additionalProperties": false,
}
