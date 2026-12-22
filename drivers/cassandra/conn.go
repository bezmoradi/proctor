package cassandra

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	gocql "github.com/apache/cassandra-gocql-driver/v2"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	MaxRows        = 10000
	MaxBytes       = 12 << 20
	PageSize       = 1000
	ConnectTimeout = 5 * time.Second
	maxHosts       = 16
	maxCABundle    = 1 << 20
	deadlineMargin = 250 * time.Millisecond
	minStatement   = 10 * time.Millisecond
	defaultPort    = 9042
)

type connection struct {
	Hosts      []string `json:"hosts"`
	Datacenter string   `json:"datacenter"`
	Username   string   `json:"username"`
	TLS        bool     `json:"tls"`
	CABundle   string   `json:"ca_bundle"`
}

type binding struct {
	c        connection
	user     string
	password string
	tls      *tls.Config
}

func parseBinding(raw any, secrets protocol.Secrets, conns map[string]*conn) (*binding, error) {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "connection: "+fmt.Sprintf(format, args...))
	}
	fail := func() error {
		return fmt.Errorf("%s (%s)", strings.Join(msgs, "; "), ruleBinding)
	}
	keys := make([]string, 0, len(secrets))
	for k := range secrets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if k != "username" && k != "password" {
			bad("%s_env isn't a key of the cassandra driver's binding; its secrets are username_env and password_env", k)
		}
	}
	if m := schema.Check(ConnectionSchema, raw); len(m) > 0 {
		for _, s := range m {
			bad("%s", s)
		}
		return nil, fail()
	}
	var c connection
	if err := protocol.Decode(raw, &c); err != nil {
		bad("%v", err)
		return nil, fail()
	}
	switch {
	case len(c.Hosts) == 0:
		bad("hosts must list at least one host or host:port of the cluster, such as 127.0.0.1:9042")
	case len(c.Hosts) > maxHosts:
		bad("hosts lists %d hosts; at most %d are allowed", len(c.Hosts), maxHosts)
	}
	for i, h := range c.Hosts {
		if why := hostProblem(h); why != "" {
			bad("hosts[%d] %q %s", i, h, why)
		}
	}
	if c.Datacenter != "" && (strings.TrimSpace(c.Datacenter) != c.Datacenter || strings.ContainsFunc(c.Datacenter, unicode.IsControl)) {
		bad("datacenter %q has a leading or trailing space or a control character; remove it", c.Datacenter)
	}
	user, password := c.Username, secrets["password"]
	if secrets["username"] != "" {
		user = secrets["username"]
	}
	switch {
	case user == "":
		bad("give username or username_env, the role the driver logs in as, so it can check that the role only reads")
	case strings.ContainsFunc(user, unicode.IsControl):
		bad("the username holds a control character")
	}
	if password == "" {
		bad("give password_env, the variable that holds the role's password")
	}
	if c.CABundle != "" && !c.TLS {
		bad("ca_bundle is set but tls isn't true; set tls: true, or leave ca_bundle out")
	}
	if c.CABundle != "" && !filepath.IsAbs(c.CABundle) {
		bad("ca_bundle must be an absolute path")
	}
	if c.Datacenter == "" {
		var local []string
		for _, name := range sortedConns(conns) {
			if strings.HasPrefix(conns[name].level, "local_") {
				local = append(local, fmt.Sprintf("connection %s reads at %s", name, conns[name].level))
			}
		}
		if len(local) > 0 {
			bad("%s, which counts replicas in one data center only; name it with datacenter, so every read goes to that data center", strings.Join(local, ", "))
		}
	}
	if len(msgs) > 0 {
		return nil, fail()
	}
	b := &binding{c: c, user: user, password: password}
	if c.TLS {
		cfg := &tls.Config{MinVersion: tls.VersionTLS12}
		if c.CABundle != "" {
			pool, err := readCABundle(c.CABundle)
			if err != nil {
				bad("ca_bundle %s: %v; give the path of a PEM file of at most 1 MiB", c.CABundle, err)
				return nil, fail()
			}
			cfg.RootCAs = pool
		}
		b.tls = cfg
	}
	return b, nil
}

func sortedConns(m map[string]*conn) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func hostProblem(h string) string {
	if h == "" || strings.ContainsFunc(h, unicode.IsControl) || strings.ContainsAny(h, " /@") {
		return "must be a host or host:port without a space, /, @ or control character"
	}
	host, port, err := net.SplitHostPort(h)
	if err != nil {
		if strings.Count(h, ":") > 0 && net.ParseIP(h) == nil {
			return "must be a host or host:port"
		}
		return ""
	}
	if host == "" {
		return "has no host"
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "has a port that isn't a number from 1 to 65535"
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

func (b *binding) hostsText() string {
	return strings.Join(b.c.Hosts, ", ")
}

func (b *binding) scrub(s string) string {
	if b != nil && b.password != "" {
		s = strings.ReplaceAll(s, b.password, "[redacted]")
	}
	return s
}

type recorder struct {
	inner gocql.Authenticator
	asked *atomic.Bool
}

func (r recorder) Challenge(req []byte) ([]byte, gocql.Authenticator, error) {
	r.asked.Store(true)
	resp, next, err := r.inner.Challenge(req)
	if next != nil {
		next = recorder{inner: next, asked: r.asked}
	}
	return resp, next, err
}

func (r recorder) Success(data []byte) error {
	return r.inner.Success(data)
}

type conn struct {
	name     string
	keyspace string
	tables   []string
	timeout  time.Duration
	level    string
	bind     *binding
	session  *gocql.Session
	asked    atomic.Bool
}

var consistencies = map[string]gocql.Consistency{
	"all":          gocql.All,
	"each_quorum":  gocql.EachQuorum,
	"local_one":    gocql.LocalOne,
	"local_quorum": gocql.LocalQuorum,
	"one":          gocql.One,
	"quorum":       gocql.Quorum,
	"three":        gocql.Three,
	"two":          gocql.Two,
}

func (c *conn) cluster() *gocql.ClusterConfig {
	b := c.bind
	hosts := make([]string, len(b.c.Hosts))
	copy(hosts, b.c.Hosts)
	cfg := gocql.NewCluster(hosts...)
	cfg.Port = defaultPort
	cfg.Keyspace = c.keyspace
	cfg.Consistency = consistencies[c.level]
	cfg.ConnectTimeout = ConnectTimeout
	cfg.Timeout = MaxTimeout
	cfg.NumConns = 1
	cfg.PageSize = PageSize
	cfg.ReconnectionPolicy = &gocql.ConstantReconnectionPolicy{MaxRetries: 1, Interval: time.Second}
	cfg.MaxWaitSchemaAgreement = ConnectTimeout
	cfg.Authenticator = recorder{inner: gocql.PasswordAuthenticator{Username: b.user, Password: b.password}, asked: &c.asked}
	if b.c.Datacenter != "" {
		cfg.PoolConfig.HostSelectionPolicy = gocql.TokenAwareHostPolicy(gocql.DCAwareRoundRobinPolicy(b.c.Datacenter))
	}
	if b.tls != nil {
		cfg.SslOpts = &gocql.SslOptions{Config: b.tls.Clone(), EnableHostVerification: true}
	}
	return cfg
}

func (c *conn) open(ctx context.Context) error {
	if c.session != nil && !c.session.Closed() {
		return nil
	}
	c.drop()
	if c.bind == nil {
		return protocol.Lastingf(protocol.CauseNotConfigured, "connection %s: the binding gives no hosts", c.name)
	}
	ctx, cancel := context.WithTimeout(ctx, ConnectTimeout)
	defer cancel()
	type made struct {
		s   *gocql.Session
		err error
	}
	done := make(chan made, 1)
	c.asked.Store(false)
	cfg := c.cluster()
	go func() {
		s, err := cfg.CreateSession()
		done <- made{s, err}
	}()
	select {
	case m := <-done:
		if m.err != nil {
			what := fmt.Sprintf("connection %s to %s", c.name, c.bind.hostsText())
			if errors.Is(m.err, gocql.ErrNoConnectionsStarted) && c.keyspaceMissing(ctx) {
				return protocol.Errorf(protocol.CauseUnreachable, "%s: keyspace %s doesn't exist (yet), so the driver can't open a session in it", what, c.keyspace)
			}
			e := c.classify(ctx, m.err, what)
			if e.Data.Cause != protocol.CauseTimeout {
				e.Data.Cause = protocol.CauseUnreachable
			}
			return e
		}
		c.session = m.s
		return nil
	case <-ctx.Done():
		go func() {
			if m := <-done; m.s != nil {
				m.s.Close()
			}
		}()
		return protocol.Errorf(protocol.CauseTimeout, "connection %s to %s: connecting timed out after %s", c.name, c.bind.hostsText(), duration.Format(ConnectTimeout))
	}
}

func (c *conn) keyspaceMissing(ctx context.Context) bool {
	cfg := c.cluster()
	cfg.Keyspace = ""
	done := make(chan bool, 1)
	go func() {
		s, err := cfg.CreateSession()
		if err != nil {
			done <- false
			return
		}
		defer s.Close()
		var name string
		err = s.Query("SELECT keyspace_name FROM system_schema.keyspaces WHERE keyspace_name = ?", c.keyspace).Consistency(gocql.One).ScanContext(ctx, &name)
		done <- errors.Is(err, gocql.ErrNotFound)
	}()
	select {
	case missing := <-done:
		return missing
	case <-ctx.Done():
		return false
	}
}

func (c *conn) drop() {
	if c.session == nil {
		return
	}
	c.session.Close()
	c.session = nil
}

func (c *conn) ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, ConnectTimeout)
	defer cancel()
	if err := c.open(ctx); err != nil {
		return err
	}
	var version string
	if err := c.session.Query("SELECT release_version FROM system.local").Consistency(gocql.One).ScanContext(ctx, &version); err != nil {
		return c.classify(ctx, err, "connection "+c.name)
	}
	return nil
}

func callTimeout(ctx context.Context, limit time.Duration) (time.Duration, error) {
	t := limit
	if dl, ok := ctx.Deadline(); ok {
		if left := time.Until(dl) - deadlineMargin; left < t {
			t = left
		}
	}
	if t < minStatement {
		return 0, protocol.Errorf(protocol.CauseTimeout, "the deadline leaves no time to run the query")
	}
	return t, nil
}

func requestError(err error) (gocql.RequestError, bool) {
	if re, ok := errors.AsType[gocql.RequestError](err); ok {
		return re, true
	}
	return nil, false
}

func (c *conn) classify(ctx context.Context, err error, what string) *protocol.Error {
	if strings.Contains(err.Error(), "and/or password are incorrect") {
		return protocol.Lastingf(protocol.CauseUnreachable, "%s: the cluster refused the binding's username and password: %s", what, c.bind.scrub(err.Error()))
	}
	if re, ok := requestError(err); ok {
		msg := c.bind.scrub(re.Message())
		switch re.Code() {
		case gocql.ErrCodeCredentials:
			return protocol.Lastingf(protocol.CauseUnreachable, "%s: the cluster refused the binding's username and password: %s", what, msg)
		case gocql.ErrCodeReadTimeout:
			return protocol.Errorf(protocol.CauseTimeout, "%s: %s (Cassandra error 0x%04x); too few replicas answered at %s in the server's read_request_timeout", what, msg, re.Code(), strings.ToUpper(c.level))
		case gocql.ErrCodeUnavailable:
			return protocol.Errorf(protocol.CauseUnreachable, "%s: %s (Cassandra error 0x%04x); too few replicas are up to read at %s, the connection's consistency", what, msg, re.Code(), strings.ToUpper(c.level))
		case gocql.ErrCodeOverloaded, gocql.ErrCodeBootstrapping:
			return protocol.Errorf(protocol.CauseUnreachable, "%s: %s (Cassandra error 0x%04x)", what, msg, re.Code())
		}
		return protocol.Errorf(protocol.CauseQueryError, "%s: %s (Cassandra error 0x%04x)", what, msg, re.Code())
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil || errors.Is(err, gocql.ErrTimeoutNoResponse):
		return protocol.Errorf(protocol.CauseTimeout, "%s: timed out; the driver stops a query at connection %s's timeout of %s, or sooner when the step's deadline comes first, so give a slower query a longer timeout in the cassandra driver's policy in proctor.yaml", what, c.name, duration.Format(c.timeout))
	}
	return protocol.Errorf(protocol.CauseUnreachable, "%s: %s", what, c.bind.scrub(err.Error()))
}

func (c *conn) query(ctx context.Context, stmt string, args []any) ([]string, []map[string]any, error) {
	if err := c.open(ctx); err != nil {
		return nil, nil, err
	}
	timeout, err := callTimeout(ctx, c.timeout)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var bindErr error
	q := c.session.Query(stmt).Consistency(consistencies[c.level]).PageSize(PageSize).Idempotent(true)
	q = q.Binding(func(info *gocql.QueryInfo) ([]any, error) {
		vals, err := bindArgs(info.Args, args)
		bindErr = err
		return vals, err
	})
	iter := q.IterContext(ctx)
	rr := newRowReader(iter.Columns())
	var rows []map[string]any
	size := 0
	var stop *protocol.Error
	for iter.Scan(rr.dest...) {
		if len(rows) == MaxRows {
			stop = protocol.Errorf(protocol.CauseUnsupportedResult, "query returned more than %d rows; narrow it with WHERE or LIMIT", MaxRows)
			break
		}
		row, err := rr.row()
		if err != nil {
			stop = protocol.Errorf(protocol.CauseUnsupportedResult, "%v", err)
			break
		}
		b, err := json.Marshal(row)
		if err != nil {
			stop = protocol.Errorf(protocol.CauseUnsupportedResult, "row %d can't be written as JSON: %v", len(rows), err)
			break
		}
		if size += len(b); size > MaxBytes {
			stop = protocol.Errorf(protocol.CauseResponseTooLarge, "query returned more than %d MiB of rows as JSON; select fewer columns or rows", MaxBytes>>20)
			break
		}
		rows = append(rows, row)
	}
	closeErr := iter.Close()
	if stop != nil {
		return nil, nil, stop
	}
	if bindErr != nil {
		return nil, nil, protocol.Errorf(protocol.CauseInvalidRequest, "%v; nothing was read", bindErr)
	}
	if closeErr != nil {
		return nil, nil, c.classify(ctx, closeErr, "query")
	}
	return rr.names, rows, nil
}
