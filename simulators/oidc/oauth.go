package simoidc

import (
	"crypto/subtle"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
)

const (
	MaxNonce = 2048
	MaxState = 2048
	realm    = `Bearer realm="` + SimName + `"`
)

var (
	challengeRE = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	verifierRE  = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)

var standardScopes = []string{"openid", "profile", "email", "address", "phone", "offline_access"}

const authTimeClaim = "auth_time"

var idTokenClaims = []string{"sub", "iss", "aud", "exp", "iat", authTimeClaim, "nonce", "azp", "at_hash", "sid"}

func (s *Server) discovery(x *exchange) {
	scopes := map[string]bool{}
	open := false
	for _, c := range s.config.Clients {
		if c.Scopes == nil {
			open = true
		}
		for _, sc := range c.Scopes {
			scopes[sc] = true
		}
	}
	if open {
		for _, sc := range standardScopes {
			scopes[sc] = true
		}
	}
	claims := map[string]bool{}
	for _, c := range idTokenClaims {
		if c != authTimeClaim || s.config.AuthTime {
			claims[c] = true
		}
	}
	for _, u := range s.config.Users {
		for k := range u.Claims {
			claims[k] = true
		}
	}
	auth := []string{"client_secret_basic", "client_secret_post", "none"}
	x.json(http.StatusOK, map[string]any{
		"issuer":                                         s.Issuer,
		"authorization_endpoint":                         s.endpointURL(EndpointAuthorize),
		"token_endpoint":                                 s.endpointURL(EndpointToken),
		"userinfo_endpoint":                              s.endpointURL(EndpointUserinfo),
		"jwks_uri":                                       s.endpointURL(EndpointJWKS),
		"end_session_endpoint":                           s.endpointURL(EndpointEndSession),
		"introspection_endpoint":                         s.endpointURL(EndpointIntrospect),
		"revocation_endpoint":                            s.endpointURL(EndpointRevoke),
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{GrantCode, GrantRefresh, GrantClientCredentials},
		"subject_types_supported":                        []string{"public"},
		"id_token_signing_alg_values_supported":          []string{"RS256"},
		"token_endpoint_auth_methods_supported":          auth,
		"introspection_endpoint_auth_methods_supported":  []string{"client_secret_basic", "client_secret_post"},
		"revocation_endpoint_auth_methods_supported":     auth,
		"code_challenge_methods_supported":               []string{"S256"},
		"scopes_supported":                               sortedSet(scopes),
		"claims_supported":                               sortedSet(claims),
		"authorization_response_iss_parameter_supported": true,
		"claims_parameter_supported":                     false,
		"request_parameter_supported":                    false,
		"request_uri_parameter_supported":                false,
	})
}

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *Server) jwks(x *exchange) {
	x.json(http.StatusOK, s.signer.JWKS())
}

func duplicated(v url.Values) string {
	names := make([]string, 0, len(v))
	for k, vals := range v {
		if len(vals) > 1 {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

func (x *exchange) page(code, description string) {
	x.header().Set("X-Proctor-Sim", "refused")
	x.oauthError(http.StatusBadRequest, code, description)
}

func (x *exchange) frontParams() (url.Values, bool) {
	if x.r.Method != http.MethodPost {
		return x.r.URL.Query(), true
	}
	if !x.body.isForm || x.body.formErr {
		x.page("invalid_request", "a POST must send its parameters as a form (application/x-www-form-urlencoded)")
		return nil, false
	}
	return x.body.form, true
}

func (x *exchange) backForm() (url.Values, bool) {
	switch {
	case len(x.r.URL.Query()) > 0:
		x.oauthError(http.StatusBadRequest, "invalid_request", "parameters go in the form body, never in the query, where logs keep them")
	case !x.body.isForm:
		x.oauthError(http.StatusBadRequest, "invalid_request", "the body must be a form (Content-Type: application/x-www-form-urlencoded)")
	case x.body.formErr:
		x.oauthError(http.StatusBadRequest, "invalid_request", "the form body doesn't parse")
	default:
		if dup := duplicated(x.body.form); dup != "" {
			x.oauthError(http.StatusBadRequest, "invalid_request", fmt.Sprintf("parameter %s is given more than once", dup))
			return nil, false
		}
		return x.body.form, true
	}
	return nil, false
}

func withParams(uri string, params [][2]string) string {
	u, err := url.Parse(uri)
	if err != nil {
		return uri
	}
	q := u.Query()
	for _, p := range params {
		if p[1] != "" {
			q.Set(p[0], p[1])
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func (s *Server) authorize(x *exchange) {
	p, ok := x.frontParams()
	if !ok {
		return
	}
	if dup := duplicated(p); dup != "" {
		x.page("invalid_request", fmt.Sprintf("parameter %s is given more than once", dup))
		return
	}
	clientID := p.Get("client_id")
	x.client = clientID
	if clientID == "" {
		x.page("invalid_request", "client_id is missing")
		return
	}
	cl := s.config.Client(clientID)
	if cl == nil {
		x.page("invalid_client", fmt.Sprintf("client %s is not in the sim's configuration", clientID))
		return
	}
	redirectURI := p.Get("redirect_uri")
	if redirectURI == "" {
		x.page("invalid_request", "redirect_uri is missing; OpenID Connect requires it")
		return
	}
	registered := false
	for _, r := range cl.RedirectURIs {
		registered = registered || RedirectMatches(r, redirectURI)
	}
	if !registered {
		x.page("invalid_request", fmt.Sprintf("redirect_uri %s is not registered for client %s, so the sim doesn't redirect to it", redirectURI, cl.ID))
		return
	}
	state := p.Get("state")
	fail := func(code, description string) {
		x.errCode = code
		x.redirect(withParams(redirectURI, [][2]string{{"error", code}, {"error_description", description}, {"state", state}, {"iss", s.Issuer}}))
	}
	scopes := strings.Fields(p.Get("scope"))
	prompts := strings.Fields(p.Get("prompt"))
	challenge, method := p.Get("code_challenge"), p.Get("code_challenge_method")
	switch {
	case len(state) > MaxState:
		fail("invalid_request", fmt.Sprintf("state is longer than %d characters", MaxState))
	case p.Has("request"):
		fail("request_not_supported", "request objects aren't supported")
	case p.Has("request_uri"):
		fail("request_uri_not_supported", "request_uri isn't supported")
	case p.Get("response_type") == "":
		fail("invalid_request", "response_type is missing")
	case p.Get("response_type") != "code":
		fail("unsupported_response_type", "response_type must be code: the sim supports the authorization code flow only")
	case p.Get("response_mode") != "" && p.Get("response_mode") != "query":
		fail("invalid_request", "response_mode must be query")
	case slices.Contains(prompts, "none") && len(prompts) > 1:
		fail("invalid_request", "prompt none can't come with other values")
	case cl.Scopes != nil && !allIn(scopes, cl.Scopes):
		fail("invalid_scope", fmt.Sprintf("client %s may ask only for %s", cl.ID, strings.Join(cl.Scopes, " ")))
	case method != "" && method != "S256":
		fail("invalid_request", "code_challenge_method must be S256; plain isn't supported")
	case challenge == "" && method != "":
		fail("invalid_request", "code_challenge_method came without code_challenge")
	case challenge != "" && method == "":
		fail("invalid_request", "code_challenge_method is missing, which means plain; send S256")
	case challenge != "" && !challengeRE.MatchString(challenge):
		fail("invalid_request", "code_challenge must be 43 base64url characters, the S256 hash of the code_verifier")
	case challenge == "" && cl.PKCERequired:
		fail("invalid_request", fmt.Sprintf("client %s must use PKCE: code_challenge with code_challenge_method S256 is missing", cl.ID))
	case len(p.Get("nonce")) > MaxNonce:
		fail("invalid_request", fmt.Sprintf("nonce is longer than %d characters", MaxNonce))
	default:
		s.grantCode(x, cl, p, redirectURI, state, scopes, fail)
	}
}

func (s *Server) grantCode(x *exchange, cl *Client, p url.Values, redirectURI, state string, scopes []string, fail func(string, string)) {
	now := s.now()
	login := s.logins.take(cl.ID)
	user, claims, atClaims, lifetimes := s.config.Users[0], map[string]any(nil), map[string]any(nil), s.config.Lifetimes
	var tokenError *OAuthError
	if login != nil {
		x.login = login.ID
		if login.Error != nil {
			fail(login.Error.Code, login.Error.Description)
			return
		}
		user, claims, atClaims, tokenError = login.User, login.Claims, login.ATClaims, login.TokenError
		for name, d := range login.Lifetimes {
			*lifetimes.field(name) = d
		}
	}
	sub := user.Sub
	if v, ok := claims["sub"].(string); ok && v != "" {
		sub = v
	}
	g := &Grant{ID: randomID("g"), Client: cl, User: user, Sub: sub, Scope: scopes, Nonce: p.Get("nonce"), AuthTime: now, Claims: claims, ATClaims: atClaims, Lifetimes: lifetimes, Login: x.login, TokenError: tokenError}
	code := randomToken(32)
	s.store.addCode(code, &Code{G: g, RedirectURI: redirectURI, Challenge: p.Get("code_challenge"), Expires: now.Add(lifetimes.Code)})
	x.user = user.ID
	x.redirect(withParams(redirectURI, [][2]string{{"code", code}, {"state", state}, {"iss", s.Issuer}}))
}

func allIn(list, allowed []string) bool {
	for _, v := range list {
		if !slices.Contains(allowed, v) {
			return false
		}
	}
	return true
}

func (s *Server) authenticate(x *exchange, form url.Values, confidentialOnly bool) (*Client, bool) {
	user, pass, basic := x.r.BasicAuth()
	refuse := func(status int, code, description string) (*Client, bool) {
		if basic && status == http.StatusUnauthorized {
			x.header().Set("WWW-Authenticate", `Basic realm="`+SimName+`"`)
		}
		x.oauthError(status, code, description)
		return nil, false
	}
	if form.Has("client_assertion") || form.Has("client_assertion_type") {
		return refuse(http.StatusUnauthorized, "invalid_client", "client assertions (private_key_jwt, client_secret_jwt) aren't supported; use client_secret_basic, client_secret_post or none")
	}
	var clientID, secret string
	sent := false
	if basic {
		id, err1 := url.QueryUnescape(user)
		sec, err2 := url.QueryUnescape(pass)
		if err1 != nil || err2 != nil {
			return refuse(http.StatusUnauthorized, "invalid_client", "the Basic credentials aren't form-encoded as RFC 6749 2.3.1 says")
		}
		if form.Has("client_secret") {
			return refuse(http.StatusBadRequest, "invalid_request", "the client sent both Authorization: Basic and client_secret; RFC 6749 2.3 allows one method")
		}
		if f := form.Get("client_id"); f != "" && f != id {
			x.client = id
			return refuse(http.StatusBadRequest, "invalid_request", "client_id differs from the client of the Basic credentials")
		}
		clientID, secret, sent = id, sec, true
	} else {
		clientID, secret, sent = form.Get("client_id"), form.Get("client_secret"), form.Has("client_secret")
	}
	x.client = clientID
	if clientID == "" {
		return refuse(http.StatusUnauthorized, "invalid_client", "no client authentication: send client_id, with client_secret_basic or client_secret_post for a confidential client")
	}
	cl := s.config.Client(clientID)
	switch {
	case cl == nil:
		return refuse(http.StatusUnauthorized, "invalid_client", fmt.Sprintf("client %s is not in the sim's configuration", clientID))
	case cl.Confidential && !sent:
		return refuse(http.StatusUnauthorized, "invalid_client", fmt.Sprintf("client %s is confidential and sent no secret", clientID))
	case cl.Confidential && subtle.ConstantTimeCompare([]byte(secret), cl.secret) != 1:
		return refuse(http.StatusUnauthorized, "invalid_client", fmt.Sprintf("client %s sent the wrong secret", clientID))
	case !cl.Confidential && sent:
		return refuse(http.StatusUnauthorized, "invalid_client", fmt.Sprintf("client %s is public and has no secret; send client_id alone", clientID))
	case !cl.Confidential && confidentialOnly:
		return refuse(http.StatusUnauthorized, "invalid_client", fmt.Sprintf("client %s is public, and only a confidential client may call this endpoint", clientID))
	}
	return cl, true
}

func (s *Server) token(x *exchange) {
	form, ok := x.backForm()
	if !ok {
		return
	}
	cl, ok := s.authenticate(x, form, false)
	if !ok {
		return
	}
	gt := form.Get("grant_type")
	switch {
	case gt == "":
		x.oauthError(http.StatusBadRequest, "invalid_request", "grant_type is missing")
	case gt != GrantCode && gt != GrantRefresh && gt != GrantClientCredentials:
		x.oauthError(http.StatusBadRequest, "unsupported_grant_type", fmt.Sprintf("grant_type %s isn't supported; the sim has authorization_code, refresh_token and client_credentials", gt))
	case !cl.Grants[gt]:
		x.oauthError(http.StatusBadRequest, "unauthorized_client", fmt.Sprintf("client %s may not use grant_type %s", cl.ID, gt))
	case gt == GrantCode:
		s.exchangeCode(x, cl, form)
	case gt == GrantRefresh:
		s.refresh(x, cl, form)
	default:
		s.clientCredentials(x, cl, form)
	}
}

func (s *Server) exchangeCode(x *exchange, cl *Client, form url.Values) {
	code := form.Get("code")
	if code == "" {
		x.oauthError(http.StatusBadRequest, "invalid_request", "code is missing")
		return
	}
	c, outcome := s.store.lookupCode(code, cl.ID, s.now())
	if c.G != nil {
		x.user, x.login = c.G.User.ID, c.G.Login
	}
	verifier := form.Get("code_verifier")
	switch {
	case outcome == CodeUnknown:
		x.oauthError(http.StatusBadRequest, "invalid_grant", "code isn't one the sim issued, or the sim was reset or restarted since")
	case outcome == CodeOtherClient:
		x.oauthError(http.StatusBadRequest, "invalid_grant", "code was issued to another client")
	case outcome == CodeUsed:
		x.oauthError(http.StatusBadRequest, "invalid_grant", "code was already used; the sim revoked the tokens issued for it")
	case outcome == CodeExpired:
		x.oauthError(http.StatusBadRequest, "invalid_grant", fmt.Sprintf("code expired at %s; it lasted %s", c.Expires.UTC().Format(time.RFC3339), duration.Format(c.G.Lifetimes.Code)))
	case form.Get("redirect_uri") == "":
		x.oauthError(http.StatusBadRequest, "invalid_request", "redirect_uri is missing; it must equal the one the authorization request sent")
	case form.Get("redirect_uri") != c.RedirectURI:
		x.oauthError(http.StatusBadRequest, "invalid_grant", "redirect_uri differs from the one the authorization request sent")
	case c.Challenge == "" && verifier != "":
		x.oauthError(http.StatusBadRequest, "invalid_grant", "code_verifier was sent, and the authorization request had no code_challenge")
	case c.Challenge != "" && verifier == "":
		x.oauthError(http.StatusBadRequest, "invalid_grant", "code_verifier is missing; the authorization request sent a code_challenge")
	case c.Challenge != "" && !verifierRE.MatchString(verifier):
		x.oauthError(http.StatusBadRequest, "invalid_request", "code_verifier must be 43 to 128 characters of A-Z, a-z, 0-9 and - . _ ~ (RFC 7636)")
	case c.Challenge != "" && subtle.ConstantTimeCompare([]byte(S256(verifier)), []byte(c.Challenge)) != 1:
		x.oauthError(http.StatusBadRequest, "invalid_grant", "code_verifier doesn't match the code_challenge (S256)")
	case !s.store.consumeCode(code):
		x.oauthError(http.StatusBadRequest, "invalid_grant", "code was already used; the sim revoked the tokens issued for it")
	case c.G.TokenError != nil:
		x.oauthError(c.G.TokenError.Status, c.G.TokenError.Code, c.G.TokenError.Description)
	default:
		s.issue(x, c.G, c.G.Scope, true)
	}
}

const (
	reusedRefresh  = "refresh_token was already used once; the sim revoked every token of its login, as it does on refresh token reuse"
	revokedRefresh = "refresh_token was revoked"
)

func (s *Server) refresh(x *exchange, cl *Client, form url.Values) {
	rt := form.Get("refresh_token")
	if rt == "" {
		x.oauthError(http.StatusBadRequest, "invalid_request", "refresh_token is missing")
		return
	}
	t, st := s.store.lookupToken(rt, s.now())
	if st == TokenUnknown || !t.Refresh {
		x.oauthError(http.StatusBadRequest, "invalid_grant", "refresh_token isn't one the sim issued, or the sim was reset or restarted since")
		return
	}
	x.user, x.login = t.G.User.ID, t.G.Login
	scope := t.Scope
	if form.Has("scope") {
		scope = strings.Fields(form.Get("scope"))
	}
	switch {
	case t.G.Client.ID != cl.ID:
		x.oauthError(http.StatusBadRequest, "invalid_grant", "refresh_token was issued to another client")
	case st == TokenRotated:
		s.store.rotate(rt)
		x.oauthError(http.StatusBadRequest, "invalid_grant", reusedRefresh)
	case st == TokenRevoked:
		x.oauthError(http.StatusBadRequest, "invalid_grant", revokedRefresh)
	case st == TokenExpired:
		x.oauthError(http.StatusBadRequest, "invalid_grant", fmt.Sprintf("refresh_token expired at %s; it lasted %s", t.Expires.UTC().Format(time.RFC3339), duration.Format(t.G.Lifetimes.RefreshToken)))
	case !allIn(scope, t.Scope):
		x.oauthError(http.StatusBadRequest, "invalid_scope", fmt.Sprintf("scope may only narrow the original %q", strings.Join(t.Scope, " ")))
	default:
		switch s.store.rotate(rt) {
		case TokenActive:
			s.issue(x, t.G, scope, false)
		case TokenRotated:
			x.oauthError(http.StatusBadRequest, "invalid_grant", reusedRefresh)
		default:
			x.oauthError(http.StatusBadRequest, "invalid_grant", revokedRefresh)
		}
	}
}

func (s *Server) clientCredentials(x *exchange, cl *Client, form url.Values) {
	scope := strings.Fields(form.Get("scope"))
	if cl.Scopes != nil && !allIn(scope, cl.Scopes) {
		x.oauthError(http.StatusBadRequest, "invalid_scope", fmt.Sprintf("client %s may ask only for %s", cl.ID, strings.Join(cl.Scopes, " ")))
		return
	}
	g := &Grant{ID: randomID("g"), Client: cl, Sub: cl.ID, Scope: scope, AuthTime: s.now(), Lifetimes: s.config.Lifetimes}
	s.issue(x, g, scope, false)
}

func seconds(d time.Duration) int64 {
	return int64(math.Ceil(d.Seconds()))
}

func audience(list []string) any {
	if len(list) == 1 {
		return list[0]
	}
	return list
}

func (s *Server) issue(x *exchange, g *Grant, scope []string, withNonce bool) {
	now := s.now()
	at := map[string]any{
		"iss":       s.Issuer,
		"sub":       g.Sub,
		"aud":       audience(g.Client.Audience),
		"client_id": g.Client.ID,
		"iat":       now.Unix(),
		"exp":       now.Add(g.Lifetimes.AccessToken).Unix(),
		"jti":       randomID("t"),
	}
	if len(scope) > 0 {
		at["scope"] = strings.Join(scope, " ")
	}
	if g.User != nil && s.config.AuthTime {
		at[authTimeClaim] = g.AuthTime.Unix()
	}
	maps.Copy(at, g.ATClaims)
	access, err := s.signer.Sign("at+jwt", at)
	if err != nil {
		x.oauthError(http.StatusInternalServerError, "server_error", "signing failed: "+err.Error())
		return
	}
	s.store.addToken(access, &Token{G: g, IssuedAt: now, Expires: now.Add(g.Lifetimes.AccessToken), Scope: scope})
	resp := map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": seconds(g.Lifetimes.AccessToken)}
	if len(scope) > 0 {
		resp["scope"] = strings.Join(scope, " ")
	}
	if g.User != nil && slices.Contains(scope, "openid") {
		idt, err := s.idToken(g, access, withNonce, now)
		if err != nil {
			x.oauthError(http.StatusInternalServerError, "server_error", "signing failed: "+err.Error())
			return
		}
		resp["id_token"] = idt
	}
	if g.User != nil && g.Client.Grants[GrantRefresh] {
		rt := randomToken(32)
		s.store.addToken(rt, &Token{G: g, Refresh: true, IssuedAt: now, Expires: now.Add(g.Lifetimes.RefreshToken), Scope: scope})
		resp["refresh_token"] = rt
	}
	x.json(http.StatusOK, resp)
}

func (s *Server) idToken(g *Grant, access string, withNonce bool, now time.Time) (string, error) {
	claims := map[string]any{}
	maps.Copy(claims, g.User.Claims)
	claims["iss"] = s.Issuer
	claims["sub"] = g.Sub
	claims["aud"] = g.Client.ID
	claims["azp"] = g.Client.ID
	claims["iat"] = now.Unix()
	claims["exp"] = now.Add(g.Lifetimes.IDToken).Unix()
	if s.config.AuthTime {
		claims[authTimeClaim] = g.AuthTime.Unix()
	}
	claims["sid"] = g.ID
	claims["at_hash"] = HalfHash(access)
	if withNonce && g.Nonce != "" {
		claims["nonce"] = g.Nonce
	}
	maps.Copy(claims, g.Claims)
	return s.signer.Sign("JWT", claims)
}

func (x *exchange) bearerError(status int, code, description string) {
	challenge := realm
	if code != "" {
		challenge += fmt.Sprintf(`, error="%s", error_description="%s"`, code, description)
		x.errCode = code
	}
	x.header().Set("WWW-Authenticate", challenge)
	body := map[string]any{"error_description": description}
	if code != "" {
		body["error"] = code
	}
	x.json(status, body)
}

func (s *Server) userinfo(x *exchange) {
	if x.r.URL.Query().Has("access_token") {
		x.bearerError(http.StatusBadRequest, "invalid_request", "send the access token in the Authorization header, not the query, where logs keep it")
		return
	}
	var token string
	if auth := x.r.Header.Get("Authorization"); auth != "" {
		scheme, value, _ := strings.Cut(auth, " ")
		if !strings.EqualFold(scheme, "Bearer") || strings.TrimSpace(value) == "" {
			x.bearerError(http.StatusUnauthorized, "invalid_request", "the Authorization header must be Bearer <access token>")
			return
		}
		token = strings.TrimSpace(value)
	}
	if x.r.Method == http.MethodPost && x.body.isForm && x.body.form.Has("access_token") {
		if token != "" {
			x.bearerError(http.StatusBadRequest, "invalid_request", "the access token came both in the Authorization header and in the form; RFC 6750 allows one")
			return
		}
		token = x.body.form.Get("access_token")
	}
	if token == "" {
		x.bearerError(http.StatusUnauthorized, "", "no access token: send Authorization: Bearer <access token>")
		return
	}
	t, st := s.store.lookupToken(token, s.now())
	if st == TokenUnknown || t.Refresh {
		x.bearerError(http.StatusUnauthorized, "invalid_token", "the access token isn't one the sim issued, or the sim was reset or restarted since")
		return
	}
	x.client = t.G.Client.ID
	if t.G.User != nil {
		x.user, x.login = t.G.User.ID, t.G.Login
	}
	switch {
	case st == TokenExpired:
		x.bearerError(http.StatusUnauthorized, "invalid_token", fmt.Sprintf("the access token expired at %s", t.Expires.UTC().Format(time.RFC3339)))
	case st != TokenActive:
		x.bearerError(http.StatusUnauthorized, "invalid_token", "the access token was revoked")
	case t.G.User == nil:
		x.bearerError(http.StatusForbidden, "insufficient_scope", "a client_credentials access token has no user")
	case !slices.Contains(t.Scope, "openid"):
		x.bearerError(http.StatusForbidden, "insufficient_scope", "the access token's scope has no openid")
	default:
		resp := map[string]any{}
		maps.Copy(resp, t.G.User.Claims)
		for k, v := range t.G.Claims {
			if !slices.Contains(RegisteredClaims, k) {
				resp[k] = v
			}
		}
		resp["sub"] = t.G.Sub
		x.json(http.StatusOK, resp)
	}
}

func (s *Server) introspect(x *exchange) {
	form, ok := x.backForm()
	if !ok {
		return
	}
	if _, ok := s.authenticate(x, form, true); !ok {
		return
	}
	token := form.Get("token")
	if token == "" {
		x.oauthError(http.StatusBadRequest, "invalid_request", "token is missing")
		return
	}
	t, st := s.store.lookupToken(token, s.now())
	if st != TokenActive {
		x.json(http.StatusOK, map[string]any{"active": false})
		return
	}
	resp := map[string]any{
		"active":     true,
		"client_id":  t.G.Client.ID,
		"sub":        t.G.Sub,
		"iss":        s.Issuer,
		"iat":        t.IssuedAt.Unix(),
		"exp":        t.Expires.Unix(),
		"token_type": "Bearer",
		"aud":        audience(t.G.Client.Audience),
	}
	if t.Refresh {
		resp["token_type"] = "refresh_token"
		delete(resp, "aud")
	}
	if len(t.Scope) > 0 {
		resp["scope"] = strings.Join(t.Scope, " ")
	}
	if t.G.User != nil {
		x.user = t.G.User.ID
	}
	x.json(http.StatusOK, resp)
}

func (s *Server) revoke(x *exchange) {
	form, ok := x.backForm()
	if !ok {
		return
	}
	cl, ok := s.authenticate(x, form, false)
	if !ok {
		return
	}
	token := form.Get("token")
	hint := form.Get("token_type_hint")
	switch {
	case token == "":
		x.oauthError(http.StatusBadRequest, "invalid_request", "token is missing")
		return
	case hint != "" && hint != "access_token" && hint != "refresh_token":
		x.oauthError(http.StatusBadRequest, "unsupported_token_type", "token_type_hint must be access_token or refresh_token")
		return
	}
	t, st := s.store.lookupToken(token, s.now())
	if st != TokenUnknown {
		if t.G.Client.ID != cl.ID {
			x.oauthError(http.StatusBadRequest, "unauthorized_client", "the token was issued to another client")
			return
		}
		if t.G.User != nil {
			x.user, x.login = t.G.User.ID, t.G.Login
		}
		s.store.revokeToken(token)
		x.note = "revoked"
	}
	x.header().Set("Cache-Control", "no-store")
	x.status = http.StatusOK
	x.w.WriteHeader(http.StatusOK)
}

func (s *Server) endSession(x *exchange) {
	p, ok := x.frontParams()
	if !ok {
		return
	}
	if dup := duplicated(p); dup != "" {
		x.page("invalid_request", fmt.Sprintf("parameter %s is given more than once", dup))
		return
	}
	var cl *Client
	sid := ""
	if hint := p.Get("id_token_hint"); hint != "" {
		claims, typ, err := s.signer.Verify(hint)
		if err == nil && (typ != "JWT" || claims["iss"] != s.Issuer) {
			err = fmt.Errorf("it is not an id_token from issuer %s", s.Issuer)
		}
		if err != nil {
			x.page("invalid_request", "id_token_hint isn't an id_token the sim signed: "+err.Error())
			return
		}
		aud, _ := claims["aud"].(string)
		cl = s.config.Client(aud)
		sid, _ = claims["sid"].(string)
	}
	if id := p.Get("client_id"); id != "" {
		named := s.config.Client(id)
		switch {
		case named == nil:
			x.client = id
			x.page("invalid_request", fmt.Sprintf("client %s is not in the sim's configuration", id))
			return
		case cl != nil && named != cl:
			x.client = id
			x.page("invalid_request", "client_id differs from the aud of id_token_hint")
			return
		}
		cl = named
	}
	if cl != nil {
		x.client = cl.ID
	}
	target := p.Get("post_logout_redirect_uri")
	if target != "" {
		if cl == nil {
			x.page("invalid_request", "post_logout_redirect_uri needs id_token_hint or client_id, to say whose registered URI it is")
			return
		}
		registered := false
		for _, r := range cl.PostLogoutRedirectURIs {
			registered = registered || RedirectMatches(r, target)
		}
		if !registered {
			x.page("invalid_request", fmt.Sprintf("post_logout_redirect_uri %s is not registered for client %s, so the sim doesn't redirect to it", target, cl.ID))
			return
		}
	}
	if sid != "" {
		if g := s.store.grantByID(sid); g != nil {
			s.store.revokeGrant(g)
			if g.User != nil {
				x.user, x.login = g.User.ID, g.Login
			}
			x.note = "the login's tokens were revoked"
		}
	}
	if target != "" {
		x.redirect(withParams(target, [][2]string{{"state", p.Get("state")}}))
		return
	}
	x.json(http.StatusOK, map[string]any{"logged_out": true})
}
