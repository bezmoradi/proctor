package mcp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/onejson"
)

type session struct {
	endpoint string
	auth     string
	headers  map[string]string
	id       string
	version  string

	mu     sync.Mutex
	nextID int
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type answer struct {
	method        string
	status        int
	contentType   string
	sessionID     string
	header        http.Header
	sent          []byte
	raw           []byte
	response      *rpcMessage
	notifications []any
	dropped       int
	declined      []string
}

func (s *session) next() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	return s.nextID
}

func (d *Driver) newRequest(ctx context.Context, s *session, method string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range s.headers {
		req.Header.Set(k, v)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("User-Agent", d.userAgent)
	if s.auth != "" {
		req.Header.Set("Authorization", s.auth)
	}
	if s.id != "" {
		req.Header.Set("Mcp-Session-Id", s.id)
	}
	if s.version != "" {
		req.Header.Set("MCP-Protocol-Version", s.version)
	}
	return req, nil
}

func (d *Driver) send(ctx context.Context, s *session, method string, params any) (answer, error) {
	id := s.next()
	msg := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	body, err := json.Marshal(msg)
	if err != nil {
		return answer{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: %v", method, err)
	}
	a := answer{method: method, sent: body}
	resp, err := d.post(ctx, s, method, body)
	if err != nil {
		return a, err
	}
	defer resp.Body.Close()
	a.status = resp.StatusCode
	a.contentType, _, _ = mime.ParseMediaType(resp.Header.Get("Content-Type"))
	a.sessionID = resp.Header.Get("Mcp-Session-Id")
	a.header = resp.Header
	want, _ := json.Marshal(id)
	if a.contentType == "text/event-stream" && resp.StatusCode == http.StatusOK {
		err = d.readEvents(ctx, s, resp.Body, want, &a)
		return a, err
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxAnswer+1))
	if err != nil {
		return a, protocol.Errorf(readCause(ctx, err), "%s: reading the answer: %v", method, err)
	}
	if len(data) > MaxAnswer {
		return a, protocol.Errorf(protocol.CauseResponseTooLarge, "%s: the answer is over %d bytes", method, MaxAnswer)
	}
	a.raw = data
	if a.contentType != "application/json" || resp.StatusCode != http.StatusOK {
		var m rpcMessage
		if onejson.Unmarshal(data, &m) == nil && m.Error != nil && answers(m.ID, want) {
			a.response = &m
		}
		return a, nil
	}
	m, err := pick(data, want)
	if err != nil {
		return a, protocol.Errorf(protocol.CauseUnreadableResponse, "%s: the server answered status 200 with application/json that %v", method, err)
	}
	a.response = m
	return a, nil
}

func (d *Driver) post(ctx context.Context, s *session, method string, body []byte) (*http.Response, error) {
	req, err := d.newRequest(ctx, s, http.MethodPost, body)
	if err != nil {
		return nil, protocol.Errorf(protocol.CauseInvalidRequest, "%s: %v", method, err)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, protocol.Errorf(protocol.CauseTimeout, "%s: no answer from %s before the step's deadline", method, s.endpoint)
		}
		return nil, protocol.Errorf(protocol.CauseUnreachable, "%s: %s: %v%s", method, s.endpoint, withoutURL(err), tlsHint(err))
	}
	return resp, nil
}

func pick(data []byte, want []byte) (*rpcMessage, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var list []rpcMessage
		if err := onejson.Unmarshal(trimmed, &list); err != nil {
			return nil, fmt.Errorf("isn't JSON-RPC: %v", err)
		}
		for i := range list {
			if bytes.Equal(bytes.TrimSpace(list[i].ID), want) && (list[i].Result != nil || list[i].Error != nil) {
				return &list[i], nil
			}
		}
		return nil, fmt.Errorf("holds no answer with the request's id %s", want)
	}
	var m rpcMessage
	if err := onejson.Unmarshal(trimmed, &m); err != nil {
		return nil, fmt.Errorf("isn't JSON-RPC: %v", err)
	}
	switch {
	case m.Result == nil && m.Error == nil:
		return nil, errors.New("is neither a result nor an error")
	case m.Error != nil && answers(m.ID, want):
	case len(bytes.TrimSpace(m.ID)) == 0:
		return nil, fmt.Errorf("holds a result without an id, where the request's id is %s", want)
	case !bytes.Equal(bytes.TrimSpace(m.ID), want):
		return nil, fmt.Errorf("answers id %s, not the request's id %s", bytes.TrimSpace(m.ID), want)
	}
	return &m, nil
}

func (d *Driver) readEvents(ctx context.Context, s *session, body io.Reader, want []byte, a *answer) error {
	counter := &countingReader{r: body}
	sc := bufio.NewScanner(counter)
	sc.Buffer(make([]byte, 64<<10), MaxAnswer)
	var data []string
	var kept bytes.Buffer
	dispatch := func() error {
		if len(data) == 0 {
			return nil
		}
		text := strings.Join(data, "\n")
		data = nil
		if kept.Len() < ExcerptBytes {
			kept.WriteString(text)
			kept.WriteByte('\n')
		}
		var m rpcMessage
		if err := onejson.Unmarshal([]byte(text), &m); err != nil {
			return protocol.Errorf(protocol.CauseUnreadableResponse, "%s: an event on the server's stream isn't JSON-RPC: %v", a.method, err)
		}
		switch {
		case m.Method != "" && len(m.ID) > 0:
			a.declined = append(a.declined, m.Method)
			d.reply(ctx, s, m)
		case m.Method != "":
			if len(a.notifications) >= MaxNotifications {
				a.dropped++
				return nil
			}
			n := map[string]any{"method": m.Method}
			if len(m.Params) > 0 {
				var params any
				if json.Unmarshal(m.Params, &params) == nil {
					n["params"] = params
				}
			}
			a.notifications = append(a.notifications, n)
		case m.Error != nil && answers(m.ID, want), m.Result != nil && bytes.Equal(bytes.TrimSpace(m.ID), want):
			a.response = &m
		}
		return nil
	}
	for a.response == nil && sc.Scan() {
		line := strings.TrimSuffix(sc.Text(), "\r")
		switch {
		case line == "":
			if err := dispatch(); err != nil {
				return err
			}
		case strings.HasPrefix(line, ":"):
		case line == "data":
			data = append(data, "")
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
		if counter.n > MaxAnswer {
			return protocol.Errorf(protocol.CauseResponseTooLarge, "%s: the server's event stream passed %d bytes before it answered", a.method, MaxAnswer)
		}
	}
	a.raw = kept.Bytes()
	if a.response == nil && sc.Err() == nil {
		if err := dispatch(); err != nil {
			return err
		}
	}
	if a.response != nil {
		return nil
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return protocol.Errorf(protocol.CauseResponseTooLarge, "%s: a line of the server's event stream is over %d bytes", a.method, MaxAnswer)
		}
		return protocol.Errorf(readCause(ctx, err), "%s: reading the server's event stream: %v", a.method, err)
	}
	return protocol.Errorf(protocol.CauseUnreadableResponse, "%s: the server ended its event stream without answering the request; the driver doesn't resume a stream", a.method)
}

func (d *Driver) reply(ctx context.Context, s *session, m rpcMessage) {
	out := map[string]any{"jsonrpc": "2.0", "id": m.ID}
	if m.Method == "ping" {
		out["result"] = map[string]any{}
	} else {
		out["error"] = map[string]any{"code": -32601, "message": fmt.Sprintf("%s declares no client capabilities, so it doesn't answer %s", clientName, m.Method)}
	}
	body, err := json.Marshal(out)
	if err != nil {
		return
	}
	resp, err := d.post(ctx, s, "the answer to "+m.Method, body)
	if err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
	}
}

func (d *Driver) notify(ctx context.Context, s *session, method string) (int, []byte, error) {
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
	if err != nil {
		return 0, nil, protocol.Errorf(protocol.CauseInvalidRequest, "%s: %v", method, err)
	}
	resp, err := d.post(ctx, s, method, body)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, ExcerptBytes))
	return resp.StatusCode, data, nil
}

func (d *Driver) end(ctx context.Context, s *session) {
	if s.id == "" {
		return
	}
	req, err := d.newRequest(ctx, s, http.MethodDelete, nil)
	if err != nil {
		return
	}
	if resp, err := d.client.Do(req); err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
	}
}

func answers(id json.RawMessage, want []byte) bool {
	got := bytes.TrimSpace(id)
	return len(got) == 0 || bytes.Equal(got, []byte("null")) || bytes.Equal(got, want)
}

type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

func readCause(ctx context.Context, err error) string {
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		return protocol.CauseTimeout
	}
	return protocol.CauseUnreadableResponse
}

func withoutURL(err error) string {
	var ue interface{ Unwrap() error }
	if errors.As(err, &ue) {
		if inner := ue.Unwrap(); inner != nil {
			return inner.Error()
		}
	}
	return err.Error()
}

func tlsHint(err error) string {
	var unknown x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var host x509.HostnameError
	var verify *tls.CertificateVerificationError
	switch {
	case errors.As(err, &host):
		return "; the certificate doesn't hold the host name base_url names"
	case errors.As(err, &unknown), errors.As(err, &invalid), errors.As(err, &verify):
		return "; set ca_bundle in the binding to the CA certificate that signs the server's certificate"
	}
	return ""
}
