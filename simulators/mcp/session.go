package simmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	TransportHTTP  = "http"
	TransportStdio = "stdio"
	maxQueued      = 1000
	latestVersion  = "2025-11-25"
	headerVersion  = "2025-06-18"
)

var SupportedVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

var errQueueFull = fmt.Errorf("the session already holds %d messages for a GET stream the client hasn't opened", maxQueued)

type outbox interface {
	send(ctx context.Context, r rendered) error
	line(ctx context.Context, channel byte, text string) error
}

type inflight struct {
	cancel context.CancelFunc
	rec    *Message
}

type live struct {
	srv       *Server
	rec       *Session
	transport string
	id        string
	ctx       context.Context
	cancel    context.CancelFunc
	bg        outbox

	mu          sync.Mutex
	toolSet     string
	negotiated  string
	initialized bool
	ended       bool
	nextID      int
	pending     map[string]pendingRequest
	inflight    map[string]inflight
}

type pendingRequest struct {
	method string
	reply  chan map[string]any
}

func newLive(parent context.Context, srv *Server, transport string) *live {
	ctx, cancel := context.WithCancel(parent)
	return &live{srv: srv, transport: transport, id: newID(""), ctx: ctx, cancel: cancel, toolSet: srv.Tools,
		pending: map[string]pendingRequest{}, inflight: map[string]inflight{}}
}

func idKey(id any) string {
	b, err := json.Marshal(id)
	if err != nil {
		return fmt.Sprint(id)
	}
	return string(b)
}

func (l *live) await(method string) (string, chan map[string]any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.nextID++
	id := fmt.Sprintf("sim-%d", l.nextID)
	ch := make(chan map[string]any, 1)
	l.pending[idKey(id)] = pendingRequest{method: method, reply: ch}
	return id, ch
}

func (l *live) deliver(id any, msg map[string]any) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p, ok := l.pending[idKey(id)]
	if !ok {
		return "", false
	}
	delete(l.pending, idKey(id))
	p.reply <- msg
	return p.method, true
}

func (l *live) track(id any, rec *Message, cancel context.CancelFunc) {
	l.mu.Lock()
	l.inflight[idKey(id)] = inflight{cancel: cancel, rec: rec}
	l.mu.Unlock()
}

func (l *live) untrack(id any) {
	l.mu.Lock()
	delete(l.inflight, idKey(id))
	l.mu.Unlock()
}

func (l *live) cancelRequest(id any) *Message {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, ok := l.inflight[idKey(id)]
	if !ok {
		return nil
	}
	delete(l.inflight, idKey(id))
	f.cancel()
	return f.rec
}

func (l *live) tools() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.toolSet
}

func (l *live) setTools(name string) {
	l.mu.Lock()
	l.toolSet = name
	l.mu.Unlock()
}

func (l *live) isEnded() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.ended
}

func pause(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func merged(a, b context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(a)
	stop := context.AfterFunc(b, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

func classify(msg map[string]any) string {
	_, hasID := msg["id"]
	_, hasMethod := msg["method"]
	_, hasResult := msg["result"]
	_, hasError := msg["error"]
	switch {
	case msg["jsonrpc"] != "2.0":
		return "invalid"
	case hasMethod:
		if _, isText := msg["method"].(string); !isText {
			return "invalid"
		}
		if hasResult || hasError {
			return "invalid"
		}
		if !hasID {
			return "notification"
		}
		if !validID(msg["id"]) {
			return "invalid"
		}
		return "request"
	case hasID && hasResult != hasError:
		return "response"
	}
	return "invalid"
}

func validID(id any) bool {
	switch x := id.(type) {
	case string:
		return true
	case json.Number:
		_, err := x.Int64()
		return err == nil
	}
	return false
}

func whyInvalid(msg map[string]any) string {
	_, hasID := msg["id"]
	_, hasMethod := msg["method"]
	_, hasResult := msg["result"]
	_, hasError := msg["error"]
	switch {
	case msg["jsonrpc"] != "2.0":
		return `jsonrpc must be "2.0"`
	case hasMethod && (hasResult || hasError):
		return "a message has method, or result or error, not both"
	case hasMethod:
		if _, isText := msg["method"].(string); !isText {
			return "method must be text"
		}
		return "a request's id must be text or a whole number"
	case hasID && hasResult && hasError:
		return "a response has result or error, not both"
	}
	return "the message is neither a request, a notification nor a response"
}

func (s *Sim) behaviour(srv *Server) (Behaviour, string) {
	if sc := s.scripts.lookup(srv.ID); sc != nil {
		return sc.Behaviour, sc.ID
	}
	return srv.Behaviour, ""
}

type acting struct {
	Behaviour
	script string
}

func (s *Sim) arrive(srv *Server, rec *Message, size int) acting {
	s.arrival.Lock()
	defer s.arrival.Unlock()
	b, script := s.behaviour(srv)
	s.journal.addMessage(rec, size)
	return acting{b, script}
}

func matchRule(rules []Rule, msg map[string]any) int {
	method, _ := msg["method"].(string)
	for i, r := range rules {
		if r.Method != method {
			continue
		}
		if r.HasParams && !Subset(r.Params, msg["params"]) {
			continue
		}
		return i
	}
	return -1
}

func answerOf(acts []Action) string {
	for _, a := range acts {
		switch a.Kind {
		case "result", "error", "hang", "close":
			return a.Kind
		}
	}
	return ""
}

func streams(r *Rule) bool {
	if r == nil {
		return false
	}
	return r.SSE || slices.ContainsFunc(r.Then, func(a Action) bool { return a.Kind == "notify" || a.Kind == "request" })
}

func (s *Sim) defaultAnswer(l *live, msg map[string]any, b acting) (map[string]any, bool) {
	method, _ := msg["method"].(string)
	srv := l.srv
	listOf := func(l []any) []any {
		if l == nil {
			return []any{}
		}
		return l
	}
	switch method {
	case "initialize":
		params, _ := msg["params"].(map[string]any)
		asked, _ := params["protocolVersion"].(string)
		version := latestVersion
		if slices.Contains(SupportedVersions, asked) {
			version = asked
		}
		caps := srv.Capabilities
		if caps == nil {
			caps = map[string]any{}
			if srv.ToolSets != nil {
				caps["tools"] = map[string]any{}
			}
			if srv.Resources != nil {
				caps["resources"] = map[string]any{}
			}
			if srv.Prompts != nil {
				caps["prompts"] = map[string]any{}
			}
		}
		res := map[string]any{"protocolVersion": version, "capabilities": caps, "serverInfo": srv.Info}
		if srv.Instructions != nil {
			res["instructions"] = *srv.Instructions
		}
		return res, true
	case "ping":
		return map[string]any{}, true
	case "tools/list":
		return map[string]any{"tools": listOf(b.ToolSets[l.tools()])}, true
	case "resources/list":
		return map[string]any{"resources": listOf(srv.Resources)}, true
	case "resources/templates/list":
		return map[string]any{"resourceTemplates": []any{}}, true
	case "prompts/list":
		return map[string]any{"prompts": listOf(srv.Prompts)}, true
	}
	return nil, false
}

func response(id any, key string, v any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, key: v}
}

func (s *Sim) answerPlain(ctx context.Context, out outbox, id any, key string, v any) error {
	r, err := render(response(id, key, v), nil)
	if err != nil {
		return err
	}
	return out.send(ctx, r)
}

func rpcError(code int, message string) map[string]any {
	return map[string]any{"code": code, "message": message}
}

type outcome struct {
	ended   bool
	stopped bool
}

func (s *Sim) answerOrLog(ctx context.Context, l *live, out outbox, id any, key string, v any) {
	if err := s.answerPlain(ctx, out, id, key, v); err != nil && ctx.Err() == nil {
		s.logf("session %s of server %s: answering failed: %v", l.id, l.srv.ID, err)
	}
}

func (s *Sim) request(ctx context.Context, l *live, msg map[string]any, rec *Message, b acting, out outbox) {
	method, _ := msg["method"].(string)
	id := msg["id"]
	if strings.HasPrefix(method, notifyPrefix) {
		s.journal.update(func() { rec.Unmatched = true })
		s.answerOrLog(ctx, l, out, id, "error", rpcError(-32600, method+" is a notification, so it is sent without an id"))
		return
	}
	i := matchRule(b.OnMessage, msg)
	s.journal.update(func() { rec.Rule, rec.Script = i, b.script })
	if i >= 0 {
		s.run(ctx, l, b.OnMessage[i].Then, map[string]any{"message": msg}, id, out)
		return
	}
	if res, known := s.defaultAnswer(l, msg, b); known {
		if method == "initialize" {
			s.negotiate(l, res)
		}
		s.answerOrLog(ctx, l, out, id, "result", res)
		return
	}
	s.journal.update(func() { rec.Unmatched = true })
	s.answerOrLog(ctx, l, out, id, "error", rpcError(-32601, "Method not found: "+method))
}

func (s *Sim) notification(l *live, msg map[string]any, rec *Message, b acting) {
	method, _ := msg["method"].(string)
	if method == "notifications/cancelled" {
		params, _ := msg["params"].(map[string]any)
		if target := l.cancelRequest(params["requestId"]); target != nil {
			s.journal.update(func() { target.Cancelled = true })
		}
	}
	i := matchRule(b.OnMessage, msg)
	s.journal.update(func() { rec.Rule, rec.Script = i, b.script })
	vars := map[string]any{"message": msg}
	if i >= 0 {
		if o := s.run(l.ctx, l, b.OnMessage[i].Then, vars, nil, l.bg); o.ended || o.stopped {
			return
		}
	}
	if method == "notifications/initialized" && len(b.OnInitialized) > 0 {
		s.run(l.ctx, l, b.OnInitialized, vars, nil, l.bg)
	}
}

func (s *Sim) responseIn(l *live, msg map[string]any, rec *Message) {
	method, ok := l.deliver(msg["id"], msg)
	s.journal.update(func() {
		rec.ReplyToMethod = method
		rec.Unmatched = !ok
	})
}

func (s *Sim) run(ctx context.Context, l *live, acts []Action, vars map[string]any, id any, out outbox) outcome {
	var o outcome
	if vars == nil {
		vars = map[string]any{}
	}
	sendMsg := func(m map[string]any) bool {
		r, err := render(m, vars)
		if err == nil {
			err = out.send(ctx, r)
		}
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, context.Canceled) {
				s.logf("session %s of server %s: sending a message failed: %v", l.id, l.srv.ID, err)
			}
			o.stopped = true
			return false
		}
		return true
	}
	for _, a := range acts {
		if ctx.Err() != nil {
			o.stopped = true
			return o
		}
		switch a.Kind {
		case "result":
			if msg, _ := vars["message"].(map[string]any); msg["method"] == "initialize" {
				var fills []int64
				if m, ok := expand(a.Value, vars, &fills).(map[string]any); ok {
					s.negotiate(l, m)
				}
			}
			if !sendMsg(response(id, "result", a.Value)) {
				return o
			}
		case "error":
			if !sendMsg(response(id, "error", a.Value)) {
				return o
			}
		case "notify", "request":
			m := a.Value.(map[string]any)
			msg := map[string]any{"jsonrpc": "2.0", "method": m["method"]}
			if p, has := m["params"]; has {
				msg["params"] = p
			}
			if a.Kind == "notify" {
				if !sendMsg(msg) {
					return o
				}
				continue
			}
			rid, ch := l.await(m["method"].(string))
			msg["id"] = rid
			if !sendMsg(msg) {
				return o
			}
			select {
			case reply := <-ch:
				vars["reply"] = reply
			case <-ctx.Done():
				o.stopped = true
				return o
			}
		case "tools":
			l.setTools(a.Set)
		case "delay":
			if !pause(ctx, a.Delay) {
				o.stopped = true
				return o
			}
		case "hang":
			<-ctx.Done()
			o.stopped = true
			return o
		case "raw", "stderr":
			ch := byte('o')
			if a.Kind == "stderr" {
				ch = 'e'
			}
			if err := out.line(ctx, ch, a.Text); err != nil {
				o.stopped = true
				return o
			}
		case "close":
			s.end(l, "server")
			o.ended = true
			return o
		}
	}
	return o
}

func (s *Sim) end(l *live, by string) {
	l.mu.Lock()
	if l.ended {
		l.mu.Unlock()
		return
	}
	l.ended = true
	l.mu.Unlock()
	if l.rec == nil {
		l.cancel()
		return
	}
	s.journal.update(func() {
		l.rec.Open = false
		if l.rec.ClosedBy == "" {
			l.rec.ClosedBy = by
		}
	})
	l.cancel()
	s.logf("session %s of server %s (%s) ended by the %s", l.id, l.srv.ID, l.transport, map[string]string{"server": "sim", "client": "client", "dropped": "connection dropping"}[by])
}

func (s *Sim) push(sc *Script) {
	for _, l := range s.liveOf(sc.Server) {
		go s.run(l.ctx, l, sc.Push, nil, nil, l.bg)
	}
}
