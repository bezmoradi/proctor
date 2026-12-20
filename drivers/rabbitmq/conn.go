package rabbitmq

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/schema"
	"github.com/bezmoradi/proctor/protocol/urlport"
)

const (
	DialTimeout = 3 * time.Second
	Heartbeat   = 10 * time.Second
	maxCABundle = 1 << 20
	secretURL   = "url"
	secretMgmt  = "management_url"
	shutWait    = 2 * time.Second
)

type binding struct {
	url      string
	host     string
	port     int
	vhost    string
	user     string
	password string
	tls      *tls.Config
	grant    string
	mgmt     *management
}

func parseBinding(raw any, secrets protocol.Secrets) (*binding, error) {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "connection: "+fmt.Sprintf(format, args...))
	}
	fail := func() error {
		return fmt.Errorf("%s (%s)", strings.Join(msgs, "; "), ruleBinding)
	}
	for _, k := range sortedKeys(secrets) {
		if k != secretURL && k != secretMgmt {
			bad("%s_env isn't a key of the rabbitmq driver's binding; its secrets are url_env, the variable that holds the AMQP URI, and management_url_env, the one that holds the management API's URL with a monitoring user", k)
		}
	}
	for _, m := range schema.Check(ConnectionSchema, raw) {
		bad("%s", m)
	}
	if len(msgs) > 0 {
		return nil, fail()
	}
	var c struct {
		CABundle string `json:"ca_bundle"`
	}
	if err := protocol.Decode(raw, &c); err != nil {
		bad("%v", err)
		return nil, fail()
	}
	rawURL, ok := secrets[secretURL]
	if !ok || rawURL == "" {
		bad("url_env is missing; name the environment variable that holds the AMQP URI, such as amqp://proctor:<password>@127.0.0.1:5672/%%2F")
		return nil, fail()
	}
	b := &binding{url: rawURL}
	if why := b.parse(); why != "" {
		bad("the AMQP URI in url_env %s", why)
		return nil, fail()
	}
	if raw, ok := secrets[secretMgmt]; ok {
		m, why := parseManagement(raw)
		if why != "" {
			bad("the management API URL in management_url_env %s", why)
			return nil, fail()
		}
		b.mgmt = m
	}
	switch {
	case c.CABundle != "" && b.tls == nil && (b.mgmt == nil || b.mgmt.tls == nil):
		bad("ca_bundle is set but neither the AMQP URI nor the management API URL uses TLS; use amqps or https")
	case c.CABundle != "" && !filepath.IsAbs(c.CABundle):
		bad("ca_bundle must be an absolute path")
	case c.CABundle != "":
		pool, err := readCABundle(c.CABundle)
		if err != nil {
			bad("ca_bundle %s: %v", c.CABundle, err)
			break
		}
		if b.tls != nil {
			b.tls.RootCAs = pool
		}
		if b.mgmt != nil && b.mgmt.tls != nil {
			b.mgmt.tls.RootCAs = pool
		}
	}
	if len(msgs) > 0 {
		return nil, fail()
	}
	return b, nil
}

func (b *binding) parse() string {
	if strings.ContainsFunc(b.url, unicode.IsSpace) || strings.ContainsFunc(b.url, unicode.IsControl) {
		return "holds a space or a control character"
	}
	u, err := url.Parse(b.url)
	if err != nil {
		return "isn't a valid URL; percent-encode a reserved character, such as @, : or /, in the user name or password"
	}
	switch {
	case u.Scheme != "amqp" && u.Scheme != "amqps":
		return "must start with amqp:// or amqps://"
	case u.Opaque != "" || u.Host == "" || u.Hostname() == "":
		return "must name a host, as amqp://<user>:<password>@<host>[:<port>]/<vhost>"
	case urlport.Check(u) != nil:
		return "has an invalid " + urlport.Check(u).Error()
	case u.RawQuery != "" || u.ForceQuery:
		return "can't hold query parameters; give the CA as ca_bundle in the binding, and the driver sets its own timeouts"
	case u.Fragment != "":
		return "can't hold a fragment"
	case u.User == nil || u.User.Username() == "":
		return "must name a user, as amqp://<user>:<password>@<host>; the driver never falls back to RabbitMQ's guest user"
	}
	pw, hasPW := u.User.Password()
	if !hasPW || pw == "" {
		return "must hold the user's password"
	}
	uri, err := amqp.ParseURI(b.url)
	if err != nil {
		return "isn't a valid AMQP URI; percent-encode a reserved character, such as @, : or /, in the user name or password"
	}
	if uri.Port < 1 || uri.Port > 65535 {
		return "names a port outside 1 to 65535"
	}
	b.host, b.port, b.vhost, b.user, b.password = uri.Host, uri.Port, uri.Vhost, uri.Username, uri.Password
	if u.Scheme == "amqps" {
		b.tls = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: uri.Host}
	}
	return ""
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

func (b *binding) where() string {
	scheme := "amqp"
	if b.tls != nil {
		scheme = "amqps"
	}
	return fmt.Sprintf("%s://%s/%s", scheme, net.JoinHostPort(b.host, strconv.Itoa(b.port)), url.PathEscape(b.vhost))
}

func (b *binding) scrub(s string) string {
	secrets := []string{b.url, b.password, url.QueryEscape(b.password), url.PathEscape(b.password)}
	if b.mgmt != nil {
		secrets = append(secrets, b.mgmt.raw, b.mgmt.password, url.QueryEscape(b.mgmt.password), url.PathEscape(b.mgmt.password))
	}
	for _, secret := range secrets {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[redacted]")
		}
	}
	return s
}

func (d *Driver) connection(ctx context.Context) (*amqp.Connection, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.amqp != nil && !d.amqp.IsClosed() {
		return d.amqp, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	timeout := DialTimeout
	if dl, ok := ctx.Deadline(); ok {
		timeout = min(timeout, max(time.Until(dl), 100*time.Millisecond))
	}
	cfg := amqp.Config{
		Heartbeat:  Heartbeat,
		Locale:     "en_US",
		Properties: amqp.Table{"connection_name": "proctor-driver-rabbitmq", "product": "proctor-driver-rabbitmq", "version": Version},
		Dial:       amqp.DefaultDial(timeout),
	}
	if d.conn.tls != nil {
		cfg.TLSClientConfig = d.conn.tls.Clone()
	}
	c, err := amqp.DialConfig(d.conn.url, cfg)
	if err != nil {
		return nil, err
	}
	d.amqp = c
	return c, nil
}

func await(ctx context.Context, ch *amqp.Channel, f func() error) error {
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		go closeQuietly(ch)
		return ctx.Err()
	}
}

func closeQuietly(ch *amqp.Channel) {
	if ch != nil && !ch.IsClosed() {
		_ = ch.Close()
	}
}

func code(err error) int {
	if err == nil {
		return 0
	}
	if ae, ok := errors.AsType[*amqp.Error](err); ok {
		return ae.Code
	}
	return -1
}

func (b *binding) classify(ctx context.Context, err error, what string) *protocol.Error {
	var (
		ae      *amqp.Error
		ne      net.Error
		verify  *tls.CertificateVerificationError
		unknown x509.UnknownAuthorityError
		host    x509.HostnameError
		invalid x509.CertificateInvalidError
		record  tls.RecordHeaderError
	)
	switch {
	case errors.Is(err, amqp.ErrCredentials):
		return protocol.Lastingf(protocol.CauseUnreachable, "%s: the server refused the URI's user name and password", what)
	case errors.Is(err, amqp.ErrVhost):
		return protocol.Lastingf(protocol.CauseUnreachable, "%s: user %s has no access to vhost %s; grant it with rabbitmqctl set_permissions -p <vhost> <user> ...", what, b.user, b.vhost)
	case errors.Is(err, amqp.ErrSASL):
		return protocol.Lastingf(protocol.CauseUnreachable, "%s: the server offers no login the driver speaks (PLAIN or AMQPLAIN)", what)
	case errors.As(err, &ae):
		msg := b.scrub(ae.Reason)
		switch ae.Code {
		case amqp.AccessRefused:
			return protocol.Lastingf(protocol.CauseQueryError, "%s: RabbitMQ refused it (403 %s); grant user %s the permissions the driver needs, with %s", what, msg, b.user, b.grant)
		case amqp.NotFound:
			return protocol.Errorf(protocol.CauseQueryError, "%s: RabbitMQ answered 404 %s", what, msg)
		case amqp.ConnectionForced:
			return protocol.Errorf(protocol.CauseUnreachable, "%s: the server closed the connection (320 %s)", what, msg)
		}
		if ae == amqp.ErrClosed {
			return protocol.Errorf(protocol.CauseUnreachable, "%s: the connection to the server is closed", what)
		}
		return protocol.Errorf(protocol.CauseQueryError, "%s: RabbitMQ answered %d %s", what, ae.Code, msg)
	case errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil || (errors.As(err, &ne) && ne.Timeout()):
		return protocol.Errorf(protocol.CauseTimeout, "%s: timed out", what)
	case errors.As(err, &verify) || errors.As(err, &unknown) || errors.As(err, &host) || errors.As(err, &invalid):
		return protocol.Lastingf(protocol.CauseUnreachable, "%s: the server's TLS certificate isn't trusted (set ca_bundle to the CA that signed it): %s", what, b.scrub(err.Error()))
	case errors.As(err, &record):
		return protocol.Lastingf(protocol.CauseUnreachable, "%s: the server doesn't speak TLS; use amqp:// for a plain port", what)
	}
	return protocol.Errorf(protocol.CauseUnreachable, "%s: %s", what, b.scrub(err.Error()))
}
