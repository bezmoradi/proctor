package simoidc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/bezmoradi/proctor/protocol/fakerec"
	"proctor/simulators/simexpiry"
)

const (
	MinTTL         = time.Second
	MaxTTL         = time.Hour
	DefaultTTL     = 10 * time.Minute
	MaxTimes       = 10000
	MaxDescription = 500
)

var AuthorizeErrors = []string{"access_denied", "account_selection_required", "consent_required", "interaction_required", "invalid_request", "invalid_scope", "login_required", "server_error", "temporarily_unavailable", "unauthorized_client", "unsupported_response_type"}

var TokenErrors = []string{"invalid_client", "invalid_grant", "invalid_request", "invalid_scope", "server_error", "temporarily_unavailable", "unauthorized_client", "unsupported_grant_type"}

var descriptionRE = regexp.MustCompile(`^[\x20-\x21\x23-\x5B\x5D-\x7E]*$`)

type OAuthError struct {
	Code        string `json:"code"`
	Description string `json:"description,omitempty"`
	Status      int    `json:"status,omitempty"`
}

type Login struct {
	ID         string
	Client     string
	User       *User
	Error      *OAuthError
	TokenError *OAuthError
	Claims     map[string]any
	ATClaims   map[string]any
	Lifetimes  map[string]time.Duration
	Times      int
	Used       int
	Expires    time.Time
}

type LoginInfo struct {
	ID        string `json:"id"`
	Client    string `json:"client"`
	ExpiresAt string `json:"expires_at"`
	Used      int    `json:"used"`
	Times     int    `json:"times,omitempty"`
}

func (l *Login) info() LoginInfo {
	return LoginInfo{ID: l.ID, Client: l.Client, ExpiresAt: l.Expires.UTC().Format(time.RFC3339Nano), Used: l.Used, Times: l.Times}
}

func (l *Login) describe() string {
	switch {
	case l.Error != nil:
		return "answers " + l.Error.Code
	case l.TokenError != nil:
		return fmt.Sprintf("logs in %s, token exchange answers %s", l.User.ID, l.TokenError.Code)
	}
	return "logs in " + l.User.ID
}

type Logins struct {
	mu      sync.Mutex
	active  map[string]*Login
	expired simexpiry.Log
}

func (ls *Logins) purge(now time.Time) {
	for id, l := range ls.active {
		if !now.Before(l.Expires) {
			ls.expired.Note(id, l.Expires)
			delete(ls.active, id)
		}
	}
}

func (ls *Logins) add(l *Login, ttl time.Duration) *Login {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	now := time.Now()
	ls.purge(now)
	if ls.active == nil {
		ls.active = map[string]*Login{}
	}
	for _, other := range ls.active {
		if other.Client == l.Client {
			return other
		}
	}
	l.ID = randomID("l")
	l.Expires = now.Add(ttl)
	ls.active[l.ID] = l
	return nil
}

func (ls *Logins) take(client string) *Login {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	ls.purge(time.Now())
	for id, l := range ls.active {
		if l.Client == client {
			l.Used++
			if l.Times > 0 && l.Used >= l.Times {
				delete(ls.active, id)
			}
			return l
		}
	}
	return nil
}

func (ls *Logins) remove(id string) (removed bool, expired simexpiry.Log) {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	ls.purge(time.Now())
	_, removed = ls.active[id]
	delete(ls.active, id)
	return removed, maps.Clone(ls.expired)
}

func (ls *Logins) list() []LoginInfo {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	ls.purge(time.Now())
	out := make([]LoginInfo, 0, len(ls.active))
	for _, l := range ls.active {
		out = append(out, l.info())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (ls *Logins) reset() {
	ls.mu.Lock()
	ls.active, ls.expired = nil, nil
	ls.mu.Unlock()
}

type loginRequest struct {
	Client      string           `json:"client"`
	User        string           `json:"user"`
	Error       *OAuthError      `json:"error"`
	TokenError  *OAuthError      `json:"token_error"`
	Claims      json.RawMessage  `json:"claims"`
	ATClaims    json.RawMessage  `json:"access_token_claims"`
	LifetimesMS map[string]int64 `json:"lifetimes_ms"`
	Times       int              `json:"times"`
	TTLMS       *int64           `json:"ttl_ms"`
}

type ControlRefusal struct {
	Status int
	Code   string
	Msg    string
}

func refuse(status int, code, format string, args ...any) *ControlRefusal {
	return &ControlRefusal{Status: status, Code: code, Msg: fmt.Sprintf(format, args...)}
}

func checkOAuthError(e *OAuthError, what string, allowed []string, token bool) *ControlRefusal {
	if !slices.Contains(allowed, e.Code) {
		return refuse(400, "bad_request", "%s.code %q is not one of %v", what, e.Code, allowed)
	}
	if len(e.Description) > MaxDescription || !descriptionRE.MatchString(e.Description) {
		return refuse(400, "bad_request", "%s.description must be at most %d printable ASCII characters without \" or \\ (RFC 6749 error_description)", what, MaxDescription)
	}
	switch {
	case !token && e.Status != 0:
		return refuse(400, "bad_request", "%s takes no status: the sim answers it by redirecting to the client", what)
	case token && e.Status == 0:
		e.Status = 400
		switch e.Code {
		case "invalid_client":
			e.Status = 401
		case "server_error":
			e.Status = 500
		case "temporarily_unavailable":
			e.Status = 503
		}
	case token && (e.Status < 400 || e.Status > 599):
		return refuse(400, "bad_request", "%s.status must be 400 to 599, not %d", what, e.Status)
	}
	return nil
}

func claimsObject(raw json.RawMessage, what string) (map[string]any, *ControlRefusal) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, refuse(400, "bad_request", "%s must be an object of claim names and values", what)
	}
	for k := range m {
		if k == "" {
			return nil, refuse(400, "bad_request", "%s: a claim name can't be empty", what)
		}
	}
	return m, nil
}

func (c *Config) ParseLogin(body []byte) (*Login, time.Duration, *ControlRefusal) {
	var req loginRequest
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, 0, refuse(400, "bad_request", "the login is not valid: %v", err)
	}
	if !fakerec.AtEnd(dec) {
		return nil, 0, refuse(400, "bad_request", "trailing data after the login")
	}
	cl := c.Client(req.Client)
	if cl == nil {
		return nil, 0, refuse(404, "unknown_client", "client %q is not in the sim's configuration %s", req.Client, c.Path)
	}
	if !cl.Grants[GrantCode] {
		return nil, 0, refuse(400, "bad_request", "client %s has no authorization_code grant, so no user logs in through it", req.Client)
	}
	l := &Login{Client: cl.ID, Times: req.Times, Lifetimes: map[string]time.Duration{}}
	if req.Times < 0 || req.Times > MaxTimes {
		return nil, 0, refuse(400, "bad_request", "times must be 1 to %d", MaxTimes)
	}
	ttl := DefaultTTL
	if req.TTLMS != nil {
		if *req.TTLMS < MinTTL.Milliseconds() || *req.TTLMS > MaxTTL.Milliseconds() {
			return nil, 0, refuse(400, "bad_request", "ttl_ms must be %d to %d", MinTTL.Milliseconds(), MaxTTL.Milliseconds())
		}
		ttl = time.Duration(*req.TTLMS) * time.Millisecond
	}
	if req.Error != nil {
		if req.User != "" || req.TokenError != nil || len(req.Claims) > 0 || len(req.ATClaims) > 0 || len(req.LifetimesMS) > 0 {
			return nil, 0, refuse(400, "bad_request", "a login that answers an error logs nobody in, so error can't come with user, token_error, claims, access_token_claims or lifetimes")
		}
		if r := checkOAuthError(req.Error, "error", AuthorizeErrors, false); r != nil {
			return nil, 0, r
		}
		l.Error = req.Error
		return l, ttl, nil
	}
	l.User = c.Users[0]
	if req.User != "" {
		if l.User = c.User(req.User); l.User == nil {
			return nil, 0, refuse(404, "unknown_user", "user %q is not in the sim's configuration %s", req.User, c.Path)
		}
	}
	if req.TokenError != nil {
		if r := checkOAuthError(req.TokenError, "token_error", TokenErrors, true); r != nil {
			return nil, 0, r
		}
		l.TokenError = req.TokenError
	}
	var r *ControlRefusal
	if l.Claims, r = claimsObject(req.Claims, "claims"); r != nil {
		return nil, 0, r
	}
	if l.ATClaims, r = claimsObject(req.ATClaims, "access_token_claims"); r != nil {
		return nil, 0, r
	}
	if v, has := l.Claims["sub"]; has {
		if sub, ok := v.(string); !ok || !subRE.MatchString(sub) {
			return nil, 0, refuse(400, "bad_request", "claims.sub must be 1 to 255 printable ASCII characters without spaces")
		}
	}
	for name, ms := range req.LifetimesMS {
		var rg *LifetimeRange
		for i := range LifetimeRanges {
			if LifetimeRanges[i].Name == name {
				rg = &LifetimeRanges[i]
			}
		}
		if rg == nil {
			return nil, 0, refuse(400, "bad_request", "lifetimes_ms.%s is not a lifetime; give code, access_token, id_token or refresh_token", name)
		}
		if ms < rg.Min.Milliseconds() || ms > rg.Max.Milliseconds() {
			return nil, 0, refuse(400, "bad_request", "lifetimes_ms.%s must be %d to %d", name, rg.Min.Milliseconds(), rg.Max.Milliseconds())
		}
		l.Lifetimes[name] = time.Duration(ms) * time.Millisecond
	}
	return l, ttl, nil
}
