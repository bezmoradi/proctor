package simgrpc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	_ "google.golang.org/genproto/googleapis/rpc/errdetails"
	spb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	_ "google.golang.org/grpc/encoding/gzip"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const (
	SimName       = "proctor-sim-grpc"
	ControlRoot   = "__proctor"
	ControlPrefix = "/" + ControlRoot + "/"
	RoutesPath    = ControlPrefix + "routes"
	ReceivedPath  = ControlPrefix + "received"
	FaultsPath    = ControlPrefix + "faults"
	ResetPath     = ControlPrefix + "reset"
	SimTrailer    = "x-proctor-sim"
	MaxRecv       = 16 << 20
	maxControlIn  = 1 << 20
)

type Server struct {
	routes  *Routes
	journal *Journal
	faults  *Faults
	logger  *log.Logger
	version string
	grpc    *grpc.Server
	health  *health.Server
}

func New(routes *Routes, version string, logger *log.Logger) *Server {
	s := &Server{routes: routes, journal: &Journal{}, faults: &Faults{}, logger: logger, version: version}
	s.grpc = grpc.NewServer(grpc.UnknownServiceHandler(s.handle), grpc.ForceServerCodec(rawCodec{}), grpc.MaxRecvMsgSize(MaxRecv))
	s.health = health.NewServer()
	s.health.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	for _, svc := range routes.Services {
		s.health.SetServingStatus(svc, healthpb.HealthCheckResponse_SERVING)
	}
	healthpb.RegisterHealthServer(s.grpc, s.health)
	return s
}

func (s *Server) Stop() {
	s.health.Shutdown()
}

func (s *Server) logf(format string, args ...any) {
	if s.logger != nil {
		s.logger.Printf(format, args...)
	}
}

type rawMessage []byte

type rawCodec struct{}

func (rawCodec) Name() string { return "proto" }

func (rawCodec) Marshal(v any) ([]byte, error) {
	switch m := v.(type) {
	case *rawMessage:
		return *m, nil
	case proto.Message:
		return proto.Marshal(m)
	}
	return nil, fmt.Errorf("can't encode %T", v)
}

func (rawCodec) Unmarshal(data []byte, v any) error {
	switch m := v.(type) {
	case *rawMessage:
		*m = append((*m)[:0], data...)
		return nil
	case proto.Message:
		return proto.Unmarshal(data, m)
	}
	return fmt.Errorf("can't decode into %T", v)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.ProtoMajor == 2 && strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
		s.grpc.ServeHTTP(w, r)
		return
	}
	if r.URL.Path == "/"+ControlRoot || strings.HasPrefix(r.URL.Path, ControlPrefix) {
		s.control(w, r)
		return
	}
	msg := fmt.Sprintf("%s answers gRPC calls, HTTP/2 POST requests with Content-Type application/grpc, and its control API under %s", SimName, ControlPrefix)
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
		msg = fmt.Sprintf("%s answers gRPC over HTTP/2 only, and this request came over HTTP/%d.%d", SimName, r.ProtoMajor, r.ProtoMinor)
	}
	writeJSON(w, http.StatusNotFound, controlError{Error: msg, Code: "not_grpc"})
}

func (s *Server) handle(_ any, stream grpc.ServerStream) error {
	full, _ := grpc.MethodFromServerStream(stream)
	name := strings.TrimPrefix(full, "/")
	ctx := stream.Context()
	md, _ := metadata.FromIncomingContext(ctx)
	if name == IdentityName {
		return s.identity(stream, md)
	}
	secure := false
	if p, ok := peer.FromContext(ctx); ok && p.AuthInfo != nil {
		secure = true
	}
	desc := s.routes.Methods[name]
	e := s.routes.entry(name, md, secure)
	in := &incoming{method: name, meta: md}
	if desc != nil && !desc.IsStreamingClient() {
		var raw rawMessage
		err := stream.RecvMsg(&raw)
		switch {
		case errors.Is(err, io.EOF):
			e.MessageInvalid = "the client sent no message"
		case err != nil:
			s.logf("%s -> no answer: reading the request failed: %v", name, err)
			return err
		default:
			e.MessageBytes = int64(len(raw))
			s.decode(e, in, desc.Input(), raw)
		}
	}
	route := s.routes.match(in)
	label := "(unmatched)"
	if route != nil {
		e.Route, label = route.ID, route.ID
	}
	fault := s.faults.take(name)
	s.journal.add(e)
	line := fmt.Sprintf("%s -> %s", name, label)
	delay := time.Duration(0)
	if route != nil {
		delay = route.delay
	}
	if fault != nil && fault.Spec.DelayMS > 0 {
		delay = time.Duration(fault.Spec.DelayMS) * time.Millisecond
	}
	if delay > 0 {
		t := time.NewTimer(delay)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			s.journal.answered(e, "", 0, fault != nil)
			s.logf("%s (%s, no answer: the client went away, its deadline passed, or the sim is stopping)", line, faultNote(fault))
			return status.FromContextError(ctx.Err()).Err()
		}
	}
	switch {
	case fault != nil && fault.Spec.Code != "":
		s.journal.answered(e, fault.Spec.Code, 0, true)
		s.logf("%s %s (%s)", line, fault.Spec.Code, fault.describe())
		stream.SetTrailer(metadata.Pairs(SimTrailer, "fault"))
		return status.Error(CodeNames[fault.Spec.Code], fault.Spec.Message)
	case route == nil:
		why := ""
		if desc == nil {
			why = "; the method isn't defined in the route file's protos"
		}
		s.journal.answered(e, "UNIMPLEMENTED", 0, fault != nil)
		s.logf("%s UNIMPLEMENTED%s", line, faultSuffix(fault))
		stream.SetTrailer(metadata.Pairs(SimTrailer, "unmatched"))
		return status.Errorf(codes.Unimplemented, "%s: no route matches %s%s", SimName, name, why)
	}
	sent := 0
	replies := route.replies
	if route.reply != nil {
		replies = []proto.Message{route.reply}
	}
	for _, m := range replies {
		if err := stream.SendMsg(m); err != nil {
			s.journal.answered(e, "", sent, fault != nil)
			s.logf("%s (sent %d of %d messages, then the client went away: %v)", line, sent, len(replies), err)
			return err
		}
		sent++
	}
	if route.status != nil {
		code := CodeName(route.status.Code)
		s.journal.answered(e, code, sent, fault != nil)
		s.logf("%s %s%s", line, code, sentNote(route, sent, faultSuffix(fault)))
		return status.FromProto(&spb.Status{Code: int32(route.status.Code), Message: route.status.Message, Details: route.status.Details}).Err()
	}
	s.journal.answered(e, "OK", sent, fault != nil)
	s.logf("%s OK%s", line, sentNote(route, sent, faultSuffix(fault)))
	return nil
}

func sentNote(r *Route, sent int, suffix string) string {
	if !r.stream {
		return suffix
	}
	return fmt.Sprintf(" after %d messages%s", sent, suffix)
}

func (s *Server) decode(e *Entry, in *incoming, md protoreflect.MessageDescriptor, raw []byte) {
	msg := dynamicpb.NewMessage(md)
	if err := (proto.UnmarshalOptions{Resolver: s.routes.types}).Unmarshal(raw, msg); err != nil {
		e.MessageInvalid = fmt.Sprintf("the message doesn't decode as %s: %v", md.FullName(), cleanProtoErr(err))
		return
	}
	e.UnknownFields = hasUnknown(msg)
	matched, err := s.routes.render(msg)
	if err != nil {
		e.MessageInvalid = fmt.Sprintf("the message doesn't render as JSON: %v", cleanProtoErr(err))
		return
	}
	kept, _ := s.routes.render(msg)
	in.message, in.decoded = matched, true
	s.routes.keepMessage(e, kept)
}

func faultNote(f *Fault) string {
	if f == nil {
		return "delay"
	}
	return f.describe()
}

func faultSuffix(f *Fault) string {
	if f == nil {
		return ""
	}
	return " (" + f.describe() + ")"
}

func (s *Server) identity(stream grpc.ServerStream, md metadata.MD) error {
	var raw rawMessage
	_ = stream.RecvMsg(&raw)
	b, err := json.Marshal(s.routesInfo(forwardedMD(md)))
	if err != nil {
		return status.Error(codes.Internal, err.Error())
	}
	return stream.SendMsg(wrapperspb.String(string(b)))
}

var forwardHeaders = []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Via"}

func forwardedMD(md metadata.MD) bool {
	for _, h := range forwardHeaders {
		if len(md.Get(h)) > 0 {
			return true
		}
	}
	return false
}

func forwarded(r *http.Request) bool {
	for _, h := range forwardHeaders {
		if r.Header.Get(h) != "" {
			return true
		}
	}
	return false
}

type controlError struct {
	Error string     `json:"error"`
	Code  string     `json:"code,omitempty"`
	Fault *FaultInfo `json:"fault,omitempty"`
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func notAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeJSON(w, http.StatusMethodNotAllowed, controlError{Error: "method not allowed; use " + allow, Code: "method_not_allowed"})
}

func (s *Server) control(w http.ResponseWriter, r *http.Request) {
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	p := r.URL.Path
	switch {
	case p == RoutesPath:
		if !read {
			notAllowed(w, "GET, HEAD")
			return
		}
		writeJSON(w, http.StatusOK, s.routesInfo(forwarded(r)))
	case p == ReceivedPath:
		if !read {
			notAllowed(w, "GET, HEAD")
			return
		}
		s.received(w, r)
	case p == FaultsPath:
		switch {
		case read:
			writeJSON(w, http.StatusOK, map[string]any{"faults": s.faults.list()})
		case r.Method == http.MethodPost:
			s.addFault(w, r)
		default:
			notAllowed(w, "GET, HEAD, POST")
		}
	case strings.HasPrefix(p, FaultsPath+"/") && !strings.Contains(strings.TrimPrefix(p, FaultsPath+"/"), "/"):
		if r.Method != http.MethodDelete {
			notAllowed(w, "DELETE")
			return
		}
		id := strings.TrimPrefix(p, FaultsPath+"/")
		if !s.faults.remove(id) {
			writeJSON(w, http.StatusNotFound, controlError{Error: fmt.Sprintf("no active fault %q", id), Code: "unknown_fault"})
			return
		}
		s.logf("fault %s deleted", id)
		w.WriteHeader(http.StatusNoContent)
	case p == ResetPath:
		if r.Method != http.MethodPost {
			notAllowed(w, "POST")
			return
		}
		s.journal.reset()
		s.faults.reset()
		s.logf("reset: the call log and the faults were cleared (seq continues after %d)", s.journal.last())
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusNotFound, controlError{Error: fmt.Sprintf("%s has no control endpoint %s; it has %s, %s, %s and %s", SimName, p, RoutesPath, ReceivedPath, FaultsPath, ResetPath), Code: "unknown_endpoint"})
	}
}

type routeInfo struct {
	ID      string `json:"id"`
	Service string `json:"service"`
	Method  string `json:"method"`
}

func (s *Server) routesInfo(fwd bool) map[string]any {
	list := make([]routeInfo, 0, len(s.routes.List))
	for _, r := range s.routes.List {
		list = append(list, routeInfo{ID: r.ID, Service: r.Service, Method: r.Method})
	}
	return map[string]any{"sim": SimName, "version": s.version, "sha256": s.routes.SHA256, "files": s.routes.Files, "routes": list, "methods": s.routes.MethodNames(), "forwarded": fwd}
}

func (s *Server) unknownMethod(name string) string {
	return fmt.Sprintf("method %q isn't defined in the route file's protos; name it as package.Service/Method, one of %s", name, strings.Join(s.routes.MethodNames(), ", "))
}

func (s *Server) received(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var rq ReceivedQuery
	if v := q.Get("after"); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("after %q must be a whole number", v), Code: "bad_request"})
			return
		}
		rq.After = n
	}
	rq.Method = q.Get("method")
	desc, known := s.routes.Methods[rq.Method]
	if rq.Method != "" && !known {
		writeJSON(w, http.StatusBadRequest, controlError{Error: s.unknownMethod(rq.Method), Code: "unknown_method"})
		return
	}
	if raw, has := q["message"]; has {
		if rq.Method == "" {
			writeJSON(w, http.StatusBadRequest, controlError{Error: "message needs method, whose request type it is read as", Code: "bad_request"})
			return
		}
		v, err := decodeJSON([]byte(raw[0]))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, controlError{Error: "message is not JSON: " + err.Error(), Code: "bad_message"})
			return
		}
		c, err := s.routes.canonicalSubset(desc.Input(), v)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("message isn't a part of %s: %v", desc.Input().FullName(), err), Code: "bad_message"})
			return
		}
		rq.Message, rq.HasMsg = c, true
	}
	a, err := s.journal.query(rq)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, controlError{Error: err.Error(), Code: "internal"})
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) addFault(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(io.LimitReader(r.Body, maxControlIn+1))
	if err != nil || len(b) > maxControlIn {
		writeJSON(w, http.StatusBadRequest, controlError{Error: "the fault must be a JSON object of at most 1 MiB", Code: "bad_request"})
		return
	}
	var spec FaultSpec
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spec); err != nil {
		writeJSON(w, http.StatusBadRequest, controlError{Error: "the fault is not valid: " + err.Error(), Code: "bad_request"})
		return
	}
	if dec.More() {
		writeJSON(w, http.StatusBadRequest, controlError{Error: "trailing data after the fault", Code: "bad_request"})
		return
	}
	if err := spec.check(); err != nil {
		writeJSON(w, http.StatusBadRequest, controlError{Error: err.Error(), Code: "bad_request"})
		return
	}
	if _, known := s.routes.Methods[spec.Method]; spec.Method != AllMethods && !known {
		writeJSON(w, http.StatusNotFound, controlError{Error: s.unknownMethod(spec.Method), Code: "unknown_method"})
		return
	}
	f, conflict := s.faults.add(spec)
	if conflict != nil {
		info := conflict.info()
		writeJSON(w, http.StatusConflict, controlError{Error: fmt.Sprintf("a fault on %s would overlap the active fault %s on %s, which expires at %s; a method takes one fault at a time, and * overlaps every method", spec.Method, conflict.ID, conflict.Spec.Method, info.ExpiresAt), Code: "conflict", Fault: &info})
		return
	}
	info := f.info()
	s.logf("fault %s set on %s (%s, until %s)", f.ID, spec.Method, f.describe(), info.ExpiresAt)
	writeJSON(w, http.StatusCreated, map[string]any{"id": f.ID, "method": spec.Method, "expires_at": info.ExpiresAt, "last_seq": s.journal.last()})
}
