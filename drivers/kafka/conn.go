package kafka

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"github.com/twmb/franz-go/pkg/sasl"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/plural"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	DialTimeout    = 3 * time.Second
	maxCABundle    = 1 << 20
	maxServers     = 16
	secretUser     = "username"
	secretPassword = "password"
	mechPlain      = "PLAIN"
	mechSHA256     = "SCRAM-SHA-256"
	mechSHA512     = "SCRAM-SHA-512"
	clientID       = "proctor"
)

type connection struct {
	Servers   []string `json:"bootstrap_servers"`
	Mechanism string   `json:"sasl_mechanism"`
	Username  string   `json:"username"`
	TLS       bool     `json:"tls"`
	CABundle  string   `json:"ca_bundle"`
}

type binding struct {
	c        connection
	username string
	password string
	tls      *tls.Config
}

func parseBinding(raw any, secrets protocol.Secrets) (*binding, error) {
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
		if k != secretUser && k != secretPassword {
			bad("%s_env isn't a key of the kafka driver's binding; its secrets are password_env, the variable that holds the SASL password, and username_env, which may hold the SASL user instead of username", k)
		}
	}
	if m := schema.Check(ConnectionSchema, raw); len(m) > 0 {
		for _, s := range m {
			bad("%s", s)
		}
		return nil, fail()
	}
	if len(msgs) > 0 {
		return nil, fail()
	}
	var c connection
	if err := protocol.Decode(raw, &c); err != nil {
		bad("%v", err)
		return nil, fail()
	}
	switch {
	case len(c.Servers) == 0:
		bad("bootstrap_servers must list at least one host:port")
	case len(c.Servers) > maxServers:
		bad("bootstrap_servers lists %d servers; at most %d are allowed", len(c.Servers), maxServers)
	}
	seen := map[string]int{}
	for i, s := range c.Servers {
		if why := addressProblem(s); why != "" {
			bad("bootstrap_servers[%d] %q %s", i, s, why)
			continue
		}
		if j, dup := seen[s]; dup {
			bad("bootstrap_servers[%d] repeats bootstrap_servers[%d] (%s)", i, j, s)
		}
		seen[s] = i
	}
	user, password := c.Username, secrets[secretPassword]
	if u, ok := secrets[secretUser]; ok {
		user = u
	}
	if strings.ContainsFunc(user, unicode.IsControl) {
		bad("the SASL user can't hold a control character")
	}
	switch {
	case c.Mechanism == "" && (user != "" || password != ""):
		bad("username and password_env are set without sasl_mechanism; set it to %s, %s or %s, as the brokers' listener expects", mechPlain, mechSHA256, mechSHA512)
	case c.Mechanism != "" && (user == "" || password == ""):
		bad("sasl_mechanism %s needs the SASL user, in username or username_env, and password_env, the variable that holds its password", c.Mechanism)
	}
	if c.CABundle != "" && !c.TLS {
		bad("ca_bundle is set but tls isn't true; set tls: true, or leave ca_bundle out")
	}
	if c.CABundle != "" && !filepath.IsAbs(c.CABundle) {
		bad("ca_bundle must be an absolute path")
	}
	if len(msgs) > 0 {
		return nil, fail()
	}
	b := &binding{c: c, username: user, password: password}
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

func addressProblem(a string) string {
	host, port, err := net.SplitHostPort(a)
	switch {
	case err != nil || host == "" || port == "":
		return "must be host:port"
	case strings.ContainsFunc(a, unicode.IsControl) || strings.ContainsAny(a, "/ "):
		return "can't hold a /, a space or a control character"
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

func (b *binding) mechanism() sasl.Mechanism {
	switch b.c.Mechanism {
	case mechPlain:
		return plain.Auth{User: b.username, Pass: b.password}.AsMechanism()
	case mechSHA256:
		return scram.Auth{User: b.username, Pass: b.password}.AsSha256Mechanism()
	case mechSHA512:
		return scram.Auth{User: b.username, Pass: b.password}.AsSha512Mechanism()
	}
	return nil
}

func (b *binding) options(extra ...kgo.Opt) []kgo.Opt {
	opts := []kgo.Opt{
		kgo.SeedBrokers(b.c.Servers...),
		kgo.ClientID(clientID),
		kgo.DialTimeout(DialTimeout),
		kgo.DisableClientMetrics(),
		kgo.RetryTimeout(CallTimeout),
	}
	if b.tls != nil {
		opts = append(opts, kgo.DialTLSConfig(b.tls.Clone()))
	}
	if m := b.mechanism(); m != nil {
		opts = append(opts, kgo.SASL(m))
	}
	return append(opts, extra...)
}

func (b *binding) where() string {
	return strings.Join(b.c.Servers, ", ")
}

func (b *binding) scrub(s string) string {
	if b.password != "" {
		s = strings.ReplaceAll(s, b.password, "[redacted]")
	}
	return s
}

func (b *binding) classify(ctx context.Context, err error, what string) *protocol.Error {
	if ke, ok := errors.AsType[*kerr.Error](err); ok {
		msg := b.scrub(err.Error())
		switch ke {
		case kerr.SaslAuthenticationFailed, kerr.IllegalSaslState, kerr.UnsupportedSaslMechanism:
			return protocol.Lastingf(protocol.CauseUnreachable, "%s: the brokers refused the binding's SASL login: %s", what, msg)
		case kerr.TopicAuthorizationFailed, kerr.ClusterAuthorizationFailed, kerr.GroupAuthorizationFailed, kerr.TransactionalIDAuthorizationFailed:
			return protocol.Lastingf(protocol.CauseQueryError, "%s: the user lacks an ACL the driver needs (Describe on every policy topic and on each group of read_groups and ready_groups, Read on read_topics, Write on produce_topics): %s", what, msg)
		case kerr.UnknownTopicOrPartition:
			return protocol.Lastingf(protocol.CauseQueryError, "%s: the topic doesn't exist; the driver never creates topics: %s", what, msg)
		}
		if ke.Retriable {
			return protocol.Errorf(protocol.CauseUnreachable, "%s: %s", what, msg)
		}
		return protocol.Errorf(protocol.CauseQueryError, "%s: %s", what, msg)
	}
	var ne net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil || (errors.As(err, &ne) && ne.Timeout()):
		return protocol.Errorf(protocol.CauseTimeout, "%s: timed out", what)
	}
	return protocol.Errorf(protocol.CauseUnreachable, "%s: %s", what, b.scrub(err.Error()))
}

func authorized(ops int32, op kmsg.ACLOperation) (bool, bool) {
	if ops == -2147483648 {
		return false, false
	}
	return ops&(1<<int(op)) != 0, true
}

func (d *Driver) Ready(ctx context.Context) (protocol.ReadyResult, error) {
	if d.client == nil {
		return protocol.ReadyResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the kafka driver has no connection")
	}
	ctx, cancel := context.WithTimeout(ctx, ReadyAttempt)
	defer cancel()
	topics := d.allTopics()
	req := kmsg.NewPtrMetadataRequest()
	req.AllowAutoTopicCreation = false
	req.IncludeTopicAuthorizedOperations = true
	for _, t := range topics {
		rt := kmsg.NewMetadataRequestTopic()
		rt.Topic = new(t)
		req.Topics = append(req.Topics, rt)
	}
	resp, err := req.RequestWith(ctx, d.client)
	if err != nil {
		e := d.conn.classify(ctx, err, "metadata from "+d.conn.where())
		return protocol.ReadyResult{Detail: e.Message, Lasting: e.Data.Lasting}, nil
	}
	found := map[string]kmsg.MetadataResponseTopic{}
	for _, t := range resp.Topics {
		if t.Topic != nil {
			found[*t.Topic] = t
		}
	}
	var missing, denied, refused []string
	for _, name := range topics {
		t, ok := found[name]
		if !ok {
			missing = append(missing, name)
			continue
		}
		switch err := kerr.ErrorForCode(t.ErrorCode); {
		case errors.Is(err, kerr.UnknownTopicOrPartition):
			missing = append(missing, name)
			continue
		case errors.Is(err, kerr.TopicAuthorizationFailed):
			denied = append(denied, name+" (Describe)")
			continue
		case err != nil:
			return protocol.ReadyResult{Detail: fmt.Sprintf("metadata from %s: topic %s: %v", d.conn.where(), name, err)}, nil
		}
		if len(t.Partitions) == 0 {
			missing = append(missing, name)
			continue
		}
		if has(d.reads, name) {
			if ok, known := authorized(t.AuthorizedOperations, kmsg.ACLOperationRead); known && !ok {
				refused = append(refused, name+" (Read)")
			}
		}
		if has(d.produces, name) {
			if ok, known := authorized(t.AuthorizedOperations, kmsg.ACLOperationWrite); known && !ok {
				refused = append(refused, name+" (Write)")
			}
		}
	}
	if len(denied)+len(refused) > 0 {
		return protocol.ReadyResult{Detail: fmt.Sprintf("the brokers at %s don't let the binding's user use these policy topics: %s; grant the ACLs named in brackets", d.conn.where(), strings.Join(append(denied, refused...), ", ")), Lasting: true}, nil
	}
	if len(missing) > 0 {
		return protocol.ReadyResult{Detail: fmt.Sprintf("the brokers at %s answered, but these policy topics don't exist yet: %s; the driver never creates topics, so the environment or the application must create them", d.conn.where(), strings.Join(missing, ", "))}, nil
	}
	waiting, r, done := d.readyGroups(ctx)
	if done {
		return r, nil
	}
	if len(waiting) > 0 {
		return protocol.ReadyResult{Detail: fmt.Sprintf("the brokers at %s answered, and every policy topic exists, but these consumer groups of %s aren't stable with members yet: %s; the driver waits for the application to join them", d.conn.where(), readyKey, strings.Join(waiting, ", "))}, nil
	}
	detail := fmt.Sprintf("the brokers at %s answered, and every policy topic exists; the driver subscribes to %s and produces to %s", d.conn.where(), listText(d.reads), listText(d.produces))
	if len(d.groups) > 0 {
		detail += ", and reads the offsets of consumer groups " + listText(d.groups)
	}
	if len(d.ready) > 0 {
		detail += "; consumer groups " + listText(d.ready) + " are stable with members"
	}
	return protocol.ReadyResult{Ready: true, Detail: detail}, nil
}

func (d *Driver) readyGroups(ctx context.Context) ([]string, protocol.ReadyResult, bool) {
	seen := map[string]bool{}
	var all []string
	for _, g := range append(append([]string(nil), d.groups...), d.ready...) {
		if !seen[g] {
			seen[g] = true
			all = append(all, g)
		}
	}
	sort.Strings(all)
	var waiting, denied []string
	for _, g := range all {
		st, err := d.describeGroup(ctx, g)
		if errors.Is(err, kerr.GroupAuthorizationFailed) {
			denied = append(denied, g)
			continue
		}
		if err != nil {
			e := d.conn.classify(ctx, err, "describing consumer group "+g+" on "+d.conn.where())
			return nil, protocol.ReadyResult{Detail: e.Message, Lasting: e.Data.Lasting}, true
		}
		switch {
		case !has(d.ready, g) || st.state == "Stable" && st.members > 0:
		case st.state == groupDead:
			waiting = append(waiting, g+" (no such group yet)")
		default:
			waiting = append(waiting, fmt.Sprintf("%s (%s, %d %s)", g, st.state, st.members, plural.Word(st.members, "member", "members")))
		}
	}
	if len(denied) > 0 {
		return nil, protocol.ReadyResult{Lasting: true, Detail: fmt.Sprintf("the brokers at %s don't let the binding's user describe these consumer groups: %s; grant it Describe on each group of %s and %s", d.conn.where(), strings.Join(denied, ", "), groupsKey, readyKey)}, true
	}
	return waiting, protocol.ReadyResult{}, false
}
