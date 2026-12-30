package simoidc

import (
	"sync"
	"time"
)

const MaxKeptGrants = 100000

type Grant struct {
	ID         string
	Client     *Client
	User       *User
	Sub        string
	Scope      []string
	Nonce      string
	AuthTime   time.Time
	Claims     map[string]any
	ATClaims   map[string]any
	Lifetimes  Lifetimes
	Login      string
	TokenError *OAuthError
	revoked    bool
}

type Code struct {
	G           *Grant
	RedirectURI string
	Challenge   string
	Expires     time.Time
	used        bool
}

type Token struct {
	G        *Grant
	Refresh  bool
	IssuedAt time.Time
	Expires  time.Time
	Scope    []string
	revoked  bool
	rotated  bool
}

type Store struct {
	mu     sync.Mutex
	codes  map[string]*Code
	tokens map[string]*Token
	order  []string
}

func (st *Store) keep(key string) {
	st.order = append(st.order, key)
	if len(st.order) <= MaxKeptGrants {
		return
	}
	drop := len(st.order) - MaxKeptGrants
	for _, k := range st.order[:drop] {
		delete(st.codes, k)
		delete(st.tokens, k)
	}
	st.order = append([]string(nil), st.order[drop:]...)
}

func (st *Store) addCode(value string, c *Code) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.codes == nil {
		st.codes = map[string]*Code{}
	}
	k := tokenKey(value)
	st.codes[k] = c
	st.keep(k)
}

func (st *Store) addToken(value string, t *Token) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.tokens == nil {
		st.tokens = map[string]*Token{}
	}
	k := tokenKey(value)
	st.tokens[k] = t
	st.keep(k)
}

type CodeOutcome int

const (
	CodeOK CodeOutcome = iota
	CodeUnknown
	CodeOtherClient
	CodeUsed
	CodeExpired
)

func (st *Store) lookupCode(value, client string, now time.Time) (Code, CodeOutcome) {
	st.mu.Lock()
	defer st.mu.Unlock()
	c := st.codes[tokenKey(value)]
	switch {
	case c == nil:
		return Code{}, CodeUnknown
	case c.G.Client.ID != client:
		return *c, CodeOtherClient
	case c.used:
		c.G.revoked = true
		return *c, CodeUsed
	case !now.Before(c.Expires):
		return *c, CodeExpired
	}
	return *c, CodeOK
}

func (st *Store) consumeCode(value string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	c := st.codes[tokenKey(value)]
	switch {
	case c == nil:
		return false
	case c.used:
		c.G.revoked = true
		return false
	}
	c.used = true
	return true
}

type TokenState int

const (
	TokenActive TokenState = iota
	TokenUnknown
	TokenExpired
	TokenRevoked
	TokenRotated
)

func (st *Store) lookupToken(value string, now time.Time) (Token, TokenState) {
	st.mu.Lock()
	defer st.mu.Unlock()
	t := st.tokens[tokenKey(value)]
	switch {
	case t == nil:
		return Token{}, TokenUnknown
	case t.rotated:
		return *t, TokenRotated
	case t.revoked || t.G.revoked:
		return *t, TokenRevoked
	case !now.Before(t.Expires):
		return *t, TokenExpired
	}
	return *t, TokenActive
}

func (st *Store) rotate(value string) TokenState {
	st.mu.Lock()
	defer st.mu.Unlock()
	t := st.tokens[tokenKey(value)]
	switch {
	case t == nil:
		return TokenUnknown
	case t.rotated:
		t.G.revoked = true
		return TokenRotated
	case t.revoked || t.G.revoked:
		return TokenRevoked
	}
	t.rotated = true
	return TokenActive
}

func (st *Store) revokeToken(value string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	t := st.tokens[tokenKey(value)]
	if t == nil {
		return
	}
	if t.Refresh {
		t.G.revoked = true
	}
	t.revoked = true
}

func (st *Store) revokeGrant(g *Grant) {
	st.mu.Lock()
	g.revoked = true
	st.mu.Unlock()
}

func (st *Store) grantByID(id string) *Grant {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, t := range st.tokens {
		if t.G.ID == id {
			return t.G
		}
	}
	return nil
}

func (st *Store) reset() {
	st.mu.Lock()
	st.codes, st.tokens, st.order = nil, nil, nil
	st.mu.Unlock()
}
