package simhttp

import (
	"bytes"
	"context"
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
)

const HandshakeTimeout = 10 * time.Second

func isUpgrade(r *http.Request) bool {
	return r.Header.Get("Upgrade") != "" && strings.Contains(strings.ToLower(strings.Join(r.Header.Values("Connection"), ",")), "upgrade")
}

func (s *Server) tunnel(w http.ResponseWriter, r *http.Request, h InterceptHost, cfg *tls.Config) {
	body := readBody(r.Body)
	e := s.routes.entry(r, TunnelRoute, nil, body)
	s.journal.add(e)
	line := fmt.Sprintf("CONNECT %s -> %s", r.Host, TunnelRoute)
	hj, ok := w.(http.Hijacker)
	if !ok {
		s.journal.answered(e, http.StatusInternalServerError, nil)
		s.logf("%s 500 (the connection can't be taken over)", line)
		http.Error(w, SimName+": the connection can't carry a tunnel", http.StatusInternalServerError)
		return
	}
	conn, brw, err := hj.Hijack()
	if err != nil {
		s.journal.answered(e, 0, nil)
		s.logf("%s (no answer: %v)", line, err)
		return
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Time{})
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
		s.journal.answered(e, 0, nil)
		s.logf("%s (no answer: %v)", line, err)
		return
	}
	s.journal.answered(e, http.StatusOK, nil)
	s.logf("%s 200", line)
	raw := conn
	if n := brw.Reader.Buffered(); n > 0 {
		early, _ := brw.Peek(n)
		raw = &prefixConn{Conn: conn, r: io.MultiReader(bytes.NewReader(append([]byte(nil), early...)), conn)}
	}
	tc := tls.Server(raw, cfg)
	_ = tc.SetDeadline(time.Now().Add(HandshakeTimeout))
	if err := tc.HandshakeContext(r.Context()); err != nil {
		if r.Context().Err() != nil {
			s.logf("%s: the sim stopped before the TLS handshake ended", line)
			return
		}
		s.logf("%s: the TLS handshake failed: %v; the client must trust the CA in the sim's --ca-out file", line, err)
		return
	}
	_ = tc.SetDeadline(time.Time{})
	ln := &oneConn{c: tc, done: make(chan struct{})}
	inner := &http.Server{
		Handler:           http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { s.serveTunneled(w, req, h) }),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		TLSNextProto:      map[string]func(*http.Server, *tls.Conn, http.Handler){},
		BaseContext:       func(net.Listener) context.Context { return r.Context() },
		ErrorLog:          log.New(io.Discard, "", 0),
		ConnState: func(_ net.Conn, st http.ConnState) {
			if st == http.StateClosed || st == http.StateHijacked {
				_ = ln.Close()
			}
		},
	}
	stop := context.AfterFunc(r.Context(), func() { _ = inner.Close() })
	defer stop()
	_ = inner.Serve(ln)
}

func (s *Server) serveTunneled(w http.ResponseWriter, r *http.Request, h InterceptHost) {
	if got := HostName(r.Host); got != h.Name {
		body := readBody(r.Body)
		e := s.routes.entry(r, "", nil, body)
		s.journal.add(e)
		s.journal.answered(e, http.StatusMisdirectedRequest, nil)
		s.logf("%s https://%s%s -> (misdirected) 421: the tunnel was opened for %s", r.Method, r.Host, r.URL.EscapedPath(), h)
		s.routes.base(w.Header(), r)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Proctor-Sim", "misdirected")
		w.WriteHeader(http.StatusMisdirectedRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf("%s: this tunnel was opened for %s, and the request names host %s", SimName, h, r.Host)})
		return
	}
	s.serveApp(w, r, h.String())
}

type prefixConn struct {
	net.Conn
	r io.Reader
}

func (c *prefixConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func (c *prefixConn) NetConn() net.Conn { return c.Conn }

type oneConn struct {
	mu   sync.Mutex
	c    net.Conn
	addr net.Addr
	done chan struct{}
	once sync.Once
}

func (l *oneConn) Accept() (net.Conn, error) {
	l.mu.Lock()
	c := l.c
	l.c = nil
	if c != nil {
		l.addr = c.LocalAddr()
	}
	l.mu.Unlock()
	if c != nil {
		return c, nil
	}
	<-l.done
	return nil, net.ErrClosed
}

func (l *oneConn) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *oneConn) Addr() net.Addr {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.addr == nil && l.c != nil {
		return l.c.LocalAddr()
	}
	return l.addr
}
