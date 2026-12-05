package simmail

import (
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	SimName     = "proctor-sim"
	Mode        = "mail"
	IdleTimeout = 5 * time.Minute
)

type Listener struct {
	Kind string
	Addr string
}

type Server struct {
	config    *Config
	store     *Store
	journal   *Journal
	faults    *Faults
	tls       *tls.Config
	hostname  string
	logger    *log.Logger
	version   string
	sessions  atomic.Uint64
	listeners []Listener
	now       func() time.Time
	conns     sync.Map
	closing   atomic.Bool
}

func New(config *Config, tlsConfig *tls.Config, hostname, version string, logger *log.Logger) (*Server, error) {
	now := time.Now
	store, err := NewStore(config, now())
	if err != nil {
		return nil, err
	}
	return &Server{config: config, store: store, journal: &Journal{}, faults: &Faults{}, tls: tlsConfig, hostname: hostname, logger: logger, version: version, now: now}, nil
}

func (s *Server) logf(format string, args ...any) {
	if s.logger != nil {
		s.logger.Printf(format, args...)
	}
}

func (s *Server) stamp() string {
	return s.now().UTC().Format(time.RFC3339Nano)
}

func (s *Server) authenticate(name string, password []byte) *User {
	u := s.config.User(name)
	if u == nil {
		subtle.ConstantTimeCompare(password, password)
		return nil
	}
	if subtle.ConstantTimeCompare(u.password, password) != 1 {
		return nil
	}
	return u
}

func (s *Server) Serve(kind string, ln net.Listener) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			if s.closing.Load() || errors.Is(err, net.ErrClosed) {
				return nil
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			return err
		}
		id := s.sessions.Add(1)
		s.conns.Store(id, c)
		go func() {
			defer s.conns.Delete(id)
			defer func() { _ = c.Close() }()
			switch kind {
			case "smtp":
				s.serveSMTP(id, c, false)
			case "smtps":
				s.serveSMTP(id, tls.Server(c, s.tls), true)
			case "imap":
				s.serveIMAP(id, c, false)
			case "imaps":
				s.serveIMAP(id, tls.Server(c, s.tls), true)
			}
		}()
	}
}

func (s *Server) AddListener(kind string, ln net.Listener) {
	s.listeners = append(s.listeners, Listener{Kind: kind, Addr: ln.Addr().String()})
}

func (s *Server) CloseAll() {
	s.closing.Store(true)
	s.conns.Range(func(_, v any) bool {
		_ = v.(net.Conn).Close()
		return true
	})
}

func (s *Server) Janitor(stop <-chan struct{}) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			for _, id := range s.store.Expire(s.now()) {
				s.logf("seed %s expired; its messages were removed", id)
			}
		}
	}
}

func handshakeError(err error) string {
	msg := err.Error()
	if strings.Contains(msg, "unknown certificate authority") || strings.Contains(msg, "bad certificate") || strings.Contains(msg, "certificate unknown") {
		return msg + "; the client doesn't trust the sim's CA: give it the --ca-out file (SSL_CERT_FILE, REQUESTS_CA_BUNDLE, NODE_EXTRA_CA_CERTS or the client's own option)"
	}
	return msg
}
