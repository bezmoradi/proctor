package grpc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	grpclib "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"

	"github.com/bezmoradi/proctor/protocol"
)

const redacted = "[redacted]"

type callArgs struct {
	Service      string            `json:"service"`
	Method       string            `json:"method"`
	Message      map[string]any    `json:"message"`
	Messages     []map[string]any  `json:"messages"`
	Metadata     map[string]string `json:"metadata"`
	MaxResponses int               `json:"max_responses"`
	Timing       bool              `json:"timing"`
}

type outcome struct {
	header    metadata.MD
	trailer   metadata.MD
	err       error
	local     *protocol.Error
	response  any
	responses []any
	overflow  string
	streaming bool
}

func statusOf(err error) *status.Status {
	st, _ := status.FromError(err)
	return st
}

func (d *Driver) Call(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	if d.conn == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the grpc driver has no connection")
	}
	if p.Op != OpCall {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "the grpc driver has no operation %q", p.Op)
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultTimeout)
		defer cancel()
	}
	var a callArgs
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: the arguments can't be read: %v", ArgRule, err)
	}
	sd := d.schema.services[a.Service]
	if sd == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: service %s isn't defined by the protos the policy names; name a service they define", DeclareRule, a.Service)
	}
	md := sd.Methods().ByName(protoreflect.Name(a.Method))
	if md == nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: service %s has no method %s; name a method it has", DeclareRule, a.Service, a.Method)
	}
	full := "/" + a.Service + "/" + a.Method
	var sent []*dynamicpb.Message
	if md.IsStreamingClient() {
		for i, m := range a.Messages {
			msg, err := toMessage(m, md.Input(), d.schema.types)
			if err != nil {
				return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: messages[%d] isn't a %s as protojson reads it once its values are filled in: %v; nothing was sent; insert values of the types the .proto file defines", ArgRule, i, md.Input().FullName(), err)
			}
			sent = append(sent, msg)
		}
	} else {
		in := a.Message
		if in == nil {
			in = map[string]any{}
		}
		msg, err := toMessage(in, md.Input(), d.schema.types)
		if err != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: message isn't a %s as protojson reads it once its values are filled in: %v; nothing was sent; insert values of the types the .proto file defines", ArgRule, md.Input().FullName(), err)
		}
		sent = append(sent, msg)
	}
	for i, m := range sent {
		if n := proto.Size(m); n > MaxSend {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: %s is %d bytes, over the %d bytes the driver sends in one message; nothing was sent; send a smaller message", ArgRule, sentName(md, i), n, MaxSend)
		}
	}
	out, err := d.outgoing(a.Metadata, p.Credential)
	if err != nil {
		return protocol.CallResult{}, err
	}
	limit := a.MaxResponses
	if limit <= 0 {
		limit = MaxResponses
	}
	callCtx := metadata.NewOutgoingContext(ctx, out)
	start := time.Now()
	var o outcome
	if !md.IsStreamingClient() && !md.IsStreamingServer() {
		o = d.unary(callCtx, full, sent[0], md)
	} else {
		o = d.stream(callCtx, full, sent, md, limit)
	}
	took := time.Since(start)
	if res, failed := d.transportFailure(ctx, full, o.err, o.header, o.trailer); failed {
		return protocol.CallResult{}, res
	}
	st := statusOf(o.err)
	if st.Code() == codes.ResourceExhausted && strings.HasPrefix(st.Message(), "grpc: received message larger than max") && len(o.header) > 0 {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseResponseTooLarge, "%s -> a response message is larger than %d bytes, the most the driver reads", full, MaxMessage)
	}
	if o.local != nil {
		o.local.Message = full + " -> " + o.local.Message
		return protocol.CallResult{}, o.local
	}
	fact := map[string]any{
		"code":        codeName(st.Code()),
		"code_number": int64(st.Code()),
		"message":     st.Message(),
		"details":     d.details(st),
		"headers":     metadataFact(o.header),
		"trailers":    metadataFact(o.trailer),
	}
	if o.streaming {
		fact["responses"] = nonNilList(o.responses)
		fact["count"] = len(o.responses)
		fact["overflow"] = o.overflow != ""
		if o.overflow != "" {
			fact["overflow_reason"] = o.overflow
			fact["code"], fact["code_number"] = codeName(codes.Canceled), int64(codes.Canceled)
			fact["message"] = "the driver cancelled the call: " + o.overflow
		}
	} else if o.response != nil {
		fact["response"] = o.response
	}
	if a.Timing {
		fact["duration_ms"] = took.Milliseconds()
	}
	return protocol.CallResult{
		Fact: fact,
		Evidence: protocol.Evidence{
			Summary:         summary(full, fact),
			RequestExcerpt:  d.requestExcerpt(full, out, sent),
			ResponseExcerpt: d.responseExcerpt(fact),
			DurationMS:      took.Milliseconds(),
		},
	}, nil
}

func sentName(md protoreflect.MethodDescriptor, i int) string {
	if md.IsStreamingClient() {
		return fmt.Sprintf("messages[%d]", i)
	}
	return "message"
}

func nonNilList(l []any) []any {
	if l == nil {
		return []any{}
	}
	return l
}

func (d *Driver) outgoing(step map[string]string, cred *protocol.Credential) (metadata.MD, error) {
	md := d.bindingMetadata()
	for key, value := range step {
		if rule, why := metadataKeyProblem(key); rule != "" {
			return nil, protocol.Errorf(protocol.CauseInvalidRequest, "%s: metadata key %q can't be set by a specification: %s; nothing was sent", rule, key, why)
		}
		if why := metadataValueProblem(key, value); why != "" {
			return nil, protocol.Errorf(protocol.CauseInvalidRequest, "%s: %s once its values are filled in; nothing was sent", ArgRule, why)
		}
		md.Set(key, binValue(key, value))
	}
	if cred != nil {
		var auth string
		switch cred.Scheme {
		case protocol.SchemeBearer:
			auth = "Bearer " + cred.Value
		case protocol.SchemeHeader:
			auth = cred.Value
		default:
			return nil, protocol.Errorf(protocol.CauseInvalidRequest, "identity %q: unknown credential scheme %q", cred.Identity, cred.Scheme)
		}
		switch {
		case cred.Value == "":
			return nil, protocol.Errorf(protocol.CauseInvalidRequest, "identity %q: the credential is empty", cred.Identity)
		case hasControl(cred.Value) || metadataValueProblem("authorization", auth) != "":
			return nil, protocol.Errorf(protocol.CauseInvalidRequest, "identity %q: the credential holds a character gRPC metadata can't carry (only printable ASCII)", cred.Identity)
		}
		md.Set("authorization", auth)
	}
	return md, nil
}

func (d *Driver) unary(ctx context.Context, full string, req *dynamicpb.Message, md protoreflect.MethodDescriptor) outcome {
	var o outcome
	resp := dynamicpb.NewMessage(md.Output())
	o.err = d.conn.Invoke(ctx, full, req, resp, grpclib.Header(&o.header), grpclib.Trailer(&o.trailer))
	if o.err != nil {
		return o
	}
	o.response, o.local = d.answer(resp)
	return o
}

func (d *Driver) answer(m *dynamicpb.Message) (any, *protocol.Error) {
	v, size, err := fromMessage(m, d.schema.types)
	switch {
	case err != nil:
		return nil, protocol.Errorf(protocol.CauseUnreadableResponse, "the response can't be written as JSON: %v", err)
	case size > MaxFact:
		return nil, protocol.Errorf(protocol.CauseResponseTooLarge, "the response is %d bytes as JSON, more than %d, the most a fact holds", size, MaxFact)
	}
	return v, nil
}

func (d *Driver) stream(ctx context.Context, full string, sent []*dynamicpb.Message, md protoreflect.MethodDescriptor, limit int) outcome {
	o := outcome{streaming: md.IsStreamingServer()}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	desc := &grpclib.StreamDesc{StreamName: string(md.Name()), ServerStreams: md.IsStreamingServer(), ClientStreams: md.IsStreamingClient()}
	cs, err := d.conn.NewStream(ctx, desc, full)
	if err != nil {
		o.err = err
		return o
	}
	sendErr := make(chan error, 1)
	go func() {
		for _, m := range sent {
			if err := cs.SendMsg(m); err != nil {
				sendErr <- err
				return
			}
		}
		sendErr <- cs.CloseSend()
	}()
	total := 0
	for {
		resp := dynamicpb.NewMessage(md.Output())
		err := cs.RecvMsg(resp)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			o.err = err
			break
		}
		if !o.streaming {
			o.response, o.local = d.answer(resp)
			continue
		}
		v, size, err := fromMessage(resp, d.schema.types)
		if err != nil {
			o.local = protocol.Errorf(protocol.CauseUnreadableResponse, "response %d can't be written as JSON: %v", len(o.responses), err)
			break
		}
		if total+size > MaxFact {
			o.overflow = fmt.Sprintf("the responses came to more than %d bytes as JSON, the most a fact holds; the driver kept the first %d", MaxFact, len(o.responses))
			break
		}
		total += size
		o.responses = append(o.responses, v)
		if len(o.responses) < limit {
			continue
		}
		err = cs.RecvMsg(dynamicpb.NewMessage(md.Output()))
		switch {
		case errors.Is(err, io.EOF):
		case err != nil:
			o.err = err
		default:
			o.overflow = fmt.Sprintf("the stream sent more than %s (%d) responses; the driver kept the first %d", maxResponsesArg, limit, limit)
		}
		break
	}
	o.header, _ = cs.Header()
	if o.overflow == "" {
		o.trailer = cs.Trailer()
	}
	cancel()
	select {
	case <-sendErr:
	case <-time.After(time.Second):
	}
	return o
}

func (d *Driver) transportFailure(ctx context.Context, full string, err error, header, trailer metadata.MD) (error, bool) {
	if err == nil {
		return nil, false
	}
	st := statusOf(err)
	if ctx.Err() != nil && (st.Code() == codes.DeadlineExceeded || st.Code() == codes.Canceled) {
		return protocol.Errorf(protocol.CauseTimeout, "%s: no answer before the step's deadline: %s%s", full, st.Message(), tlsHint(st.Message())), true
	}
	if st.Code() == codes.Unavailable && len(header) == 0 && len(trailer) == 0 && d.conn.GetState() != connectivity.Ready {
		return protocol.Errorf(protocol.CauseUnreachable, "%s: %s can't be reached: %s%s", full, d.target, st.Message(), tlsHint(st.Message())), true
	}
	return nil, false
}

func (d *Driver) details(st *status.Status) []any {
	out := []any{}
	for _, a := range st.Proto().GetDetails() {
		out = append(out, detailOf(a, d.schema.types))
	}
	return out
}

const detailsKey = "grpc-status-details-bin"

func metadataFact(md metadata.MD) map[string]any {
	out := map[string]any{}
	for _, key := range sortedKeys(md) {
		if key == detailsKey {
			continue
		}
		vals := make([]any, 0, len(md[key]))
		for _, v := range md[key] {
			if strings.HasSuffix(key, binSuffix) {
				v = base64.StdEncoding.EncodeToString([]byte(v))
			}
			vals = append(vals, v)
		}
		out[key] = vals
	}
	return out
}

func summary(full string, fact map[string]any) string {
	s := fmt.Sprintf("%s -> %s", strings.TrimPrefix(full, "/"), fact["code"])
	if msg, _ := fact["message"].(string); msg != "" {
		s += ": " + cut(msg, 200)
	}
	if n, ok := fact["count"].(int); ok {
		s += fmt.Sprintf(" (%d responses)", n)
	}
	return s
}

func (d *Driver) requestExcerpt(full string, md metadata.MD, sent []*dynamicpb.Message) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s %s\n", full, d.target)
	for _, key := range sortedKeys(md) {
		for _, v := range md[key] {
			switch {
			case d.hiddenKey(key):
				v = hidden
			case strings.HasSuffix(key, binSuffix):
				v = base64.StdEncoding.EncodeToString([]byte(v))
			}
			fmt.Fprintf(&sb, "%s: %s\n", key, v)
		}
	}
	for _, m := range sent {
		b, err := (protojson.MarshalOptions{UseProtoNames: true, Resolver: d.schema.types}).Marshal(m)
		if err != nil {
			continue
		}
		var v any
		if json.Unmarshal(b, &v) != nil {
			continue
		}
		sb.WriteString("\n")
		sb.WriteString(excerpt(compact(redactSecrets(v, false))))
	}
	return sb.String()
}

func (d *Driver) responseExcerpt(fact map[string]any) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s", fact["code"])
	if msg, _ := fact["message"].(string); msg != "" {
		fmt.Fprintf(&sb, " %s", msg)
	}
	sb.WriteString("\n")
	for _, part := range []string{"headers", "trailers"} {
		m, _ := fact[part].(map[string]any)
		for _, key := range sortedKeys(m) {
			vals, _ := m[key].([]any)
			for _, v := range vals {
				if d.hiddenKey(key) {
					v = hidden
				}
				fmt.Fprintf(&sb, "%s: %v\n", key, v)
			}
		}
	}
	for _, key := range []string{"response", "responses", "details"} {
		if v, ok := fact[key]; ok {
			if l, isList := v.([]any); isList && len(l) == 0 {
				continue
			}
			fmt.Fprintf(&sb, "\n%s: %s", key, excerpt(compact(redactSecrets(v, false))))
		}
	}
	return sb.String()
}

func compact(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

func excerpt(s string) string {
	c := cut(s, ExcerptBytes)
	if len(c) < len(s) {
		c += fmt.Sprintf("\n[%d more bytes]", len(s)-len(c))
	}
	return c
}

func cut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

func redactSecrets(v any, secret bool) any {
	switch x := v.(type) {
	case string:
		if secret {
			return redacted
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = redactSecrets(e, secret || secretName(k))
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = redactSecrets(e, secret)
		}
		return out
	}
	return v
}

var describingWords = map[string]bool{"type": true, "kind": true, "name": true, "label": true, "count": true, "url": true, "uri": true, "said": true}

func secretName(name string) bool {
	if name == "" || strings.IndexFunc(name, notNameRune) >= 0 {
		return false
	}
	if words := nameWords(name); len(words) > 1 && describingWords[words[len(words)-1]] {
		return false
	}
	lower := strings.ToLower(name)
	for _, w := range []string{"password", "secret", "token", "api_key"} {
		if strings.Contains(lower, w) {
			return true
		}
	}
	return false
}

func notNameRune(c rune) bool {
	return !(c == '_' || c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z')
}

func nameWords(name string) []string {
	var words []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			words = append(words, strings.ToLower(b.String()))
			b.Reset()
		}
	}
	prev := rune(0)
	for _, c := range name {
		switch {
		case c == '_' || c == '-':
			flush()
		case c >= 'A' && c <= 'Z' && prev >= 'a' && prev <= 'z':
			flush()
			b.WriteRune(c)
		default:
			b.WriteRune(c)
		}
		prev = c
	}
	flush()
	return words
}
