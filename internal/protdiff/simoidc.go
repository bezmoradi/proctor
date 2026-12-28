package protdiff

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/duration"
)

const (
	pkceOptional    = "optional"
	authTimeSent    = "sent"
	authTimeLeftOut = "left out"
)

var (
	oidcTopKeys    = []string{"version", "redact", "clients", "users", "lifetimes", "auth_time"}
	oidcClientKeys = []string{"id", "secret_env", "redirect_uris", "post_logout_redirect_uris", "grants", "pkce", "scopes", "audience"}
	oidcUserKeys   = []string{"id", "sub", "claims"}
	oidcRedactKeys = []string{"headers", "query", "form"}
	oidcLifetimes  = []struct {
		name string
		def  time.Duration
	}{{"code", time.Minute}, {"access_token", 15 * time.Minute}, {"id_token", 15 * time.Minute}, {"refresh_token", 24 * time.Hour}}
	oidcDefaultGrants = []string{"authorization_code", "refresh_token"}
)

type oidcClient struct {
	id         string
	secretEnv  string
	redirect   []string
	postLogout []string
	grants     []string
	pkce       string
	scopes     []string
	hasScopes  bool
	audience   []string
}

type oidcUser struct {
	id     string
	sub    string
	claims map[string]any
}

type oidcFile struct {
	path      string
	clients   []*oidcClient
	users     []*oidcUser
	lifetimes map[string]time.Duration
	redact    map[string][]string
	authTime  string
}

func oidcShaped(doc *yaml.Node) bool {
	if doc == nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false
	}
	top := doc.Content[0]
	for _, k := range nodeKeys(top) {
		if !slices.Contains(oidcTopKeys, k) {
			return false
		}
	}
	if nodeChild(top, "version") == nil {
		return false
	}
	clients, users := nodeChild(top, "clients"), nodeChild(top, "users")
	return clients != nil && clients.Kind == yaml.SequenceNode || users != nil && users.Kind == yaml.SequenceNode
}

func oidcTextList(n *yaml.Node, what string) ([]string, error) {
	if n == nil {
		return nil, nil
	}
	list, ok := scalarList(n)
	if !ok {
		return nil, fmt.Errorf("%s isn't a list of text", what)
	}
	return list, nil
}

func parseOIDCFile(p string, doc *yaml.Node) (*oidcFile, error) {
	top := doc.Content[0]
	if v, _ := scalarText(nodeChild(top, "version")); v != "1" {
		return nil, errors.New("version isn't 1")
	}
	f := &oidcFile{path: p, lifetimes: map[string]time.Duration{}, redact: map[string][]string{}, authTime: authTimeSent}
	if n := nodeChild(top, "auth_time"); n != nil {
		if n.Kind != yaml.ScalarNode || n.Tag != "!!bool" {
			return nil, errors.New("auth_time isn't true or false")
		}
		var sent bool
		if err := n.Decode(&sent); err != nil {
			return nil, fmt.Errorf("auth_time: %v", err)
		}
		if !sent {
			f.authTime = authTimeLeftOut
		}
	}
	if n := nodeChild(top, "redact"); n != nil {
		if err := checkKeys(n, "redact", oidcRedactKeys); err != nil {
			return nil, err
		}
		for _, k := range oidcRedactKeys {
			list, err := oidcTextList(nodeChild(n, k), "redact."+k)
			if err != nil {
				return nil, err
			}
			if k == "headers" {
				for i := range list {
					list[i] = strings.ToLower(list[i])
				}
			}
			f.redact[k] = list
		}
	}
	if n := nodeChild(top, "clients"); n != nil {
		if n.Kind != yaml.SequenceNode {
			return nil, errors.New("clients isn't a list")
		}
		for _, cn := range n.Content {
			c, err := parseOIDCClient(cn)
			if err != nil {
				return nil, err
			}
			f.clients = append(f.clients, c)
		}
	}
	if n := nodeChild(top, "users"); n != nil {
		if n.Kind != yaml.SequenceNode {
			return nil, errors.New("users isn't a list")
		}
		for _, un := range n.Content {
			if err := checkKeys(un, "a user", oidcUserKeys); err != nil {
				return nil, err
			}
			id, ok := scalarText(nodeChild(un, "id"))
			if !ok || id == "" {
				return nil, errors.New("a user has no id")
			}
			u := &oidcUser{id: id, sub: id}
			if s, ok := scalarText(nodeChild(un, "sub")); ok {
				u.sub = s
			}
			claims, err := nodeValue(nodeChild(un, "claims"))
			if err != nil {
				return nil, err
			}
			if claims != nil {
				m, isMap := claims.(map[string]any)
				if !isMap {
					return nil, fmt.Errorf("user %s: claims isn't a mapping", id)
				}
				u.claims = m
			}
			f.users = append(f.users, u)
		}
	}
	lt := nodeChild(top, "lifetimes")
	if lt != nil {
		names := make([]string, len(oidcLifetimes))
		for i, l := range oidcLifetimes {
			names[i] = l.name
		}
		if err := checkKeys(lt, "lifetimes", names); err != nil {
			return nil, err
		}
	}
	for _, l := range oidcLifetimes {
		f.lifetimes[l.name] = l.def
		if s, ok := scalarText(nodeChild(lt, l.name)); ok {
			d, err := duration.Parse(s)
			if err != nil {
				return nil, fmt.Errorf("lifetimes.%s: %v", l.name, err)
			}
			f.lifetimes[l.name] = d
		}
	}
	return f, nil
}

func parseOIDCClient(n *yaml.Node) (*oidcClient, error) {
	if err := checkKeys(n, "a client", oidcClientKeys); err != nil {
		return nil, err
	}
	id, ok := scalarText(nodeChild(n, "id"))
	if !ok || id == "" {
		return nil, errors.New("a client has no id")
	}
	c := &oidcClient{id: id, pkce: "required"}
	c.secretEnv, _ = scalarText(nodeChild(n, "secret_env"))
	if s, ok := scalarText(nodeChild(n, "pkce")); ok {
		c.pkce = s
	}
	var err error
	for _, f := range []struct {
		key string
		to  *[]string
	}{{"redirect_uris", &c.redirect}, {"post_logout_redirect_uris", &c.postLogout}, {"grants", &c.grants}, {"scopes", &c.scopes}, {"audience", &c.audience}} {
		if *f.to, err = oidcTextList(nodeChild(n, f.key), "client "+id+" "+f.key); err != nil {
			return nil, err
		}
	}
	c.hasScopes = nodeChild(n, "scopes") != nil
	if len(c.grants) == 0 {
		c.grants = oidcDefaultGrants
	}
	if len(c.audience) == 0 {
		c.audience = []string{id}
	}
	return c, nil
}

func compareOIDC(b, h *oidcFile) ([]Weakening, []ExpectationChange) {
	file := h.path
	if file == "" {
		file = b.path
	}
	var ws []Weakening
	var es []ExpectationChange
	weaken := func(kind, detail string, changes []string) {
		ws = append(ws, Weakening{File: file, Kind: kind, Detail: detail, Changes: changes})
	}
	change := func(what, from, to string) {
		es = append(es, ExpectationChange{Scenario: file, What: what, From: from, To: to})
	}
	removed := len(h.clients) == 0 && len(h.users) == 0
	heads := map[string]*oidcClient{}
	for _, c := range h.clients {
		heads[c.id] = c
	}
	for _, bc := range b.clients {
		hc, kept := heads[bc.id]
		if !kept {
			change("sim_client_removed", bc.id, answerNone)
			continue
		}
		if wider := clientWidened(bc, hc); len(wider) > 0 {
			weaken("sim_client_widened", fmt.Sprintf("client %s now accepts what it refused, so the application may pass while it sends what the provider refuses", bc.id), wider)
		}
	}
	for _, hc := range h.clients {
		if !hasClient(b.clients, hc.id) {
			change("sim_client_added", answerNone, hc.id)
		}
	}
	if len(b.users) > 0 && len(h.users) > 0 && b.users[0].id != h.users[0].id {
		weaken("sim_user_changed", fmt.Sprintf("the first user, who logs in when no scenario says otherwise, is now %s, not %s", h.users[0].id, b.users[0].id), nil)
	}
	users := map[string]*oidcUser{}
	for _, u := range h.users {
		users[u.id] = u
	}
	for _, bu := range b.users {
		hu, kept := users[bu.id]
		if !kept {
			if !removed {
				change("sim_user_removed", bu.id, answerNone)
			}
			continue
		}
		var changes []string
		if bu.sub != hu.sub {
			changes = append(changes, "sub: "+strconv.Quote(bu.sub)+" -> "+strconv.Quote(hu.sub))
		}
		changes = append(changes, jsonPaths("claims", unlessEmpty(bu.claims), unlessEmpty(hu.claims))...)
		if len(changes) > 0 {
			weaken("sim_user_changed", fmt.Sprintf("user %s logs in with other claims, so what the application grants that user is checked against another identity", bu.id), changes)
		}
	}
	for _, hu := range h.users {
		if !hasUser(b.users, hu.id) {
			change("sim_user_added", answerNone, hu.id)
		}
	}
	if removed {
		return ws, es
	}
	var longer []string
	for _, l := range oidcLifetimes {
		was, now := b.lifetimes[l.name], h.lifetimes[l.name]
		switch {
		case now > was:
			longer = append(longer, fmt.Sprintf("%s: %s -> %s", l.name, duration.Format(was), duration.Format(now)))
		case now < was:
			change("sim_lifetime_shorter", l.name+" "+duration.Format(was), duration.Format(now))
		}
	}
	if len(longer) > 0 {
		weaken("sim_lifetime_longer", "a code or token lives longer, so an application that doesn't refresh, or keeps using what expired, may pass", longer)
	}
	if b.authTime != h.authTime {
		change("sim_auth_time_changed", "auth_time "+b.authTime, "auth_time "+h.authTime)
	}
	var hidden []string
	for _, k := range oidcRedactKeys {
		gained, lost := setDelta(b.redact[k], h.redact[k])
		for _, g := range gained {
			hidden = append(hidden, "redact."+k+": + "+strconv.Quote(g))
		}
		if len(lost) > 0 {
			change("sim_redact_removed", "redact."+k+" "+strings.Join(lost, ", "), answerNone)
		}
	}
	if len(hidden) > 0 {
		weaken("sim_redact_widened", "the sim now hides more of what the application sends, so a claim on an oidc fake's received such as none, excludes or differs may pass only because it sees [redacted]", hidden)
	}
	return ws, es
}

func clientWidened(b, h *oidcClient) []string {
	var out []string
	added := func(key string, was, now []string) {
		gained, _ := setDelta(was, now)
		for _, g := range gained {
			out = append(out, key+": + "+strconv.Quote(g))
		}
	}
	added("redirect_uris", b.redirect, h.redirect)
	added("post_logout_redirect_uris", b.postLogout, h.postLogout)
	added("grants", b.grants, h.grants)
	switch {
	case b.hasScopes && !h.hasScopes:
		out = append(out, "scopes: removed, so the client may ask for any scope")
	case b.hasScopes && h.hasScopes:
		added("scopes", b.scopes, h.scopes)
	}
	if b.pkce != pkceOptional && h.pkce == pkceOptional {
		out = append(out, "pkce: "+b.pkce+" -> "+h.pkce)
	}
	if b.secretEnv != "" && h.secretEnv == "" {
		out = append(out, "secret_env: removed, so the client is public and sends no secret")
	}
	if canonical(b.audience) != canonical(h.audience) {
		out = append(out, "audience: "+canonical(b.audience)+" -> "+canonical(h.audience))
	}
	return out
}

func hasClient(list []*oidcClient, id string) bool {
	for _, c := range list {
		if c.id == id {
			return true
		}
	}
	return false
}

func hasUser(list []*oidcUser, id string) bool {
	for _, u := range list {
		if u.id == id {
			return true
		}
	}
	return false
}
