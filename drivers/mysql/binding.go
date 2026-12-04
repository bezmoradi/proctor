package mysql

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"

	gomysql "github.com/go-sql-driver/mysql"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/schema"
)

const (
	dsnSuffix   = "_dsn"
	caSuffix    = "_ca_bundle"
	maxCABundle = 1 << 20
	dsnForm     = "user:password@tcp(host:3306)/database"
)

func ruleError(msgs []string) error {
	return protocol.Lastingf(protocol.CauseInvalidRequest, "%s (%s)", strings.Join(msgs, "; "), BindingRule)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func bind(names []string, conns map[string]*conn, connection any, secrets protocol.Secrets) error {
	if msgs := schema.Check(ConnectionSchema, connection); len(msgs) > 0 {
		return ruleError([]string{"connection: " + strings.Join(msgs, "; ")})
	}
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "binding: "+fmt.Sprintf(format, args...))
	}
	declared := strings.Join(names, ", ")
	plain, _ := connection.(map[string]any)
	cas := map[string]string{}
	for _, k := range sortedKeys(plain) {
		name, ok := strings.CutSuffix(k, caSuffix)
		if _, known := conns[name]; !ok || !known {
			bad("unexpected key %s; the mysql binding has <name>_dsn_env and <name>_ca_bundle for each connection the policy declares (%s)", k, declared)
			continue
		}
		cas[name], _ = plain[k].(string)
	}
	for _, k := range sortedKeys(secrets) {
		name, ok := strings.CutSuffix(k, dsnSuffix)
		if _, known := conns[name]; !ok || !known {
			bad("secret %s doesn't name a connection declared in the policy (expected <name>_dsn_env for one of: %s)", k, declared)
		}
	}
	for _, name := range names {
		c := conns[name]
		dsn := secrets[name+dsnSuffix]
		if dsn == "" {
			bad("connection %s has no DSN; set %s%s_env to an environment variable that holds it, such as %s", name, name, dsnSuffix, dsnForm)
			continue
		}
		c.secrets = []string{dsn}
		cfg, why := parseDSN(dsn)
		if why != "" {
			bad("connection %s: %s", name, why)
			continue
		}
		if cfg.Passwd != "" {
			c.secrets = append(c.secrets, cfg.Passwd)
		}
		if cfg.DBName == "" {
			for _, o := range c.objects {
				if !strings.Contains(o, ".") {
					bad("connection %s: the DSN names no database, so object %q must be database-qualified, or the DSN must end in /<database>", name, o)
				}
			}
		}
		if path := cas[name]; path != "" {
			pool, err := loadCABundle(path)
			switch {
			case err != nil:
				bad("%s%s %s %v", name, caSuffix, path, err)
			case cfg.Net == "unix":
				bad("%s%s applies only to a tcp address, not a unix socket", name, caSuffix)
			case cfg.TLSConfig != "" && cfg.TLSConfig != "true":
				bad("%s%s needs the DSN's tls unset or true, not %q, since the bundle is what the server's certificate is checked against", name, caSuffix, cfg.TLSConfig)
			default:
				host, _, err := net.SplitHostPort(cfg.Addr)
				if err != nil {
					host = cfg.Addr
				}
				cfg.TLS = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool, ServerName: host}
				cfg.TLSConfig = ""
				cfg.AllowFallbackToPlaintext = false
				c.caBundle = true
			}
		}
		c.cfg = cfg
	}
	if len(msgs) > 0 {
		return ruleError(msgs)
	}
	return nil
}

func parseDSN(dsn string) (cfg *gomysql.Config, why string) {
	if strings.Contains(dsn, "://") {
		return nil, "the DSN is a URL; give it in the form Go's MySQL driver reads, " + dsnForm + "?tls=true"
	}
	defer func() {
		if recover() != nil {
			cfg, why = nil, "the DSN doesn't parse; give it in the form "+dsnForm
		}
	}()
	cfg, err := gomysql.ParseDSN(dsn)
	if err != nil {
		msg := strings.ReplaceAll(err.Error(), dsn, "[redacted]")
		return nil, "the DSN doesn't parse (" + msg + "); give it in the form " + dsnForm
	}
	switch {
	case cfg.MultiStatements:
		return nil, "the DSN sets multiStatements, which would let one query run several statements; remove it"
	case cfg.AllowAllFiles:
		return nil, "the DSN sets allowAllFiles, which would let the server read any file the driver can; remove it"
	case cfg.Net != "tcp" && cfg.Net != "tcp4" && cfg.Net != "tcp6" && cfg.Net != "unix":
		return nil, fmt.Sprintf("the DSN's network %q isn't tcp or unix", cfg.Net)
	}
	cfg.ParseTime = false
	cfg.InterpolateParams = false
	cfg.ColumnsWithAlias = false
	cfg.ClientFoundRows = false
	cfg.ConnectionAttributes = "program_name:proctor"
	cfg.Timeout = ConnectTimeout
	cfg.Logger = log.New(io.Discard, "", 0)
	if err := cfg.Apply(gomysql.TinyInt1IsBool(false)); err != nil {
		return nil, "the DSN doesn't parse; give it in the form " + dsnForm
	}
	return cfg, ""
}

func loadCABundle(path string) (*x509.CertPool, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("must be an absolute path")
	}
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return nil, errors.New("can't be read")
	case !info.Mode().IsRegular():
		return nil, errors.New("isn't a regular file")
	case info.Size() > maxCABundle:
		return nil, fmt.Errorf("is larger than %d bytes", maxCABundle)
	}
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
