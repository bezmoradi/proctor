package simoidc

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/fakerec"
	"github.com/bezmoradi/proctor/protocol/redact"
)

const (
	SimName       = "proctor-sim"
	Mode          = "oidc"
	ControlRoot   = "__proctor"
	ControlPrefix = "/" + ControlRoot + "/"
	RoutesPath    = ControlPrefix + "routes"
	ReceivedPath  = ControlPrefix + "received"
	LoginsPath    = ControlPrefix + "logins"
	ResetPath     = ControlPrefix + "reset"
	maxControlIn  = 1 << 20
)

const (
	EndpointDiscovery  = "discovery"
	EndpointJWKS       = "jwks"
	EndpointAuthorize  = "authorize"
	EndpointToken      = "token"
	EndpointUserinfo   = "userinfo"
	EndpointIntrospect = "introspect"
	EndpointRevoke     = "revoke"
	EndpointEndSession = "end_session"
)

type endpoint struct {
	ID      string
	Path    string
	Methods []string
	CORS    bool
}

var Endpoints = []endpoint{
	{EndpointDiscovery, "/.well-known/openid-configuration", []string{"GET", "HEAD"}, true},
	{EndpointJWKS, "/jwks", []string{"GET", "HEAD"}, true},
	{EndpointAuthorize, "/authorize", []string{"GET", "POST"}, false},
	{EndpointToken, "/token", []string{"POST"}, true},
	{EndpointUserinfo, "/userinfo", []string{"GET", "POST"}, true},
	{EndpointIntrospect, "/introspect", []string{"POST"}, true},
	{EndpointRevoke, "/revoke", []string{"POST"}, true},
	{EndpointEndSession, "/end_session", []string{"GET", "POST"}, false},
}

func EndpointIDs() []string {
	out := make([]string, len(Endpoints))
	for i, e := range Endpoints {
		out[i] = e.ID
	}
	return out
}

type Server struct {
	Issuer     string
	issuerPath string
	config     *Config
	signer     *Signer
	journal    *Journal
	logins     *Logins
	store      *Store
	logger     *log.Logger
	version    string
	now        func() time.Time
}

func New(config *Config, signer *Signer, issuer, version string, logger *log.Logger) (*Server, error) {
	u, err := url.Parse(issuer)
	if err != nil {
		return nil, err
	}
	return &Server{Issuer: issuer, issuerPath: strings.TrimSuffix(u.EscapedPath(), "/"), config: config, signer: signer, journal: &Journal{}, logins: &Logins{}, store: &Store{}, logger: logger, version: version, now: time.Now}, nil
}

func CheckIssuer(issuer string, tls bool) string {
	u, err := url.Parse(issuer)
	switch {
	case err != nil:
		return "is not a URL"
	case u.Scheme != "http" && u.Scheme != "https":
		return "must be an http or https URL"
	case tls && u.Scheme != "https":
		return "must be https://, since the sim serves TLS"
	case !tls && u.Scheme != "http":
		return "must be http://, since the sim serves plain HTTP; start it with --tls-name or --cert for https://"
	case u.Host == "" || u.Hostname() == "":
		return "has no host"
	case u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || strings.Contains(issuer, "#"):
		return "can't hold credentials, a query or a fragment (OpenID Connect Discovery)"
	case strings.HasSuffix(issuer, "/"):
		return "can't end in /, since the sim compares it exactly with what tokens hold"
	case u.Path == "/"+ControlRoot || strings.HasPrefix(u.Path, ControlPrefix):
		return "can't be under /" + ControlRoot + "/"
	}
	return ""
}

func (s *Server) logf(format string, args ...any) {
	if s.logger != nil {
		s.logger.Printf(format, args...)
	}
}

func (s *Server) endpointURL(id string) string {
	for _, e := range Endpoints {
		if e.ID == id {
			return s.Issuer + e.Path
		}
	}
	return ""
}

func (s *Server) match(path string) *endpoint {
	for i := range Endpoints {
		e := &Endpoints[i]
		if path == s.issuerPath+e.Path {
			return e
		}
		if e.ID == EndpointDiscovery && path == "/.well-known/oauth-authorization-server"+s.issuerPath {
			return e
		}
	}
	return nil
}

type exchange struct {
	w       http.ResponseWriter
	r       *http.Request
	body    body
	status  int
	errCode string
	client  string
	user    string
	login   string
	note    string
}

func (x *exchange) header() http.Header { return x.w.Header() }

func (x *exchange) json(status int, v any) {
	h := x.w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	h.Set("Pragma", "no-cache")
	x.status = status
	x.w.WriteHeader(status)
	b, _ := compact(v)
	_, _ = x.w.Write(append(b, '\n'))
}

func (x *exchange) oauthError(status int, code, description string) {
	x.errCode = code
	body := map[string]any{"error": code}
	if description != "" {
		body["error_description"] = description
	}
	x.json(status, body)
}

func (x *exchange) redirect(location string) {
	h := x.w.Header()
	h.Set("Location", location)
	h.Set("Cache-Control", "no-store")
	x.status = http.StatusFound
	x.w.WriteHeader(http.StatusFound)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/"+ControlRoot || strings.HasPrefix(r.URL.Path, ControlPrefix) {
		s.control(w, r)
		return
	}
	ep := s.match(r.URL.EscapedPath())
	x := &exchange{w: w, r: r, body: readBody(r)}
	id := ""
	if ep != nil {
		id = ep.ID
	}
	e := s.config.entry(r, id, x.body)
	seq := s.journal.add(e)
	switch {
	case ep == nil:
		w.Header().Set("X-Proctor-Sim", "unmatched")
		x.json(http.StatusNotFound, map[string]any{"error": "not_found", "error_description": fmt.Sprintf("%s has no endpoint %s; its discovery document is %s/.well-known/openid-configuration", SimName, r.URL.EscapedPath(), s.Issuer)})
	case r.Method == http.MethodOptions && ep.CORS && r.Header.Get("Origin") != "" && r.Header.Get("Access-Control-Request-Method") != "":
		s.preflight(x, ep)
	case !slices.Contains(ep.Methods, r.Method):
		w.Header().Set("Allow", strings.Join(ep.Methods, ", "))
		x.oauthError(http.StatusMethodNotAllowed, "invalid_request", fmt.Sprintf("%s takes %s", ep.ID, strings.Join(ep.Methods, " or ")))
	case x.body.tooLarge:
		x.oauthError(http.StatusRequestEntityTooLarge, "invalid_request", fmt.Sprintf("the body is larger than %d bytes", MaxBodyRead))
	default:
		if ep.CORS {
			s.cors(x)
		}
		s.serve(ep.ID, x)
	}
	s.journal.answered(e, x)
	name := id
	if name == "" {
		name = "(unmatched)"
	}
	line := fmt.Sprintf("#%d %s %s %s -> %d", seq, r.Method, r.URL.EscapedPath(), name, x.status)
	if x.errCode != "" {
		line += " " + x.errCode
	}
	if x.client != "" {
		line += " client " + x.client
	}
	if x.user != "" {
		line += " user " + x.user
	}
	if x.login != "" {
		line += " (login " + x.login + ")"
	}
	if x.note != "" {
		line += ": " + x.note
	}
	s.logf("%s", line)
}

func (s *Server) allowedOrigin(origin string) bool {
	o, err := url.Parse(origin)
	if err != nil || o.Host == "" || o.Path != "" || o.RawQuery != "" {
		return false
	}
	for _, c := range s.config.Clients {
		for _, ru := range append(append([]string(nil), c.RedirectURIs...), c.PostLogoutRedirectURIs...) {
			u, err := url.Parse(ru)
			if err != nil || u.Scheme != o.Scheme {
				continue
			}
			if strings.EqualFold(u.Host, o.Host) || (o.Scheme == "http" && IsLoopbackHost(u.Hostname()) && strings.EqualFold(u.Hostname(), o.Hostname())) {
				return true
			}
		}
	}
	return false
}

func (s *Server) cors(x *exchange) {
	origin := x.r.Header.Get("Origin")
	if origin == "" {
		return
	}
	h := x.header()
	h.Add("Vary", "Origin")
	if s.allowedOrigin(origin) {
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Expose-Headers", "WWW-Authenticate")
	}
}

var preflightHeaders = []string{"accept", "authorization", "content-type"}

func (s *Server) preflight(x *exchange, ep *endpoint) {
	origin := x.r.Header.Get("Origin")
	method := x.r.Header.Get("Access-Control-Request-Method")
	h := x.header()
	h.Add("Vary", "Origin")
	refuse := func(name, before, value, after string) {
		why := before + value + after
		h.Set("X-Proctor-Sim", "cors")
		x.note = why
		if s.config.redactHeaders[name] {
			x.note = before + redact.Mark + after
		}
		x.status = http.StatusForbidden
		x.w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(x.w, why+"\n")
	}
	if !s.allowedOrigin(origin) {
		refuse("origin", "origin ", origin, " is not the origin of any client's redirect URI")
		return
	}
	if !slices.Contains(ep.Methods, method) {
		refuse("access-control-request-method", ep.ID+" takes "+strings.Join(ep.Methods, " or ")+", not ", method, "")
		return
	}
	for name := range strings.SplitSeq(x.r.Header.Get("Access-Control-Request-Headers"), ",") {
		name = strings.ToLower(strings.TrimSpace(name))
		if name != "" && !slices.Contains(preflightHeaders, name) {
			refuse("access-control-request-headers", "request header ", name, " is not one of "+strings.Join(preflightHeaders, ", "))
			return
		}
	}
	h.Set("Access-Control-Allow-Origin", origin)
	h.Set("Access-Control-Allow-Methods", strings.Join(ep.Methods, ", "))
	h.Set("Access-Control-Allow-Headers", strings.Join(preflightHeaders, ", "))
	h.Set("Access-Control-Max-Age", "600")
	x.status = http.StatusNoContent
	x.w.WriteHeader(http.StatusNoContent)
}

type controlError struct {
	Error string     `json:"error"`
	Code  string     `json:"code,omitempty"`
	Login *LoginInfo `json:"login,omitempty"`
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
	case p == LoginsPath:
		switch {
		case read:
			writeJSON(w, http.StatusOK, map[string]any{"logins": s.logins.list()})
		case r.Method == http.MethodPost:
			s.addLogin(w, r)
		default:
			notAllowed(w, "GET, HEAD, POST")
		}
	case strings.HasPrefix(p, LoginsPath+"/") && !strings.Contains(strings.TrimPrefix(p, LoginsPath+"/"), "/"):
		if r.Method != http.MethodDelete {
			notAllowed(w, "DELETE")
			return
		}
		id := strings.TrimPrefix(p, LoginsPath+"/")
		if removed, expired := s.logins.remove(id); !removed {
			status, message, code := expired.Missing("login", id)
			writeJSON(w, status, controlError{Error: message, Code: code})
			return
		}
		s.logf("login %s deleted", id)
		w.WriteHeader(http.StatusNoContent)
	case p == ResetPath:
		if r.Method != http.MethodPost {
			notAllowed(w, "POST")
			return
		}
		s.journal.reset()
		s.logins.reset()
		s.store.reset()
		s.logf("reset: the request log, the logins, and every code and token were cleared (seq continues after %d; the signing key stays)", s.journal.last())
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSON(w, http.StatusNotFound, controlError{Error: fmt.Sprintf("%s has no control endpoint %s; it has %s, %s, %s and %s", SimName, p, RoutesPath, ReceivedPath, LoginsPath, ResetPath), Code: "unknown_endpoint"})
	}
}

type routeInfo struct {
	ID      string   `json:"id"`
	Methods []string `json:"methods"`
	Path    string   `json:"path"`
}

func (s *Server) listRoutes(w http.ResponseWriter, fwd bool) {
	list := make([]routeInfo, 0, len(Endpoints))
	for _, e := range Endpoints {
		list = append(list, routeInfo{ID: e.ID, Methods: e.Methods, Path: s.issuerPath + e.Path})
	}
	clients := make([]string, 0, len(s.config.Clients))
	for _, c := range s.config.Clients {
		clients = append(clients, c.ID)
	}
	users := make([]string, 0, len(s.config.Users))
	for _, u := range s.config.Users {
		users = append(users, u.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"sim": SimName, "mode": Mode, "version": s.version, "sha256": s.config.SHA256, "issuer": s.Issuer, "kid": s.signer.Kid, "routes": list, "clients": clients, "users": users, "forwarded": fwd})
}

func (s *Server) received(w http.ResponseWriter, r *http.Request) {
	sc, err := fakerec.ScopeFromValues(r.URL.Query())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, controlError{Error: err.Error(), Code: "bad_query"})
		return
	}
	if v, ok := sc.Where.Exact("$.endpoint"); ok {
		if id, isText := v.(string); isText && id != "" && !slices.Contains(EndpointIDs(), id) {
			writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("endpoint %q is not one of the sim's endpoints: %s", id, strings.Join(EndpointIDs(), ", ")), Code: "unknown_route"})
			return
		}
	}
	if v, ok := sc.Where.Exact("$.client"); ok {
		if id, isText := v.(string); isText && id != "" && s.config.Client(id) == nil {
			writeJSON(w, http.StatusBadRequest, controlError{Error: fmt.Sprintf("client %q is not in the sim's configuration %s", id, s.config.Path), Code: "unknown_client"})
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

func (s *Server) addLogin(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(io.LimitReader(r.Body, maxControlIn+1))
	if err != nil || len(b) > maxControlIn {
		writeJSON(w, http.StatusBadRequest, controlError{Error: "the login must be a JSON object of at most 1 MiB", Code: "bad_request"})
		return
	}
	l, ttl, refusal := s.config.ParseLogin(b)
	if refusal != nil {
		writeJSON(w, refusal.Status, controlError{Error: refusal.Msg, Code: refusal.Code})
		return
	}
	if conflict := s.logins.add(l, ttl); conflict != nil {
		info := conflict.info()
		writeJSON(w, http.StatusConflict, controlError{Error: fmt.Sprintf("client %s already has the active login %s, which expires at %s; a client takes one login at a time", l.Client, conflict.ID, info.ExpiresAt), Code: "conflict", Login: &info})
		return
	}
	info := l.info()
	s.logf("login %s set on client %s (%s, until %s)", l.ID, l.Client, l.describe(), info.ExpiresAt)
	writeJSON(w, http.StatusCreated, map[string]any{"id": l.ID, "client": l.Client, "expires_at": info.ExpiresAt, "last_seq": s.journal.last()})
}

func (s *Server) serve(id string, x *exchange) {
	switch id {
	case EndpointDiscovery:
		s.discovery(x)
	case EndpointJWKS:
		s.jwks(x)
	case EndpointAuthorize:
		s.authorize(x)
	case EndpointToken:
		s.token(x)
	case EndpointUserinfo:
		s.userinfo(x)
	case EndpointIntrospect:
		s.introspect(x)
	case EndpointRevoke:
		s.revoke(x)
	case EndpointEndSession:
		s.endSession(x)
	}
}

func forwarded(r *http.Request) bool {
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Via"} {
		if r.Header.Get(h) != "" {
			return true
		}
	}
	return false
}
