package simmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/bezmoradi/proctor/protocol/fakerec"
	"github.com/bezmoradi/proctor/protocol/onejson"
	"github.com/bezmoradi/proctor/protocol/redact"
)

const (
	SimName        = "proctor-sim"
	Mode           = "mcp"
	ControlPrefix  = "/" + ControlRoot + "/"
	RoutesPath     = ControlPrefix + "routes"
	ReceivedPath   = ControlPrefix + "received"
	ScriptsPath    = ControlPrefix + "scripts"
	ResetPath      = ControlPrefix + "reset"
	StdioPath      = ControlPrefix + "stdio"
	MaxMessageRead = 16 << 20
	writeWait      = 30 * time.Second
	sessionHeader  = "Mcp-Session-Id"
	versionHeader  = "MCP-Protocol-Version"
	stopReason     = "the sim is stopping"
)

type Sim struct {
	file    *File
	journal *Journal
	scripts *Scripts
	logger  *log.Logger
	version string

	ctx  context.Context
	quit context.CancelFunc

	arrival  sync.Mutex
	mu       sync.Mutex
	sessions map[string]*live
	wg       sync.WaitGroup
	stopped  bool
}

func New(f *File, version string, logger *log.Logger) *Sim {
	ctx, quit := context.WithCancel(context.Background())
	return &Sim{file: f, journal: &Journal{}, scripts: &Scripts{}, logger: logger, version: version, ctx: ctx, quit: quit, sessions: map[string]*live{}}
}

func (s *Sim) logf(format string, args ...any) {
	if s.logger != nil {
		s.logger.Printf(format, args...)
	}
}

func (s *Sim) register(l *live) {
	s.mu.Lock()
	s.sessions[l.id] = l
	s.mu.Unlock()
}

func (s *Sim) lookup(id string) *live {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[id]
}

func (s *Sim) liveOf(server string) []*live {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*live
	for _, l := range s.sessions {
		if l.srv.ID == server && !l.isEnded() {
			out = append(out, l)
		}
	}
	return out
}

func (s *Sim) Stop(wait time.Duration) {
	s.mu.Lock()
	s.stopped = true
	ls := make([]*live, 0, len(s.sessions))
	for _, l := range s.sessions {
		ls = append(ls, l)
	}
	s.mu.Unlock()
	for _, l := range ls {
		s.end(l, "server")
	}
	s.quit()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(wait):
	}
}

func (s *Sim) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/"+ControlRoot || strings.HasPrefix(r.URL.Path, ControlPrefix) {
		s.control(w, r)
		return
	}
	srv := s.file.byPath(r.URL.Path)
	if srv == nil {
		writeJSON(w, http.StatusNotFound, controlError{Error: fmt.Sprintf("%s mcp: no server at %s; %s", SimName, r.URL.Path, s.paths()), Code: "unknown_path"})
		return
	}
	if !s.enter(w) {
		return
	}
	defer s.wg.Done()
	s.endpoint(w, r, srv)
}

func (s *Sim) enter(w http.ResponseWriter) bool {
	s.mu.Lock()
	entered := !s.stopped
	if entered {
		s.wg.Add(1)
	}
	s.mu.Unlock()
	if !entered {
		writeJSON(w, http.StatusServiceUnavailable, controlError{Error: stopReason, Code: "stopping"})
	}
	return entered
}

func (s *Sim) stopping() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopped
}

func (s *Sim) paths() string {
	var ps []string
	for _, srv := range s.file.Servers {
		if srv.Path != "" {
			ps = append(ps, srv.ID+" at "+srv.Path)
		}
	}
	if len(ps) == 0 {
		return "no server of the file has a path, so each is reached through the stdio relay"
	}
	return "the file serves " + strings.Join(ps, ", ")
}

func acceptsAll(h http.Header, types ...string) bool {
	var have []string
	for _, v := range h.Values("Accept") {
		for part := range strings.SplitSeq(v, ",") {
			have = append(have, strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0])))
		}
	}
	for _, t := range types {
		if !slices.Contains(have, t) {
			return false
		}
	}
	return true
}

func (s *Sim) refuse(w http.ResponseWriter, srv *Server, sess string, rec *Message, status int, code int, reason string) {
	s.refuseLogged(w, srv, sess, rec, status, code, reason, reason)
}

func (s *Sim) refuseHeader(w http.ResponseWriter, r *http.Request, srv *Server, sess string, rec *Message, status int, name, format string, more ...any) {
	value := r.Header.Get(name)
	kept := value
	if value != "" && s.file.redactHeaders[strings.ToLower(name)] {
		kept = redact.Mark
	}
	say := func(value string) string { return fmt.Sprintf(format, append([]any{value}, more...)...) }
	s.refuseLogged(w, srv, sess, rec, status, -32600, say(value), say(kept))
}

func (s *Sim) refuseLogged(w http.ResponseWriter, srv *Server, sess string, rec *Message, status int, code int, reason, logged string) {
	if rec == nil {
		rec = &Message{Type: "invalid", Rule: -1}
	}
	rec.Server, rec.Session, rec.Transport, rec.Status, rec.Refused = srv.ID, sess, TransportHTTP, status, logged
	s.journal.addMessage(rec, len(rec.Text))
	s.logf("server %s: refused with %d: %s", srv.ID, status, logged)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	b, _ := encode(map[string]any{"jsonrpc": "2.0", "error": rpcError(code, reason)})
	_, _ = w.Write(b)
}

func originOK(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

func (s *Sim) endpoint(w http.ResponseWriter, r *http.Request, srv *Server) {
	if !originOK(r) {
		s.refuseHeader(w, r, srv, "", nil, http.StatusForbidden, "Origin", "Origin %q isn't this server's own (%s), so the sim refuses it, as an MCP server must to stop DNS rebinding", r.Host)
		return
	}
	switch r.Method {
	case http.MethodPost:
		s.post(w, r, srv)
	case http.MethodGet:
		s.listen(w, r, srv)
	case http.MethodDelete:
		s.terminate(w, r, srv)
	default:
		w.Header().Set("Allow", "GET, POST, DELETE")
		s.refuse(w, srv, "", nil, http.StatusMethodNotAllowed, -32600, fmt.Sprintf("%s isn't a method of the MCP endpoint, which takes POST, GET and DELETE", r.Method))
	}
}

func (s *Sim) sessionNamed(r *http.Request, srv *Server) string {
	if l := s.lookup(r.Header.Get(sessionHeader)); l != nil && l.srv == srv && l.transport == TransportHTTP {
		return l.id
	}
	return ""
}

func (s *Sim) sessionOf(w http.ResponseWriter, r *http.Request, srv *Server, rec *Message) *live {
	sid := r.Header.Get(sessionHeader)
	l := s.lookup(s.sessionNamed(r, srv))
	switch {
	case sid == "":
		s.refuse(w, srv, "", rec, http.StatusBadRequest, -32600, "the request has no Mcp-Session-Id; send the one the answer to initialize gave, or initialize first")
	case l == nil:
		s.refuse(w, srv, "", rec, http.StatusNotFound, -32600, "no session of this server has that Mcp-Session-Id; initialize a new session")
	case l.isEnded():
		s.refuse(w, srv, sid, rec, http.StatusNotFound, -32600, "the session has ended; initialize a new session")
	default:
		return l
	}
	return nil
}

func (s *Sim) post(w http.ResponseWriter, r *http.Request, srv *Server) {
	if !acceptsAll(r.Header, "application/json", "text/event-stream") {
		s.refuseHeader(w, r, srv, s.sessionNamed(r, srv), nil, http.StatusNotAcceptable, "Accept", "Accept is %q, and a POST to an MCP endpoint must accept both application/json and text/event-stream")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, MaxMessageRead+1))
	if err != nil {
		return
	}
	if len(raw) > MaxMessageRead {
		rec := &Message{Type: "invalid", Rule: -1}
		s.file.keepUnread(rec, raw, onejson.Meant(r.Header.Get("Content-Type"), raw))
		s.refuse(w, srv, s.sessionNamed(r, srv), rec, http.StatusRequestEntityTooLarge, -32600, fmt.Sprintf("the message is over %d bytes", MaxMessageRead))
		return
	}
	parsed, err := onejson.Decode(raw)
	msg, isObject := parsed.(map[string]any)
	if err != nil || !isObject {
		rec := &Message{Type: "invalid", Rule: -1}
		s.file.keepUnread(rec, raw, onejson.Looks(raw) || err != nil && onejson.Claimed(r.Header.Get("Content-Type")))
		code, why := -32700, "the body isn't one JSON value"
		if _, batch := parsed.([]any); batch {
			code, why = -32600, "a POST holds one JSON-RPC message; batches aren't part of MCP since 2025-06-18"
		} else if err == nil {
			code, why = -32600, "the body isn't a JSON-RPC message, which is an object"
		}
		s.refuse(w, srv, s.sessionNamed(r, srv), rec, http.StatusBadRequest, code, why)
		return
	}
	typ := classify(msg)
	rec := &Message{Type: typ, Rule: -1}
	rec.ID = msg["id"]
	rec.Method, _ = msg["method"].(string)
	s.file.keep(rec, msg, raw)
	if typ == "invalid" {
		s.refuse(w, srv, s.sessionNamed(r, srv), rec, http.StatusBadRequest, -32600, whyInvalid(msg))
		return
	}
	if typ == "request" && rec.Method == "initialize" {
		s.initialize(w, r, srv, msg, rec)
		return
	}
	l := s.sessionOf(w, r, srv, rec)
	if l == nil {
		return
	}
	l.mu.Lock()
	negotiated := l.negotiated
	l.mu.Unlock()
	hv := r.Header.Get(versionHeader)
	switch {
	case hv == "" && negotiated >= headerVersion:
		s.refuse(w, srv, l.id, rec, http.StatusBadRequest, -32600, fmt.Sprintf("the request has no MCP-Protocol-Version, and the session negotiated %s, which needs it on every request after initialize", negotiated))
		return
	case hv != "" && hv != negotiated:
		s.refuseHeader(w, r, srv, l.id, rec, http.StatusBadRequest, versionHeader, "MCP-Protocol-Version is %q, and the session negotiated %q", negotiated)
		return
	}
	rec.Server, rec.Session, rec.Transport = srv.ID, l.id, TransportHTTP
	switch typ {
	case "notification", "response":
		rec.Status = http.StatusAccepted
		b := s.arrive(srv, rec, len(raw))
		w.WriteHeader(http.StatusAccepted)
		if typ == "response" {
			s.responseIn(l, msg, rec)
			return
		}
		s.wg.Go(func() {
			s.notification(l, msg, rec, b)
		})
		return
	}
	rec.Status = http.StatusOK
	b := s.arrive(srv, rec, len(raw))
	var rule *Rule
	if i := matchRule(b.OnMessage, msg); i >= 0 {
		rule = &b.OnMessage[i]
	}
	s.answer(w, r, l, msg, rec, b, rule)
}

func (s *Sim) answer(w http.ResponseWriter, r *http.Request, l *live, msg map[string]any, rec *Message, b acting, rule *Rule) {
	ctx, cancel := merged(r.Context(), l.ctx)
	defer cancel()
	ctx, cancelRequest := context.WithCancel(ctx)
	defer cancelRequest()
	l.track(msg["id"], rec, cancelRequest)
	defer l.untrack(msg["id"])
	out := &postAnswer{w: w, sse: streams(rule)}
	s.request(ctx, l, msg, rec, b, out)
	if !out.started {
		panic(http.ErrAbortHandler)
	}
}

func (s *Sim) initialize(w http.ResponseWriter, r *http.Request, srv *Server, msg map[string]any, rec *Message) {
	if r.Header.Get(sessionHeader) != "" {
		s.refuse(w, srv, "", rec, http.StatusBadRequest, -32600, "initialize starts a new session, so it is sent without Mcp-Session-Id")
		return
	}
	s.arrival.Lock()
	b, script := s.behaviour(srv)
	var rule *Rule
	if i := matchRule(b.OnMessage, msg); i >= 0 {
		rule = &b.OnMessage[i]
	}
	l := newLive(s.ctx, srv, TransportHTTP)
	l.bg = &listenStream{wake: make(chan struct{}, 1)}
	opens := rule == nil || answerOf(rule.Then) == "result"
	if opens {
		s.openSession(l, r.Header, msg, script)
		w.Header().Set(sessionHeader, l.id)
	}
	rec.Server, rec.Session, rec.Transport, rec.Status = srv.ID, sessionIfOpen(l, opens), TransportHTTP, http.StatusOK
	s.journal.addMessage(rec, 0)
	s.arrival.Unlock()
	s.answer(w, r, l, msg, rec, acting{b, script}, rule)
	if !opens {
		l.cancel()
	}
}

func sessionIfOpen(l *live, open bool) string {
	if open {
		return l.id
	}
	return ""
}

func (s *Sim) openSession(l *live, h http.Header, msg map[string]any, script string) {
	l.rec = &Session{Server: l.srv.ID, Session: l.id, Transport: l.transport, Headers: s.keptHeaders(h), Open: true, Script: script}
	s.file.keepClient(l.rec, msg)
	s.journal.addSession(l.rec)
	s.register(l)
	s.logf("session %s of server %s opened over %s", l.id, l.srv.ID, l.transport)
}

func (s *Sim) negotiate(l *live, result map[string]any) {
	v, _ := result["protocolVersion"].(string)
	l.mu.Lock()
	l.negotiated = v
	l.mu.Unlock()
}

func (s *Sim) keptHeaders(h http.Header) map[string][]string {
	out := map[string][]string{}
	for k, v := range h {
		k = strings.ToLower(k)
		if s.file.redactHeaders[k] {
			kept := make([]string, len(v))
			for i := range kept {
				kept[i] = redact.Mark
			}
			v = kept
		}
		out[k] = append([]string(nil), v...)
	}
	return out
}

type postAnswer struct {
	mu      sync.Mutex
	w       http.ResponseWriter
	sse     bool
	started bool
}

func (p *postAnswer) send(ctx context.Context, r rendered) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	rc := http.NewResponseController(p.w)
	_ = rc.SetWriteDeadline(time.Now().Add(writeWait))
	if !p.sse {
		if p.started {
			return errors.New("a JSON answer holds one message, and it was sent")
		}
		p.started = true
		p.w.Header().Set("Content-Type", "application/json")
		p.w.WriteHeader(http.StatusOK)
		return r.writeTo(p.w)
	}
	if !p.started {
		p.started = true
		h := p.w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Accel-Buffering", "no")
		p.w.WriteHeader(http.StatusOK)
	}
	if err := writeEvent(p.w, r); err != nil {
		return err
	}
	return rc.Flush()
}

func (p *postAnswer) line(ctx context.Context, channel byte, text string) error {
	return errors.New("raw and stderr are for the stdio relay")
}

func writeEvent(w io.Writer, r rendered) error {
	if _, err := io.WriteString(w, "event: message\ndata: "); err != nil {
		return err
	}
	if err := r.writeTo(w); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n\n")
	return err
}

type listenStream struct {
	mu    sync.Mutex
	queue []rendered
	open  bool
	wake  chan struct{}
}

func (q *listenStream) send(ctx context.Context, r rendered) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.queue) >= maxQueued {
		return errQueueFull
	}
	q.queue = append(q.queue, r)
	select {
	case q.wake <- struct{}{}:
	default:
	}
	return nil
}

func (q *listenStream) line(ctx context.Context, channel byte, text string) error {
	return errors.New("raw and stderr are for the stdio relay")
}

func (q *listenStream) take() (rendered, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.queue) == 0 {
		return rendered{}, false
	}
	r := q.queue[0]
	q.queue = q.queue[1:]
	return r, true
}

func (s *Sim) listen(w http.ResponseWriter, r *http.Request, srv *Server) {
	if !acceptsAll(r.Header, "text/event-stream") {
		s.refuseHeader(w, r, srv, s.sessionNamed(r, srv), nil, http.StatusNotAcceptable, "Accept", "Accept is %q, and a GET to an MCP endpoint must accept text/event-stream")
		return
	}
	l := s.sessionOf(w, r, srv, nil)
	if l == nil {
		return
	}
	q := l.bg.(*listenStream)
	q.mu.Lock()
	if q.open {
		q.mu.Unlock()
		s.refuse(w, srv, l.id, nil, http.StatusConflict, -32600, "the session has a GET stream open already; the sim keeps one per session")
		return
	}
	q.open = true
	q.mu.Unlock()
	defer func() {
		q.mu.Lock()
		q.open = false
		q.mu.Unlock()
	}()
	s.journal.update(func() { l.rec.GetStreams++ })
	ctx, cancel := merged(r.Context(), l.ctx)
	defer cancel()
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if err := rc.Flush(); err != nil {
		return
	}
	for ended := false; ; {
		for {
			if r.Context().Err() != nil {
				return
			}
			m, ok := q.take()
			if !ok {
				break
			}
			_ = rc.SetWriteDeadline(time.Now().Add(writeWait))
			if err := writeEvent(w, m); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		}
		if ended {
			return
		}
		select {
		case <-q.wake:
		case <-ctx.Done():
			ended = true
		}
	}
}

func (s *Sim) terminate(w http.ResponseWriter, r *http.Request, srv *Server) {
	l := s.sessionOf(w, r, srv, nil)
	if l == nil {
		return
	}
	s.end(l, "client")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Sim) stdio(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("server")
	srv := s.file.Server(id)
	if srv == nil {
		writeJSON(w, http.StatusNotFound, controlError{Error: fmt.Sprintf("server %q is not in the sim's file (sha256 %s); its servers are %s", id, s.file.SHA256, s.file.ids()), Code: "unknown_server"})
		return
	}
	if !s.enter(w) {
		return
	}
	defer s.wg.Done()
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		s.logf("stdio relay for server %s: %v", id, err)
		return
	}
	conn.SetReadLimit(MaxMessageRead)
	l := newLive(s.ctx, srv, TransportStdio)
	out := &stdioOut{conn: conn}
	l.bg = out
	s.arrival.Lock()
	_, script := s.behaviour(srv)
	s.openSession(l, nil, nil, script)
	s.arrival.Unlock()
	stop := context.AfterFunc(l.ctx, func() {
		if s.stopping() {
			_ = conn.Close(websocket.StatusGoingAway, stopReason)
			return
		}
		_ = conn.Close(websocket.StatusNormalClosure, "the server ended the session")
	})
	defer stop()
	for {
		_, data, err := conn.Read(context.Background())
		if err != nil {
			var ce websocket.CloseError
			switch {
			case errors.As(err, &ce) && ce.Code == websocket.StatusNormalClosure:
				s.end(l, "client")
			case errors.Is(err, websocket.ErrMessageTooBig):
				s.logf("session %s of server %s: a line from the client is over %d bytes", l.id, srv.ID, MaxMessageRead)
				s.end(l, "server")
			case l.ctx.Err() != nil:
			default:
				s.end(l, "dropped")
			}
			_ = conn.CloseNow()
			return
		}
		s.stdioMessage(l, data, out)
	}
}

func (s *Sim) stdioMessage(l *live, raw []byte, out *stdioOut) {
	rec := &Message{Server: l.srv.ID, Session: l.id, Transport: TransportStdio, Rule: -1}
	parsed, err := onejson.Decode(raw)
	msg, isObject := parsed.(map[string]any)
	if err != nil || !isObject {
		rec.Type = "invalid"
		s.file.keepUnread(rec, raw, onejson.Looks(raw))
		rec.Refused = "the line isn't a JSON-RPC message, a JSON object on one line"
		s.journal.addMessage(rec, len(raw))
		s.refuseLater(l, nil, rpcError(-32700, rec.Refused), out)
		return
	}
	rec.Type = classify(msg)
	rec.ID = msg["id"]
	rec.Method, _ = msg["method"].(string)
	s.file.keep(rec, msg, raw)
	switch rec.Type {
	case "invalid":
		rec.Refused = whyInvalid(msg)
		s.journal.addMessage(rec, len(raw))
		s.refuseLater(l, msg["id"], rpcError(-32600, rec.Refused), out)
	case "response":
		s.journal.addMessage(rec, len(raw))
		s.responseIn(l, msg, rec)
	case "notification":
		b := s.arrive(l.srv, rec, len(raw))
		s.wg.Go(func() {
			s.notification(l, msg, rec, b)
		})
	case "request":
		b := s.arrive(l.srv, rec, len(raw))
		l.mu.Lock()
		opened := l.initialized
		if rec.Method == "initialize" {
			l.initialized = true
		}
		l.mu.Unlock()
		switch {
		case rec.Method == "initialize" && opened:
			s.refuseLater(l, msg["id"], rpcError(-32600, "the session is initialized already; initialize comes once, first"), out)
			return
		case rec.Method != "initialize" && rec.Method != "ping" && !opened:
			s.refuseLater(l, msg["id"], rpcError(-32600, "the session isn't initialized: send initialize first"), out)
			return
		case rec.Method == "initialize":
			s.journal.update(func() { s.file.keepClient(l.rec, msg) })
		}
		ctx, cancel := context.WithCancel(l.ctx)
		l.track(msg["id"], rec, cancel)
		s.wg.Go(func() {
			defer cancel()
			defer l.untrack(msg["id"])
			s.request(ctx, l, msg, rec, b, out)
		})
	}
}

func (s *Sim) refuseLater(l *live, id any, refusal map[string]any, out outbox) {
	s.wg.Go(func() { s.answerOrLog(l.ctx, l, out, id, "error", refusal) })
}

type stdioOut struct {
	mu   sync.Mutex
	conn *websocket.Conn
}

func (o *stdioOut) write(ctx context.Context, channel byte, body func(io.Writer) error) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, writeWait)
	defer cancel()
	w, err := o.conn.Writer(ctx, websocket.MessageBinary)
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte{channel}); err != nil {
		return err
	}
	if err := body(w); err != nil {
		return err
	}
	if _, err := w.Write([]byte{'\n'}); err != nil {
		return err
	}
	return w.Close()
}

func (o *stdioOut) send(ctx context.Context, r rendered) error {
	return o.write(ctx, 'o', r.writeTo)
}

func (o *stdioOut) line(ctx context.Context, channel byte, text string) error {
	return o.write(ctx, channel, func(w io.Writer) error {
		_, err := io.WriteString(w, text)
		return err
	})
}

type controlError struct {
	Error  string      `json:"error"`
	Code   string      `json:"code,omitempty"`
	Script *ScriptInfo `json:"script,omitempty"`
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

func (s *Sim) control(w http.ResponseWriter, r *http.Request) {
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	p := r.URL.Path
	switch {
	case p == RoutesPath:
		if !read {
			notAllowed(w, "GET, HEAD")
			return
		}
		type serverInfo struct {
			ID   string `json:"id"`
			Path string `json:"path"`
		}
		list := make([]serverInfo, 0, len(s.file.Servers))
		for _, srv := range s.file.Servers {
			list = append(list, serverInfo{ID: srv.ID, Path: srv.Path})
		}
		writeJSON(w, http.StatusOK, map[string]any{"sim": SimName, "mode": Mode, "version": s.version, "sha256": s.file.SHA256, "servers": list})
	case p == ReceivedPath:
		if !read {
			notAllowed(w, "GET, HEAD")
			return
		}
		s.received(w, r)
	case p == StdioPath:
		if r.Method != http.MethodGet {
			notAllowed(w, "GET")
			return
		}
		s.stdio(w, r)
	case p == ScriptsPath:
		switch {
		case read:
			writeJSON(w, http.StatusOK, map[string]any{"scripts": s.scripts.list()})
		case r.Method == http.MethodPost:
			s.addScript(w, r)
		default:
			notAllowed(w, "GET, HEAD, POST")
		}
	case strings.HasPrefix(p, ScriptsPath+"/") && !strings.Contains(strings.TrimPrefix(p, ScriptsPath+"/"), "/"):
		if r.Method != http.MethodDelete {
			notAllowed(w, "DELETE")
			return
		}
		id := strings.TrimPrefix(p, ScriptsPath+"/")
		if removed, expired := s.scripts.remove(id); !removed {
			status, message, code := expired.Missing("script", id)
			writeJSON(w, status, controlError{Error: message, Code: code})
			return
		}
		s.logf("script %s deleted", id)
		w.WriteHeader(http.StatusNoContent)
	case p == ResetPath:
		if r.Method != http.MethodPost {
			notAllowed(w, "POST")
			return
		}
		s.journal.reset()
		s.scripts.reset()
		s.logf("reset: the log and the scripts were cleared (seq continues after %d)", s.journal.last())
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusNotFound, controlError{Error: fmt.Sprintf("%s has no control endpoint %s; it has %s, %s, %s, %s and %s", SimName, p, RoutesPath, ReceivedPath, ScriptsPath, ResetPath, StdioPath), Code: "unknown_endpoint"})
	}
}

func (s *Sim) received(w http.ResponseWriter, r *http.Request) {
	sc, err := fakerec.ScopeFromValues(r.URL.Query())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, controlError{Error: err.Error(), Code: "bad_query"})
		return
	}
	if v, ok := sc.Where.Exact("$.server"); ok {
		if id, isText := v.(string); isText && id != "" && s.file.Server(id) == nil {
			writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("server %q is not in the sim's file (sha256 %s), so no entry can name it; its servers are %s", id, s.file.SHA256, s.file.ids()), Code: "unknown_server"})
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

func (s *Sim) addScript(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxScript+1))
	if err != nil || len(body) > maxScript {
		writeJSON(w, http.StatusBadRequest, controlError{Error: "the script must be a JSON object of at most 1 MiB", Code: "bad_request"})
		return
	}
	sc, ttl, status, serr := ParseScript(body, s.file)
	switch {
	case serr != nil && status == http.StatusNotFound:
		writeJSON(w, status, controlError{Error: serr.Msg, Code: "unknown_server"})
		return
	case serr != nil:
		writeJSON(w, http.StatusBadRequest, controlError{Error: serr.Error(), Code: "bad_request"})
		return
	}
	sc.Expires = time.Now().Add(ttl)
	s.arrival.Lock()
	conflict := s.scripts.add(sc)
	last := s.journal.last()
	s.arrival.Unlock()
	if conflict != nil {
		info := conflict.info()
		writeJSON(w, http.StatusConflict, controlError{Error: fmt.Sprintf("server %s already has the active script %s, which expires at %s; a server takes one script at a time", sc.Server, conflict.ID, info.ExpiresAt), Code: "conflict", Script: &info})
		return
	}
	info := sc.info()
	s.logf("script %s set on %s until %s", sc.ID, sc.Server, info.ExpiresAt)
	writeJSON(w, http.StatusCreated, map[string]any{"id": sc.ID, "server": sc.Server, "expires_at": info.ExpiresAt, "last_seq": last})
	if len(sc.Push) > 0 {
		s.push(sc)
	}
}
