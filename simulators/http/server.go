package simhttp

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol/fakerec"
	"github.com/bezmoradi/proctor/protocol/onejson"
)

const (
	SimName       = "proctor-sim"
	Mode          = "http"
	ControlPrefix = "/" + ControlRoot + "/"
	RoutesPath    = ControlPrefix + "routes"
	ReceivedPath  = ControlPrefix + "received"
	FaultsPath    = ControlPrefix + "faults"
	ResetPath     = ControlPrefix + "reset"
	maxControlIn  = 1 << 20
)

type Server struct {
	Proxy   bool
	Tunnels map[string]*tls.Config
	routes  *Routes
	journal *Journal
	faults  *Faults
	memory  *Memory
	logger  *log.Logger
	version string
	arrival sync.Mutex
}

func New(routes *Routes, version string, logger *log.Logger) *Server {
	return &Server{routes: routes, journal: &Journal{}, faults: &Faults{}, memory: &Memory{}, logger: logger, version: version}
}

func (s *Server) logf(format string, args ...any) {
	if s.logger != nil {
		s.logger.Printf(format, args...)
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect && s.Proxy {
		if h, ok := s.routes.Intercepts(r.Host); ok && s.Tunnels[h.String()] != nil {
			s.tunnel(w, r, h, s.Tunnels[h.String()])
			return
		}
	}
	proxied := s.Proxy && r.URL.Host != ""
	if !proxied && (r.URL.Path == "/"+ControlRoot || strings.HasPrefix(r.URL.Path, ControlPrefix)) {
		s.control(w, r)
		return
	}
	s.serveApp(w, r, "")
}

func (s *Server) serveApp(w http.ResponseWriter, r *http.Request, tunnel string) {
	body := readBody(r.Body)
	escaped := r.URL.EscapedPath()
	in := &incoming{method: r.Method, segs: requestSegments(escaped), query: r.URL.Query(), header: r.Header, host: r.Host, name: HostName(r.Host), body: body.value, hasJSON: body.json}
	in.form, in.hasForm = readForm(r.Header.Get("Content-Type"), body)
	if s.routes.cors != nil && isPreflight(r) {
		s.answerPreflight(w, r, in, body)
		return
	}
	route, params, refused := s.routes.match(in, func(rt *Route) *refusal { return validateRequest(rt.validate, in, s.memory) })
	routeID, name := "", "(unmatched)"
	if route != nil {
		routeID, name = route.ID, route.ID
	}
	e := s.routes.entry(r, routeID, route, body)
	if refused != nil {
		e.refuse(refused)
	}
	fault, seq := s.arrive(e, routeID, refused == nil)
	target := escaped
	switch {
	case r.Method == http.MethodConnect:
		target, name = r.Host, "(no tunnel)"
	case tunnel != "":
		target = "https://" + r.Host + escaped
	}
	line := fmt.Sprintf("%s %s -> %s", r.Method, target, name)
	if isUpgrade(r) {
		line += " (upgrade to " + strings.Join(e.Headers["upgrade"], ", ") + " not served: the sim never switches protocols)"
	}
	if refused != nil {
		s.journal.answered(e, http.StatusBadRequest, nil)
		s.logf("%s 400 (refused: %s)", line, e.Refused)
		s.routes.base(w.Header(), r)
		w.Header().Set("X-Proctor-Sim", "refused")
		writeJSON(w, http.StatusBadRequest, refusalBody(route.validate, refused, seq))
		return
	}

	delay := time.Duration(0)
	if route != nil {
		delay = route.delay
	}
	if fault != nil && fault.Spec.DelayMS > 0 {
		delay = time.Duration(fault.Spec.DelayMS) * time.Millisecond
	}
	if fault != nil && fault.Answer != nil {
		delay = fault.Answer.delay
	}
	if delay > 0 {
		t := time.NewTimer(delay)
		select {
		case <-t.C:
		case <-r.Context().Done():
			t.Stop()
			s.journal.answered(e, 0, fault)
			s.logf("%s (%s, no answer: the client went away or the sim is stopping)", line, faultNote(fault))
			panic(http.ErrAbortHandler)
		}
	}
	switch {
	case fault != nil && fault.Spec.Reset:
		s.journal.answered(e, 0, fault)
		s.logf("%s (fault reset)", line)
		resetConn(w)
		return
	case fault != nil && fault.Spec.Status > 0:
		hdr := w.Header()
		s.routes.base(hdr, r)
		for k, v := range fault.Spec.Headers {
			hdr.Set(k, v)
		}
		var payload []byte
		switch {
		case fault.Spec.JSON != nil:
			payload = fault.Spec.JSON
			if hdr.Get("Content-Type") == "" {
				hdr.Set("Content-Type", "application/json")
			}
		case fault.Spec.Text != nil:
			payload = []byte(*fault.Spec.Text)
			if hdr.Get("Content-Type") == "" {
				hdr.Set("Content-Type", "text/plain; charset=utf-8")
			}
		}
		s.journal.answered(e, fault.Spec.Status, fault)
		s.logf("%s (fault %d)", line, fault.Spec.Status)
		w.WriteHeader(fault.Spec.Status)
		_, _ = w.Write(payload)
		return
	case fault != nil && fault.Answer != nil:
		s.routes.base(w.Header(), r)
		payload, served, err := fault.Answer.render(w.Header(), answerInput{params: params, query: in.query, body: in.body, hasJSON: in.hasJSON, seq: seq})
		if err != nil {
			s.unbuilt(w, e, line, fault.describe(), err, fault)
			return
		}
		s.memory.remember(served)
		s.journal.answered(e, fault.Answer.status, fault)
		note := fault.describe()
		if sn := fault.Answer.streamNote(); sn != "" {
			note += ", " + sn
		}
		s.logf("%s %d (%s)", line, fault.Answer.status, note)
		w.WriteHeader(fault.Answer.status)
		writeBody(w, r, fault.Answer, payload)
		return
	case r.Method == http.MethodConnect:
		status, note := http.StatusMethodNotAllowed, "not-a-proxy"
		msg := fmt.Sprintf("%s isn't a proxy: it opens no tunnel to %s; start it with --proxy to record CONNECT requests", SimName, r.Host)
		if s.Proxy {
			status, note = http.StatusForbidden, "proxy"
			msg = fmt.Sprintf("%s --proxy recorded CONNECT %s and opens no tunnel: the route file's intercept doesn't list it", SimName, r.Host)
		}
		s.journal.answered(e, status, fault)
		s.logf("%s %d%s", line, status, faultSuffix(fault))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Proctor-Sim", note)
		w.Header().Set("Connection", "close")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
		return
	case route == nil:
		s.journal.answered(e, http.StatusNotFound, fault)
		s.logf("%s 404%s", line, faultSuffix(fault))
		s.routes.base(w.Header(), r)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Proctor-Sim", "unmatched")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf("%s: no route matches %s %s", SimName, r.Method, escaped)})
		return
	}
	s.routes.base(w.Header(), r)
	payload, served, err := route.render(w.Header(), answerInput{params: params, query: in.query, body: in.body, hasJSON: in.hasJSON, seq: seq})
	if err != nil {
		s.unbuilt(w, e, line, "the route's own answer", err, fault)
		return
	}
	s.memory.remember(served)
	s.journal.answered(e, route.status, fault)
	suffix := faultSuffix(fault)
	if sn := route.streamNote(); sn != "" {
		suffix += " (" + sn + ")"
	}
	s.logf("%s %d%s", line, route.status, suffix)
	w.WriteHeader(route.status)
	writeBody(w, r, route, payload)
}

func (s *Server) unbuilt(w http.ResponseWriter, e *Entry, line, which string, why error, fault *Fault) {
	s.journal.unbuilt(e, which, why, fault)
	s.logf("%s 500 (%s)", line, e.Unbuilt)
	http.Error(w, SimName+": "+e.Unbuilt, http.StatusInternalServerError)
}

func (r *Route) streamNote() string {
	if r.ai == nil || r.ai.stream == nil {
		return ""
	}
	return r.ai.stream.describe()
}

func writeBody(w http.ResponseWriter, r *http.Request, rt *Route, payload []byte) {
	if rt.ai == nil || rt.ai.stream == nil {
		_, _ = w.Write(payload)
		return
	}
	st := rt.ai.stream
	rc := http.NewResponseController(w)
	send := func(b []byte) {
		if _, err := w.Write(b); err != nil {
			panic(http.ErrAbortHandler)
		}
		if err := rc.Flush(); err != nil {
			panic(http.ErrAbortHandler)
		}
	}
	stall := func() {
		if err := rc.Flush(); err != nil {
			panic(http.ErrAbortHandler)
		}
		t := time.NewTimer(st.stall)
		select {
		case <-t.C:
		case <-r.Context().Done():
			t.Stop()
			panic(http.ErrAbortHandler)
		}
	}
	var sizes *splitSizes
	if st.split > 0 {
		sizes = newSplitSizes(st.split)
	}
	events := streamEvents(payload)
	for i, ev := range events {
		if i == st.stopAfter && st.stall > 0 {
			stall()
		}
		if i > 0 && st.pause > 0 {
			t := time.NewTimer(st.pause)
			select {
			case <-t.C:
			case <-r.Context().Done():
				t.Stop()
				panic(http.ErrAbortHandler)
			}
		}
		if sizes == nil {
			send(ev)
			continue
		}
		for len(ev) > 0 {
			n := min(sizes.next(), len(ev))
			send(ev[:n])
			ev = ev[n:]
		}
	}
	if len(events) == st.stopAfter && st.stall > 0 {
		stall()
	}
	if st.drop {
		send(nil)
		panic(http.ErrAbortHandler)
	}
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

func resetConn(w http.ResponseWriter) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		panic(http.ErrAbortHandler)
	}
	conn, _, err := hj.Hijack()
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	raw := conn
	for {
		inner, ok := raw.(interface{ NetConn() net.Conn })
		if !ok {
			break
		}
		raw = inner.NetConn()
	}
	if tcp, ok := raw.(*net.TCPConn); ok {
		_ = tcp.SetLinger(0)
	}
	_ = raw.Close()
}

func (s *Server) arrive(e *Entry, routeID string, accepted bool) (*Fault, uint64) {
	s.arrival.Lock()
	defer s.arrival.Unlock()
	var fault *Fault
	if accepted {
		fault = s.faults.take(routeID)
	}
	return fault, s.journal.add(e)
}

func (s *Server) answerPreflight(w http.ResponseWriter, r *http.Request, in *incoming, body capture) {
	e := s.routes.entry(r, CORSRoute, nil, body)
	s.journal.add(e)
	hdr := w.Header()
	s.routes.base(hdr, r)
	status, why := s.routes.preflight(hdr, r, in.segs)
	s.journal.answered(e, status, nil)
	line := fmt.Sprintf("%s %s -> %s %d", r.Method, r.URL.EscapedPath(), CORSRoute, status)
	if why != nil {
		s.logf("%s: %s", line, why.unquoted)
		hdr.Set("Content-Type", "application/json")
		hdr.Set("X-Proctor-Sim", "cors")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf("%s: CORS preflight refused: %s", SimName, why.text)})
		return
	}
	s.logf("%s", line)
	w.WriteHeader(status)
}

func (r *Route) render(hdr http.Header, in answerInput) ([]byte, *servedAnswer, error) {
	for _, h := range r.header {
		hdr.Set(h[0], headerText(in.expand(h[1])))
	}
	switch {
	case r.hasJSON:
		if hdr.Get("Content-Type") == "" {
			hdr.Set("Content-Type", "application/json")
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(in.fill(r.json)); err != nil {
			return nil, nil, err
		}
		return buf.Bytes(), nil, nil
	case r.ai != nil:
		return r.ai.render(hdr, in)
	case r.hasText:
		if hdr.Get("Content-Type") == "" {
			hdr.Set("Content-Type", "text/plain; charset=utf-8")
		}
		return []byte(in.expand(r.text)), nil, nil
	case r.hasFile:
		return r.file, nil, nil
	}
	return nil, nil, nil
}

type controlError struct {
	Error string     `json:"error"`
	Code  string     `json:"code,omitempty"`
	Fault *FaultInfo `json:"fault,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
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
		s.listRoutes(w, forwarded(r))
	case p == ReceivedPath:
		if !read {
			notAllowed(w, "GET, HEAD")
			return
		}
		s.received(w, r)
	case p == fakerec.UnbuiltPath:
		if !read {
			notAllowed(w, "GET, HEAD")
			return
		}
		s.unbuiltAnswers(w, r)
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
		if removed, expired := s.faults.remove(id); !removed {
			status, message, code := expired.Missing("fault", id)
			writeJSON(w, status, controlError{Error: message, Code: code})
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
		s.logf("reset: the request log and the faults were cleared (seq continues after %d)", s.journal.last())
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusNotFound, controlError{Error: fmt.Sprintf("%s has no control endpoint %s; it has %s, %s, %s, %s and %s", SimName, p, RoutesPath, ReceivedPath, fakerec.UnbuiltPath, FaultsPath, ResetPath), Code: "unknown_endpoint"})
	}
}

type routeInfo struct {
	ID     string `json:"id"`
	Method string `json:"method"`
	Path   string `json:"path"`
}

func (s *Server) listRoutes(w http.ResponseWriter, fwd bool) {
	list := make([]routeInfo, 0, len(s.routes.List))
	for _, r := range s.routes.List {
		list = append(list, routeInfo{ID: r.ID, Method: r.Method, Path: r.Path})
	}
	intercept := make([]string, 0, len(s.routes.Intercept))
	for _, h := range s.routes.Intercept {
		intercept = append(intercept, h.String())
	}
	writeJSON(w, http.StatusOK, map[string]any{"sim": SimName, "mode": Mode, "version": s.version, "sha256": s.routes.SHA256, "files": s.routes.Files, "routes": list, "intercept": intercept, "forwarded": fwd})
}

func (s *Server) received(w http.ResponseWriter, r *http.Request) {
	sc, err := fakerec.ScopeFromValues(r.URL.Query())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, controlError{Error: err.Error(), Code: "bad_query"})
		return
	}
	if v, ok := sc.Where.Exact("$.route"); ok {
		if id, isText := v.(string); isText && id != "" && !s.routes.Has(id) {
			writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("route %q is not in the route file", id), Code: "unknown_route"})
			return
		}
	}
	a, err := s.journal.query(sc)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, controlError{Error: err.Error(), Code: "internal"})
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) unbuiltAnswers(w http.ResponseWriter, r *http.Request) {
	sc, err := fakerec.ScopeFromValues(r.URL.Query())
	if err != nil || sc.Where != nil || sc.Text != nil {
		writeJSON(w, http.StatusBadRequest, controlError{Error: "the query takes after alone, a request's seq", Code: "bad_query"})
		return
	}
	writeJSON(w, http.StatusOK, s.journal.unbuiltAfter(sc.After))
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
	if !onejson.AtEnd(dec) {
		writeJSON(w, http.StatusBadRequest, controlError{Error: "trailing data after the fault", Code: "bad_request"})
		return
	}
	if err := spec.check(); err != nil {
		writeJSON(w, http.StatusBadRequest, controlError{Error: err.Error(), Code: "bad_request"})
		return
	}
	if spec.Route != AllRoutes && !s.routes.Has(spec.Route) {
		writeJSON(w, http.StatusNotFound, controlError{Error: fmt.Sprintf("route %q is not in the route file", spec.Route), Code: "unknown_route"})
		return
	}
	var answers []*Route
	if spec.Answers != nil {
		var err error
		if answers, err = s.routes.byID[spec.Route].answerRoutes(spec.Answers); err != nil {
			writeJSON(w, http.StatusBadRequest, controlError{Error: err.Error(), Code: "bad_request"})
			return
		}
	}
	s.arrival.Lock()
	f, conflict := s.faults.add(spec, answers)
	last := s.journal.last()
	s.arrival.Unlock()
	if conflict != nil {
		info := conflict.info()
		writeJSON(w, http.StatusConflict, controlError{Error: fmt.Sprintf("a fault on route %s would overlap the active fault %s on route %s, which expires at %s; a route takes one fault at a time, and * overlaps every route", spec.Route, conflict.ID, conflict.Spec.Route, info.ExpiresAt), Code: "conflict", Fault: &info})
		return
	}
	info := f.info()
	what := "fault"
	if len(answers) > 0 {
		what = "answers"
	}
	s.logf("%s %s set on %s (%s, until %s)", what, f.ID, spec.Route, f.describe(), info.ExpiresAt)
	writeJSON(w, http.StatusCreated, map[string]any{"id": f.ID, "route": spec.Route, "expires_at": info.ExpiresAt, "last_seq": last})
}

func forwarded(r *http.Request) bool {
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Via"} {
		if r.Header.Get(h) != "" {
			return true
		}
	}
	return false
}
