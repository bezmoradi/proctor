package mongodb

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readconcern"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/connstring"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	QueryTimeout   = 5 * time.Second
	MaxTimeout     = time.Minute
	ConnectTimeout = 5 * time.Second
	deadlineMargin = 250 * time.Millisecond
	minQuery       = 10 * time.Millisecond
)

var refusedOptions = map[string]string{
	"readpreference":                       "the driver reads from the primary",
	"readpreferencetags":                   "the driver reads from the primary",
	"maxstalenessseconds":                  "the driver reads from the primary",
	"maxstaleness":                         "the driver reads from the primary",
	"readconcernlevel":                     "the driver reads with read concern local",
	"tlsinsecure":                          "it turns off certificate checks",
	"sslinsecure":                          "it turns off certificate checks",
	"tlsallowinvalidcertificates":          "it turns off certificate checks",
	"tlsallowinvalidhostnames":             "it turns off certificate checks",
	"tlsdisablecertificaterevocationcheck": "it turns off certificate checks",
	"tlsdisableocspendpointcheck":          "it turns off certificate checks",
	"tlscafile":                            "give the CA bundle as the binding's ca_bundle",
	"sslcertificateauthorityfile":          "give the CA bundle as the binding's ca_bundle",
}

type conn struct {
	name        string
	database    string
	collections []string
	timeout     time.Duration
	opts        *options.ClientOptions
	secrets     []string
	client      *mongo.Client
}

func bind(names []string, conns map[string]*conn, connection any, secrets protocol.Secrets) error {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "binding: "+fmt.Sprintf(format, args...))
	}
	fail := func() error {
		return protocol.Errorf(protocol.CauseInvalidRequest, "%s (%s)", strings.Join(msgs, "; "), BindingRule)
	}
	if m := schema.Check(ConnectionSchema, connection); len(m) > 0 {
		for _, s := range m {
			bad("%s", s)
		}
		bad("the binding takes <name>_uri_env for each connection and an optional ca_bundle")
		return fail()
	}
	var b struct {
		CABundle string `json:"ca_bundle"`
	}
	if err := protocol.Decode(connection, &b); err != nil {
		bad("%v", err)
		return fail()
	}
	keys := make([]string, 0, len(secrets))
	for k := range secrets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		name, ok := strings.CutSuffix(k, uriSuffix)
		if _, declared := conns[name]; !ok || !declared {
			bad("%s_env doesn't name a connection declared in the policy (expected <name>_uri_env for one of: %s)", k, strings.Join(names, ", "))
		}
	}
	var pool *x509.CertPool
	if b.CABundle != "" {
		var err error
		if !filepath.IsAbs(b.CABundle) {
			bad("ca_bundle must be an absolute path")
		} else if pool, err = readCABundle(b.CABundle); err != nil {
			bad("ca_bundle %s: %v", b.CABundle, err)
		}
	}
	anyTLS := false
	for _, name := range names {
		c := conns[name]
		uri := secrets[name+uriSuffix]
		if uri == "" {
			bad("connection %s has no URI; set %s%s_env to an environment variable that holds its mongodb:// URI", name, name, uriSuffix)
			continue
		}
		c.secrets = []string{uri}
		cs, err := connstring.ParseAndValidate(uri)
		if err != nil {
			bad("connection %s: the URI doesn't parse: %s; correct the URI in the variable", name, c.scrub(err.Error()))
			continue
		}
		if cs.PasswordSet && cs.Password != "" {
			c.secrets = append(c.secrets, cs.Password)
		}
		var refused []string
		written := optionNames(uri)
		for _, k := range sortedKeys(cs.Options) {
			if why, ok := refusedOptions[k]; ok {
				refused = append(refused, fmt.Sprintf("%s (%s)", written(k), why))
			}
		}
		for _, k := range sortedKeys(cs.UnknownOptions) {
			if _, said := refusedOptions[k]; said {
				continue
			}
			refused = append(refused, fmt.Sprintf("%s (not an option the Go driver knows, so it would be ignored)", written(k)))
		}
		switch len(refused) {
		case 0:
		case 1:
			bad("connection %s: the URI sets %s; leave it out", name, refused[0])
			continue
		default:
			bad("connection %s: the URI sets %s; leave them out", name, strings.Join(refused, ", "))
			continue
		}
		if cs.Username == "" && cs.AuthMechanism == "" {
			bad("connection %s: the URI gives no user; give the read-only user the role check needs, as mongodb://<user>:<password>@<host>/", name)
			continue
		}
		opts := options.Client().ApplyURI(uri).
			SetAppName("proctor").
			SetReadPreference(readpref.Primary()).
			SetReadConcern(readconcern.Local()).
			SetConnectTimeout(ConnectTimeout).
			SetServerSelectionTimeout(ConnectTimeout).
			SetMaxPoolSize(2).
			SetRetryWrites(false)
		usesTLS := cs.SSL
		if usesTLS {
			anyTLS = true
			if pool != nil {
				opts.SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool})
			}
		}
		c.opts = opts
	}
	if b.CABundle != "" && !anyTLS && len(msgs) == 0 {
		bad("ca_bundle is set, but no connection's URI turns on TLS; add tls=true to the URI, or leave ca_bundle out")
	}
	if len(msgs) > 0 {
		return fail()
	}
	return nil
}

func readCABundle(path string) (*x509.CertPool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("can't be read")
	}
	defer f.Close()
	pem, err := io.ReadAll(io.LimitReader(f, maxCABundle+1))
	switch {
	case err != nil:
		return nil, errors.New("can't be read")
	case len(pem) > maxCABundle:
		return nil, fmt.Errorf("is larger than %d bytes", maxCABundle)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("holds no PEM certificate")
	}
	return pool, nil
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var urlPassword = regexp.MustCompile(`(://[^:/@\s]*):[^@\s]*@`)

func (c *conn) scrub(s string) string {
	for _, secret := range c.secrets {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[redacted]")
		}
	}
	return urlPassword.ReplaceAllString(s, "$1:[redacted]@")
}

var lastingCodes = map[int32]bool{13: true, 18: true, 26: true, 8000: true}

func (c *conn) classify(err error, what string) *protocol.Error {
	var ce mongo.CommandError
	var se mongo.ServerError
	switch {
	case errors.As(err, &ce) && ce.Code == 50:
		return protocol.Errorf(protocol.CauseTimeout, "%s: %s; the driver stops a query at connection %s's timeout of %s, or sooner when the step's deadline comes first, so give a slower query a longer timeout in the mongodb driver's policy in proctor.yaml", what, c.scrub(ce.Message), c.name, duration.Format(c.timeout))
	case mongo.IsTimeout(err) || errors.Is(err, context.DeadlineExceeded):
		return protocol.Errorf(protocol.CauseTimeout, "%s: timed out", what)
	case errors.As(err, &ce):
		e := protocol.Errorf(protocol.CauseQueryError, "%s: %s (code %d %s)", what, c.scrub(ce.Message), ce.Code, ce.Name)
		e.Data.Lasting = lastingCodes[ce.Code]
		return e
	case errors.As(err, &se) && !mongo.IsNetworkError(err):
		return protocol.Errorf(protocol.CauseQueryError, "%s: %s", what, c.scrub(err.Error()))
	}
	msg := c.scrub(err.Error())
	if strings.Contains(msg, "auth error") || strings.Contains(msg, "AuthenticationFailed") {
		return protocol.Lastingf(protocol.CauseUnreachable, "%s: %s", what, msg)
	}
	return protocol.Errorf(protocol.CauseUnreachable, "%s: %s", what, msg)
}

func (c *conn) open() (*mongo.Client, error) {
	if c.client != nil {
		return c.client, nil
	}
	if c.opts == nil {
		return nil, protocol.Lastingf(protocol.CauseNotConfigured, "connection %s has no URI in the binding", c.name)
	}
	client, err := mongo.Connect(c.opts)
	if err != nil {
		return nil, protocol.Lastingf(protocol.CauseUnreachable, "connection %s: %s", c.name, c.scrub(err.Error()))
	}
	c.client = client
	return client, nil
}

func (c *conn) drop() {
	if c.client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = c.client.Disconnect(ctx)
	c.client = nil
}

func (c *conn) deadline(ctx context.Context) (context.Context, context.CancelFunc, error) {
	t := c.timeout
	if dl, ok := ctx.Deadline(); ok {
		if left := time.Until(dl) - deadlineMargin; left < t {
			t = left
		}
	}
	if t < minQuery {
		return nil, nil, protocol.Errorf(protocol.CauseTimeout, "the deadline leaves no time to run the query")
	}
	ctx, cancel := context.WithTimeout(ctx, t)
	return ctx, cancel, nil
}

func (c *conn) ping(ctx context.Context) error {
	client, err := c.open()
	if err != nil {
		return err
	}
	ctx, cancel, err := c.deadline(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	var hello struct {
		Primary bool `bson:"isWritablePrimary"`
	}
	if err := client.Database(c.database).RunCommand(ctx, map[string]any{"hello": 1}).Decode(&hello); err != nil {
		e := c.classify(err, "connection "+c.name)
		if e.Data.Cause == protocol.CauseQueryError {
			e.Data.Cause = protocol.CauseUnreachable
		}
		return e
	}
	if !hello.Primary {
		return protocol.Errorf(protocol.CauseUnreachable, "connection %s: the server isn't a writable primary, so a read could miss what the primary acknowledged; name the primary, or leave directConnection out of the URI so the driver finds it", c.name)
	}
	return nil
}

func optionNames(uri string) func(string) string {
	names := map[string]string{}
	if _, after, ok := strings.Cut(uri, "?"); ok {
		for _, pair := range strings.FieldsFunc(after, func(r rune) bool { return r == '&' || r == ';' }) {
			key, _, _ := strings.Cut(pair, "=")
			if k, err := url.QueryUnescape(key); err == nil && k != "" {
				names[strings.ToLower(k)] = k
			}
		}
	}
	return func(lower string) string {
		if k, ok := names[lower]; ok {
			return k
		}
		return lower
	}
}
