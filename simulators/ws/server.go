package simws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/bezmoradi/proctor/protocol/fakerec"
	"github.com/bezmoradi/proctor/protocol/redact"
)

const (
	SimName        = "proctor-sim"
	Mode           = "ws"
	ControlPrefix  = "/" + ControlRoot + "/"
	RoutesPath     = ControlPrefix + "routes"
	ReceivedPath   = ControlPrefix + "received"
	ScriptsPath    = ControlPrefix + "scripts"
	ResetPath      = ControlPrefix + "reset"
	MaxMessageRead = 16 << 20
	writeWait      = 5 * time.Second
	stopReason     = "the sim is stopping"
	maxQueued      = 10000
)

var errDelayEnded = errors.New("the delay ended early, because the sim is stopping or the connection ended")

type Server struct {
	routes  *Routes
	journal *Journal
	scripts *Scripts
	logger  *log.Logger
	version string

	arrival sync.Mutex
	mu      sync.Mutex
	conns   map[*websocket.Conn]*Session
	stopped bool
	stop    chan struct{}
	wg      sync.WaitGroup
}

func New(routes *Routes, version string, logger *log.Logger) *Server {
	return &Server{routes: routes, journal: &Journal{}, scripts: &Scripts{}, logger: logger, version: version, conns: map[*websocket.Conn]*Session{}, stop: make(chan struct{})}
}

func (s *Server) logf(format string, args ...any) {
	if s.logger != nil {
		s.logger.Printf(format, args...)
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/"+ControlRoot || strings.HasPrefix(r.URL.Path, ControlPrefix) {
		s.control(w, r)
		return
	}
	s.handshake(w, r)
}

func (s *Server) Stop(wait time.Duration) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	s.stopped = true
	close(s.stop)
	conns := make(map[*websocket.Conn]*Session, len(s.conns))
	maps.Copy(conns, s.conns)
	s.mu.Unlock()
	for c, sess := range conns {
		go s.goAway(c, sess)
	}
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return
	case <-time.After(wait):
	}
	for c := range conns {
		go func(c *websocket.Conn) { _ = c.CloseNow() }(c)
	}
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (rs *Routes) unquoted(text string, header map[string][]string) string {
	for name, values := range header {
		if !rs.redactHeaders[name] {
			continue
		}
		for _, v := range values {
			text = strings.ReplaceAll(text, strconv.Quote(v), redact.Mark)
		}
	}
	return text
}

func headerHas(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for part := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

func (s *Server) handshake(w http.ResponseWriter, r *http.Request) {
	escaped := r.URL.EscapedPath()
	header := map[string][]string{}
	for k, v := range r.Header {
		header[strings.ToLower(k)] = append([]string(nil), v...)
	}
	query := r.URL.Query()
	matchOn := map[string][]string{"host": {r.Host}}
	maps.Copy(matchOn, header)
	route := s.routes.match(requestSegments(escaped), query, matchOn)
	sess := &Session{Kind: "session", Path: escaped, TLS: r.TLS != nil, Query: map[string][]string{}, Headers: map[string][]string{}, Messages: []Message{}, Matched: []int{}}
	for k, v := range query {
		if s.routes.redactQuery[k] {
			v = []string{redact.Mark}
		}
		sess.Query[k] = v
	}
	for k, v := range header {
		if s.routes.redactHeaders[k] {
			kept := make([]string, len(v))
			for i := range kept {
				kept[i] = redact.Mark
			}
			v = kept
		}
		sess.Headers[k] = v
	}
	var b Behaviour
	name := "(unmatched)"
	s.arrival.Lock()
	if route != nil {
		sess.Route, name, b = route.ID, route.ID, route.Behaviour
		if sc := s.scripts.lookup(route.ID); sc != nil {
			sess.Script, b = sc.ID, sc.Behaviour
			name += " (script " + sc.ID + ")"
		}
	}
	seq := s.journal.add(sess)
	s.arrival.Unlock()
	line := fmt.Sprintf("session %d: GET %s -> %s", seq, escaped, name)
	answer := func(status int, note, msg string) {
		s.journal.update(func() { sess.Status = status })
		s.logf("%s %d", line, status)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Proctor-Sim", note)
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
	}
	switch {
	case route == nil:
		answer(http.StatusNotFound, "unmatched", fmt.Sprintf("%s: no route matches %s", SimName, escaped))
		return
	case b.Refuse != nil:
		for _, h := range b.Refuse.Headers {
			w.Header().Set(h[0], h[1])
		}
		if len(b.Refuse.Body) > 0 && w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", b.Refuse.ContentType)
		}
		s.journal.update(func() { sess.Status = b.Refuse.Status })
		s.logf("%s %d (refused)", line, b.Refuse.Status)
		w.WriteHeader(b.Refuse.Status)
		_, _ = w.Write(b.Refuse.Body)
		return
	case r.Method != http.MethodGet || !headerHas(r.Header, "Connection", "upgrade") || !headerHas(r.Header, "Upgrade", "websocket"):
		w.Header().Set("Upgrade", "websocket")
		answer(http.StatusUpgradeRequired, "not-websocket", fmt.Sprintf("%s: %s %s is not a WebSocket handshake (a GET with Connection: Upgrade and Upgrade: websocket)", SimName, r.Method, escaped))
		return
	}
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		answer(http.StatusServiceUnavailable, "stopping", SimName+" is stopping")
		return
	}
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	sw := &statusWriter{ResponseWriter: w}
	conn, err := websocket.Accept(sw, r, &websocket.AcceptOptions{Subprotocols: b.Subprotocols, InsecureSkipVerify: true})
	if err != nil {
		status := sw.status
		if status == 0 {
			status = http.StatusBadRequest
		}
		s.journal.update(func() { sess.Status = status })
		s.logf("%s %d (%s)", line, status, s.routes.unquoted(err.Error(), header))
		return
	}
	conn.SetReadLimit(MaxMessageRead)
	s.journal.update(func() {
		sess.Status, sess.Upgraded, sess.Open, sess.Subprotocol = http.StatusSwitchingProtocols, true, true, conn.Subprotocol()
	})
	s.mu.Lock()
	s.conns[conn] = sess
	s.mu.Unlock()
	s.logf("%s 101", line)
	s.serve(conn, sess, b)
	s.mu.Lock()
	delete(s.conns, conn)
	s.mu.Unlock()
	_ = conn.CloseNow()
	s.journal.update(func() {
		sess.Open = false
		if sess.ClosedBy == "" {
			sess.ClosedBy = "dropped"
		}
	})
	s.logf("session %d ended: %s", seq, describeEnd(sess, s.journal))
}

func describeEnd(sess *Session, j *Journal) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	how := "the connection dropped without a close frame"
	switch sess.ClosedBy {
	case "client":
		how = fmt.Sprintf("the client closed it with %d", sess.CloseCode)
	case "server":
		how = fmt.Sprintf("the sim closed it with %d", sess.CloseCode)
	}
	return fmt.Sprintf("%s, after %d text and %d binary frames from the client", how, sess.TextFrames, sess.BinaryFrames)
}

func (s *Server) pause(d time.Duration, gone <-chan struct{}) bool {
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-s.stop:
		return false
	case <-gone:
		return false
	}
}

func (s *Server) send(conn *websocket.Conn, frames []Frame, msg any, gone <-chan struct{}) error {
	for _, f := range frames {
		if !s.pause(f.Delay, gone) {
			return errDelayEnded
		}
		typ, data := websocket.MessageText, f.Data
		switch {
		case f.Kind == "binary":
			typ = websocket.MessageBinary
		case f.Copy:
			b, err := marshal(expand(f.JSON, msg))
			if err != nil {
				return err
			}
			data = b
		}
		ctx, cancel := context.WithTimeout(context.Background(), writeWait)
		err := conn.Write(ctx, typ, data)
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) goAway(conn *websocket.Conn, sess *Session) {
	s.journal.update(func() {
		if sess.ClosedBy == "" {
			sess.ClosedBy, sess.CloseCode, sess.CloseReason = "server", int(websocket.StatusGoingAway), stopReason
		}
	})
	_ = conn.Close(websocket.StatusGoingAway, stopReason)
}

func (s *Server) cutShort(conn *websocket.Conn, sess *Session, err error, gone <-chan struct{}) bool {
	if !errors.Is(err, errDelayEnded) || isGone(gone) {
		return false
	}
	s.goAway(conn, sess)
	return true
}

func (s *Server) closeWith(conn *websocket.Conn, sess *Session, c *CloseSpec, gone <-chan struct{}) {
	if !s.pause(c.Delay, gone) {
		s.cutShort(conn, sess, errDelayEnded, gone)
		return
	}
	s.journal.update(func() {
		if sess.ClosedBy == "" {
			sess.ClosedBy, sess.CloseCode, sess.CloseReason = "server", c.Code, c.Reason
		}
	})
	_ = conn.Close(websocket.StatusCode(c.Code), c.Reason)
}

type incoming struct {
	binary bool
	size   int
	text   string
	parsed any
	isJSON bool
}

type inbox struct {
	mu     sync.Mutex
	queue  []incoming
	bytes  int
	wake   chan struct{}
	room   chan struct{}
	gone   chan struct{}
	served chan struct{}
}

func newInbox() *inbox {
	return &inbox{wake: make(chan struct{}, 1), room: make(chan struct{}, 1), gone: make(chan struct{}), served: make(chan struct{})}
}

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func (in *inbox) push(m incoming) bool {
	for {
		in.mu.Lock()
		if len(in.queue) == 0 || (len(in.queue) < maxQueued && in.bytes+len(m.text) <= MaxMessageRead) {
			in.queue = append(in.queue, m)
			in.bytes += len(m.text)
			in.mu.Unlock()
			signal(in.wake)
			return true
		}
		in.mu.Unlock()
		select {
		case <-in.room:
		case <-in.served:
			return false
		}
	}
}

func (in *inbox) take() (incoming, bool) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if len(in.queue) == 0 {
		return incoming{}, false
	}
	m := in.queue[0]
	in.queue[0] = incoming{}
	in.queue = in.queue[1:]
	in.bytes -= len(m.text)
	signal(in.room)
	return m, true
}

func (in *inbox) next(stop <-chan struct{}) (incoming, bool) {
	for {
		if m, ok := in.take(); ok {
			return m, true
		}
		select {
		case <-in.wake:
		case <-in.gone:
			return in.take()
		case <-stop:
			return incoming{}, false
		}
	}
}

func (s *Server) read(conn *websocket.Conn, sess *Session, in *inbox) {
	defer close(in.gone)
	for {
		typ, data, err := conn.Read(context.Background())
		if err != nil {
			var ce websocket.CloseError
			switch {
			case errors.As(err, &ce):
				s.journal.update(func() {
					if sess.ClosedBy == "" {
						sess.ClosedBy, sess.CloseCode, sess.CloseReason = "client", int(ce.Code), ce.Reason
					}
				})
			case errors.Is(err, websocket.ErrMessageTooBig):
				s.journal.update(func() {
					if sess.ClosedBy == "" {
						sess.ClosedBy, sess.CloseCode, sess.CloseReason = "server", int(websocket.StatusMessageTooBig), fmt.Sprintf("a message from the client is over %d bytes", MaxMessageRead)
					}
				})
			}
			return
		}
		m := incoming{binary: typ == websocket.MessageBinary, size: len(data)}
		if m.binary {
			s.journal.record(sess, Message{Type: "binary", Bytes: len(data)}, len(data))
		} else {
			var kept Message
			kept, m.parsed, m.isJSON = s.routes.textMessage(data)
			m.text = string(data)
			s.journal.record(sess, kept, len(data))
		}
		if !in.push(m) {
			return
		}
	}
}

func (s *Server) serve(conn *websocket.Conn, sess *Session, b Behaviour) {
	in := newInbox()
	go s.read(conn, sess, in)
	defer func() {
		close(in.served)
		_ = conn.CloseNow()
		<-in.gone
	}()
	live := true
	if err := s.send(conn, b.OnOpen, nil, in.gone); err != nil {
		if s.cutShort(conn, sess, err, in.gone) {
			return
		}
		_ = conn.CloseNow()
		live = false
	}
	if live && b.Close != nil {
		s.closeWith(conn, sess, b.Close, in.gone)
		return
	}
	fired := make([]bool, len(b.OnMessage))
	frames, total := 0, 0
	for {
		m, ok := in.next(s.stop)
		if !ok {
			if !isGone(in.gone) {
				s.goAway(conn, sess)
			}
			return
		}
		if m.binary {
			frames++
			total += m.size
		}
		for i, rl := range b.OnMessage {
			hit := false
			switch {
			case rl.BinaryFrames > 0:
				hit = m.binary && !fired[i] && frames >= rl.BinaryFrames
			case rl.BinaryBytes > 0:
				hit = m.binary && !fired[i] && total >= rl.BinaryBytes
			case rl.HasJSON:
				hit = !m.binary && m.isJSON && Subset(rl.JSON, m.parsed)
			case rl.Text != nil:
				hit = !m.binary && rl.Text.Any([]string{m.text})
			}
			if !hit {
				continue
			}
			fired[i] = true
			s.journal.update(func() { sess.Matched = append(sess.Matched, i) })
			if !live {
				break
			}
			if err := s.send(conn, rl.Reply, m.parsed, in.gone); err != nil {
				if s.cutShort(conn, sess, err, in.gone) {
					return
				}
				_ = conn.CloseNow()
				live = false
				break
			}
			if rl.Close != nil {
				s.closeWith(conn, sess, rl.Close, in.gone)
				return
			}
			break
		}
	}
}

func isGone(gone <-chan struct{}) bool {
	select {
	case <-gone:
		return true
	default:
		return false
	}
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

func (s *Server) control(w http.ResponseWriter, r *http.Request) {
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	p := r.URL.Path
	switch {
	case p == RoutesPath:
		if !read {
			notAllowed(w, "GET, HEAD")
			return
		}
		type routeInfo struct {
			ID   string `json:"id"`
			Path string `json:"path"`
		}
		list := make([]routeInfo, 0, len(s.routes.List))
		for _, rt := range s.routes.List {
			list = append(list, routeInfo{ID: rt.ID, Path: rt.Path})
		}
		writeJSON(w, http.StatusOK, map[string]any{"sim": SimName, "mode": Mode, "version": s.version, "sha256": s.routes.SHA256, "routes": list, "forwarded": forwarded(r)})
	case p == ReceivedPath:
		if !read {
			notAllowed(w, "GET, HEAD")
			return
		}
		s.received(w, r)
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
		s.logf("reset: the session log and the scripts were cleared (seq continues after %d)", s.journal.last())
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusNotFound, controlError{Error: fmt.Sprintf("%s has no control endpoint %s; it has %s, %s, %s and %s", SimName, p, RoutesPath, ReceivedPath, ScriptsPath, ResetPath), Code: "unknown_endpoint"})
	}
}

func (s *Server) received(w http.ResponseWriter, r *http.Request) {
	sc, err := fakerec.ScopeFromValues(r.URL.Query())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, controlError{Error: err.Error(), Code: "bad_query"})
		return
	}
	if v, ok := sc.Where.Exact("$.route"); ok {
		if id, isText := v.(string); isText && id != "" && !s.routes.Has(id) {
			writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("route %q is not in the route file (sha256 %s), so no session can match it; its routes are %s", id, s.routes.SHA256, s.routes.ids()), Code: "unknown_route"})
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

func (s *Server) addScript(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxScript+1))
	if err != nil || len(body) > maxScript {
		writeJSON(w, http.StatusBadRequest, controlError{Error: "the script must be a JSON object of at most 1 MiB", Code: "bad_request"})
		return
	}
	route, ttl, b, serr := ParseScript(body)
	if serr != nil {
		writeJSON(w, http.StatusBadRequest, controlError{Error: serr.Error(), Code: "bad_request"})
		return
	}
	if !s.routes.Has(route) {
		writeJSON(w, http.StatusNotFound, controlError{Error: fmt.Sprintf("route %q is not in the route file (sha256 %s), so no session can match it; its routes are %s", route, s.routes.SHA256, s.routes.ids()), Code: "unknown_route"})
		return
	}
	s.arrival.Lock()
	sc, conflict := s.scripts.add(route, b, ttl)
	last := s.journal.last()
	s.arrival.Unlock()
	if conflict != nil {
		info := conflict.info()
		writeJSON(w, http.StatusConflict, controlError{Error: fmt.Sprintf("route %s already has the active script %s, which expires at %s; a route takes one script at a time", route, conflict.ID, info.ExpiresAt), Code: "conflict", Script: &info})
		return
	}
	info := sc.info()
	s.logf("script %s set on %s until %s", sc.ID, route, info.ExpiresAt)
	writeJSON(w, http.StatusCreated, map[string]any{"id": sc.ID, "route": route, "expires_at": info.ExpiresAt, "last_seq": last})
}

func forwarded(r *http.Request) bool {
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Via"} {
		if r.Header.Get(h) != "" {
			return true
		}
	}
	return false
}
