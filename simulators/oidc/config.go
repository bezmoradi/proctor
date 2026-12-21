package simoidc

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/simulators/simyaml"
)

const (
	MaxConfigFile = 1 << 20
	MaxClients    = 100
	MaxUsers      = 1000
	MaxURIs       = 20
)

const (
	GrantCode              = "authorization_code"
	GrantRefresh           = "refresh_token"
	GrantClientCredentials = "client_credentials"
)

var (
	ClientIDRE   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~-]{0,127}$`)
	UserIDRE     = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	envNameRE    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	scopeTokenRE = regexp.MustCompile(`^[\x21\x23-\x5B\x5D-\x7E]+$`)
	headerNameRE = regexp.MustCompile("^[!#$%&'*+\\-.^_`|~0-9A-Za-z]+$")
	subRE        = regexp.MustCompile(`^[\x21-\x7E]{1,255}$`)
)

var RegisteredClaims = []string{"at_hash", "aud", "auth_time", "azp", "c_hash", "exp", "iat", "iss", "jti", "nbf", "nonce", "sid"}

var builtinRedactedHeaders = []string{"authorization", "proxy-authorization", "cookie", "set-cookie", "x-auth-token", "x-subject-token", "private-token", "x-api-key"}

var builtinRedactedForm = []string{"assertion", "client_assertion", "client_secret", "code", "code_verifier", "id_token_hint", "password", "refresh_token", "token"}

var builtinRedactedQuery = []string{"access_token", "client_secret", "id_token_hint"}

type fileSpec struct {
	Version   int          `yaml:"version"`
	Redact    redactSpec   `yaml:"redact"`
	Clients   []clientSpec `yaml:"clients"`
	Users     []userSpec   `yaml:"users"`
	Lifetimes lifetimeSpec `yaml:"lifetimes"`
}

type redactSpec struct {
	Headers []string `yaml:"headers"`
	Query   []string `yaml:"query"`
	Form    []string `yaml:"form"`
}

type clientSpec struct {
	ID                     string   `yaml:"id"`
	SecretEnv              string   `yaml:"secret_env"`
	RedirectURIs           []string `yaml:"redirect_uris"`
	PostLogoutRedirectURIs []string `yaml:"post_logout_redirect_uris"`
	Grants                 []string `yaml:"grants"`
	PKCE                   string   `yaml:"pkce"`
	Scopes                 []string `yaml:"scopes"`
	Audience               []string `yaml:"audience"`
}

type userSpec struct {
	ID     string         `yaml:"id"`
	Sub    string         `yaml:"sub"`
	Claims map[string]any `yaml:"claims"`
}

type lifetimeSpec struct {
	Code         string `yaml:"code"`
	AccessToken  string `yaml:"access_token"`
	IDToken      string `yaml:"id_token"`
	RefreshToken string `yaml:"refresh_token"`
}

type Lifetimes struct {
	Code         time.Duration
	AccessToken  time.Duration
	IDToken      time.Duration
	RefreshToken time.Duration
}

type LifetimeRange struct {
	Name     string
	Min, Max time.Duration
	Default  time.Duration
}

var LifetimeRanges = []LifetimeRange{
	{"code", time.Second, 10 * time.Minute, time.Minute},
	{"access_token", time.Second, 24 * time.Hour, 15 * time.Minute},
	{"id_token", time.Second, 24 * time.Hour, 15 * time.Minute},
	{"refresh_token", time.Second, 720 * time.Hour, 24 * time.Hour},
}

func (l *Lifetimes) field(name string) *time.Duration {
	switch name {
	case "code":
		return &l.Code
	case "access_token":
		return &l.AccessToken
	case "id_token":
		return &l.IDToken
	case "refresh_token":
		return &l.RefreshToken
	}
	return nil
}

type Client struct {
	ID                     string
	secret                 []byte
	Confidential           bool
	RedirectURIs           []string
	PostLogoutRedirectURIs []string
	Grants                 map[string]bool
	PKCERequired           bool
	Scopes                 []string
	Audience               []string
}

type User struct {
	ID     string
	Sub    string
	Claims map[string]any
}

type Config struct {
	Path          string
	SHA256        string
	Clients       []*Client
	Users         []*User
	Lifetimes     Lifetimes
	clientByID    map[string]*Client
	userByID      map[string]*User
	redactHeaders map[string]bool
	redactQuery   map[string]bool
	redactForm    map[string]bool
}

func (c *Config) Client(id string) *Client { return c.clientByID[id] }

func (c *Config) User(id string) *User { return c.userByID[id] }

func Load(path string, getenv func(string) string) (*Config, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symbolic link; name the configuration file itself", path)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() > MaxConfigFile {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, MaxConfigFile)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	doc, err := simyaml.ParseStrict(data)
	if err != nil {
		return nil, err
	}
	var spec fileSpec
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&spec); err != nil {
		return nil, &simyaml.LoadError{Msg: simyaml.Explain(err, reflect.TypeOf(&spec))}
	}
	c := &Config{Path: path, SHA256: hex.EncodeToString(sum[:]), clientByID: map[string]*Client{}, userByID: map[string]*User{}}
	if err := c.build(&spec, doc.Content[0], getenv); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) build(spec *fileSpec, top *yaml.Node, getenv func(string) string) error {
	if top.Kind != yaml.MappingNode {
		return simyaml.NodeErrAt(top, "the configuration must be a mapping with version, clients and users")
	}
	if spec.Version != 1 {
		return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(top, "version"), top), "version must be 1")
	}
	if err := c.buildRedact(spec.Redact, simyaml.Child(top, "redact")); err != nil {
		return err
	}
	clientsNode := simyaml.Child(top, "clients")
	if len(spec.Clients) == 0 {
		return simyaml.NodeErrAt(simyaml.OrNode(clientsNode, top), "clients must list at least one client")
	}
	if len(spec.Clients) > MaxClients {
		return simyaml.NodeErrAt(clientsNode, "clients lists %d clients; at most %d", len(spec.Clients), MaxClients)
	}
	for i := range spec.Clients {
		n := simyaml.Item(clientsNode, i)
		cl, err := buildClient(&spec.Clients[i], n, getenv)
		if err != nil {
			return err
		}
		if _, dup := c.clientByID[cl.ID]; dup {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "id"), n), "duplicate client id %q", cl.ID)
		}
		c.clientByID[cl.ID] = cl
		c.Clients = append(c.Clients, cl)
	}
	usersNode := simyaml.Child(top, "users")
	if len(spec.Users) == 0 {
		return simyaml.NodeErrAt(simyaml.OrNode(usersNode, top), "users must list at least one user; the first one logs in when no scenario says otherwise")
	}
	if len(spec.Users) > MaxUsers {
		return simyaml.NodeErrAt(usersNode, "users lists %d users; at most %d", len(spec.Users), MaxUsers)
	}
	subs := map[string]string{}
	for i := range spec.Users {
		n := simyaml.Item(usersNode, i)
		u, err := buildUser(&spec.Users[i], n)
		if err != nil {
			return err
		}
		if _, dup := c.userByID[u.ID]; dup {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "id"), n), "duplicate user id %q", u.ID)
		}
		if other, dup := subs[u.Sub]; dup {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, "sub"), n), "user %s has the same sub as user %s; a sub names one user", u.ID, other)
		}
		subs[u.Sub] = u.ID
		c.userByID[u.ID] = u
		c.Users = append(c.Users, u)
	}
	return c.buildLifetimes(spec.Lifetimes, simyaml.Child(top, "lifetimes"))
}

func (c *Config) buildRedact(r redactSpec, n *yaml.Node) error {
	c.redactHeaders, c.redactQuery, c.redactForm = map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, h := range builtinRedactedHeaders {
		c.redactHeaders[h] = true
	}
	for _, q := range builtinRedactedQuery {
		c.redactQuery[q] = true
	}
	for _, f := range builtinRedactedForm {
		c.redactForm[f] = true
	}
	for i, h := range r.Headers {
		if !headerNameRE.MatchString(h) {
			return simyaml.NodeErrAt(simyaml.Item(simyaml.Child(n, "headers"), i), "redact.headers: %q is not a header name", h)
		}
		c.redactHeaders[strings.ToLower(h)] = true
	}
	for i, q := range r.Query {
		if q == "" {
			return simyaml.NodeErrAt(simyaml.Item(simyaml.Child(n, "query"), i), "redact.query: a name can't be empty")
		}
		c.redactQuery[q] = true
	}
	for i, f := range r.Form {
		if f == "" {
			return simyaml.NodeErrAt(simyaml.Item(simyaml.Child(n, "form"), i), "redact.form: a name can't be empty")
		}
		c.redactForm[f] = true
	}
	return nil
}

func buildClient(s *clientSpec, n *yaml.Node, getenv func(string) string) (*Client, error) {
	at := func(key string) *yaml.Node { return simyaml.OrNode(simyaml.Child(n, key), n) }
	if !ClientIDRE.MatchString(s.ID) {
		return nil, simyaml.NodeErrAt(at("id"), "client id %q must match ^[A-Za-z0-9][A-Za-z0-9._~-]{0,127}$", s.ID)
	}
	cl := &Client{ID: s.ID, Grants: map[string]bool{}, PKCERequired: true}
	if s.SecretEnv != "" {
		if !envNameRE.MatchString(s.SecretEnv) {
			return nil, simyaml.NodeErrAt(at("secret_env"), "client %s: secret_env %q is not an environment variable name", s.ID, s.SecretEnv)
		}
		v := getenv(s.SecretEnv)
		if v == "" {
			return nil, simyaml.NodeErrAt(at("secret_env"), "client %s: the environment variable %s, its secret_env, is not set or is empty; set it to the client secret the application uses", s.ID, s.SecretEnv)
		}
		cl.secret, cl.Confidential = []byte(v), true
	}
	grants := s.Grants
	if grants == nil {
		grants = []string{GrantCode, GrantRefresh}
	}
	if len(grants) == 0 {
		return nil, simyaml.NodeErrAt(at("grants"), "client %s: grants can't be empty; leave it out for authorization_code and refresh_token", s.ID)
	}
	for i, g := range grants {
		switch g {
		case GrantCode, GrantRefresh, GrantClientCredentials:
		default:
			return nil, simyaml.NodeErrAt(simyaml.Item(simyaml.Child(n, "grants"), i), "client %s: grant %q is not one of authorization_code, refresh_token and client_credentials", s.ID, g)
		}
		if cl.Grants[g] {
			return nil, simyaml.NodeErrAt(simyaml.Item(simyaml.Child(n, "grants"), i), "client %s: grant %s is listed twice", s.ID, g)
		}
		cl.Grants[g] = true
	}
	switch {
	case cl.Grants[GrantRefresh] && !cl.Grants[GrantCode]:
		return nil, simyaml.NodeErrAt(at("grants"), "client %s: refresh_token needs authorization_code, the grant that issues refresh tokens", s.ID)
	case cl.Grants[GrantClientCredentials] && !cl.Confidential:
		return nil, simyaml.NodeErrAt(at("grants"), "client %s: client_credentials needs secret_env, since a public client can't authenticate", s.ID)
	}
	switch s.PKCE {
	case "", "required":
	case "optional":
		if !cl.Confidential {
			return nil, simyaml.NodeErrAt(at("pkce"), "client %s: a public client (one without secret_env) must use PKCE, so pkce can't be optional", s.ID)
		}
		cl.PKCERequired = false
	default:
		return nil, simyaml.NodeErrAt(at("pkce"), "client %s: pkce must be required or optional, not %q", s.ID, s.PKCE)
	}
	if cl.Grants[GrantCode] && len(s.RedirectURIs) == 0 {
		return nil, simyaml.NodeErrAt(at("redirect_uris"), "client %s: redirect_uris must list at least one URI for authorization_code", s.ID)
	}
	if !cl.Grants[GrantCode] && (len(s.RedirectURIs) > 0 || len(s.PostLogoutRedirectURIs) > 0) {
		return nil, simyaml.NodeErrAt(at("redirect_uris"), "client %s: redirect URIs need the authorization_code grant", s.ID)
	}
	var err error
	if cl.RedirectURIs, err = uriList(s.RedirectURIs, simyaml.Child(n, "redirect_uris"), s.ID, "redirect_uris"); err != nil {
		return nil, err
	}
	if cl.PostLogoutRedirectURIs, err = uriList(s.PostLogoutRedirectURIs, simyaml.Child(n, "post_logout_redirect_uris"), s.ID, "post_logout_redirect_uris"); err != nil {
		return nil, err
	}
	for i, sc := range s.Scopes {
		if !scopeTokenRE.MatchString(sc) {
			return nil, simyaml.NodeErrAt(simyaml.Item(simyaml.Child(n, "scopes"), i), "client %s: scope %q is not a scope token", s.ID, sc)
		}
		if slices.Contains(cl.Scopes, sc) {
			return nil, simyaml.NodeErrAt(simyaml.Item(simyaml.Child(n, "scopes"), i), "client %s: scope %s is listed twice", s.ID, sc)
		}
		cl.Scopes = append(cl.Scopes, sc)
	}
	if s.Scopes != nil && len(s.Scopes) == 0 {
		return nil, simyaml.NodeErrAt(at("scopes"), "client %s: scopes can't be empty; leave it out to allow any scope", s.ID)
	}
	for i, a := range s.Audience {
		if a == "" || strings.ContainsAny(a, " \t\r\n") {
			return nil, simyaml.NodeErrAt(simyaml.Item(simyaml.Child(n, "audience"), i), "client %s: an audience is a non-empty value without spaces", s.ID)
		}
	}
	if s.Audience != nil && len(s.Audience) == 0 {
		return nil, simyaml.NodeErrAt(at("audience"), "client %s: audience can't be empty; leave it out for the client id", s.ID)
	}
	cl.Audience = s.Audience
	if cl.Audience == nil {
		cl.Audience = []string{cl.ID}
	}
	return cl, nil
}

func uriList(list []string, n *yaml.Node, id, key string) ([]string, error) {
	if len(list) > MaxURIs {
		return nil, simyaml.NodeErrAt(n, "client %s: %s lists %d URIs; at most %d", id, key, len(list), MaxURIs)
	}
	var out []string
	for i, s := range list {
		if why := checkRedirectURI(s); why != "" {
			return nil, simyaml.NodeErrAt(simyaml.Item(n, i), "client %s: %s: %q %s", id, key, s, why)
		}
		if slices.Contains(out, s) {
			return nil, simyaml.NodeErrAt(simyaml.Item(n, i), "client %s: %s lists %q twice", id, key, s)
		}
		out = append(out, s)
	}
	return out, nil
}

func checkRedirectURI(s string) string {
	u, err := url.Parse(s)
	switch {
	case err != nil:
		return "is not a URL"
	case u.Scheme != "http" && u.Scheme != "https":
		return "must be an http or https URL"
	case u.Host == "" || u.Hostname() == "":
		return "has no host"
	case u.User != nil:
		return "can't hold credentials"
	case u.Fragment != "" || strings.Contains(s, "#"):
		return "can't hold a fragment"
	case strings.Contains(u.Hostname(), "*"):
		return "can't hold a wildcard"
	}
	return ""
}

func IsLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func RedirectMatches(registered, given string) bool {
	if registered == given {
		return true
	}
	r, err1 := url.Parse(registered)
	g, err2 := url.Parse(given)
	if err1 != nil || err2 != nil || r.Scheme != "http" || g.Scheme != "http" || !IsLoopbackHost(r.Hostname()) {
		return false
	}
	return r.Hostname() == g.Hostname() && r.EscapedPath() == g.EscapedPath() && r.RawQuery == g.RawQuery && g.User == nil && g.Fragment == "" && !strings.Contains(given, "#")
}

func buildUser(s *userSpec, n *yaml.Node) (*User, error) {
	at := func(key string) *yaml.Node { return simyaml.OrNode(simyaml.Child(n, key), n) }
	if !UserIDRE.MatchString(s.ID) {
		return nil, simyaml.NodeErrAt(at("id"), "user id %q must match ^[a-z][a-z0-9_]{0,62}$", s.ID)
	}
	u := &User{ID: s.ID, Sub: s.Sub, Claims: map[string]any{}}
	if u.Sub == "" {
		u.Sub = s.ID
	}
	if !subRE.MatchString(u.Sub) {
		return nil, simyaml.NodeErrAt(at("sub"), "user %s: sub must be 1 to 255 printable ASCII characters without spaces", s.ID)
	}
	keys := make([]string, 0, len(s.Claims))
	for k := range s.Claims {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch {
		case k == "sub":
			return nil, simyaml.NodeErrAt(at("claims"), "user %s: claims can't set sub; give it as the user's sub", s.ID)
		case slices.Contains(RegisteredClaims, k):
			return nil, simyaml.NodeErrAt(at("claims"), "user %s: claims can't set %s, which the sim sets for each token; a scenario's login step on the fake driver can replace it to check that the application refuses a token", s.ID, k)
		case k == "":
			return nil, simyaml.NodeErrAt(at("claims"), "user %s: a claim name can't be empty", s.ID)
		}
		v, err := jsonValue(s.Claims[k])
		if err != nil {
			return nil, simyaml.NodeErrAt(at("claims"), "user %s: claim %s: %v", s.ID, k, err)
		}
		u.Claims[k] = v
	}
	return u, nil
}

func jsonValue(v any) (any, error) {
	switch x := v.(type) {
	case nil, string, bool, int, int64, uint64, float64:
		return x, nil
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			ev, err := jsonValue(e)
			if err != nil {
				return nil, err
			}
			out[i] = ev
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			ev, err := jsonValue(e)
			if err != nil {
				return nil, err
			}
			out[k] = ev
		}
		return out, nil
	}
	return nil, fmt.Errorf("a %T is not a JSON value; quote it to make it text", v)
}

func (c *Config) buildLifetimes(s lifetimeSpec, n *yaml.Node) error {
	given := map[string]string{"code": s.Code, "access_token": s.AccessToken, "id_token": s.IDToken, "refresh_token": s.RefreshToken}
	for _, r := range LifetimeRanges {
		*c.Lifetimes.field(r.Name) = r.Default
		v := given[r.Name]
		if v == "" {
			continue
		}
		d, err := duration.Parse(v)
		if err != nil || d < r.Min || d > r.Max {
			return simyaml.NodeErrAt(simyaml.OrNode(simyaml.Child(n, r.Name), n), "lifetimes.%s %q must be a duration from %s to %s", r.Name, v, short(r.Min), short(r.Max))
		}
		*c.Lifetimes.field(r.Name) = d
	}
	return nil
}

func short(d time.Duration) string {
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	case d >= time.Second && d%time.Second == 0:
		return fmt.Sprintf("%ds", d/time.Second)
	}
	return d.String()
}
