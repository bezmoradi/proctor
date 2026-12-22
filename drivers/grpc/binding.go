package grpc

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	grpclib "google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"github.com/bezmoradi/proctor/protocol"
)

const (
	maxCABundle       = 1 << 20
	minSecretValue    = 4
	maxBindingEntries = 32
	binSuffix         = "-bin"
	hidden            = "[hidden]"
)

var (
	secretKeyRE   = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	metadataKeyRE = regexp.MustCompile(`^[0-9a-z_.-]+$`)
)

type binding struct {
	Target         string            `json:"target"`
	Plaintext      bool              `json:"plaintext"`
	CABundle       string            `json:"ca_bundle"`
	ServerName     string            `json:"server_name"`
	UserAgent      string            `json:"user_agent"`
	Metadata       map[string]string `json:"metadata"`
	SecretMetadata map[string]string `json:"secret_metadata"`
}

type defaultEntry struct {
	key    string
	value  string
	secret bool
}

func (d *Driver) parseBinding(raw any, secrets protocol.Secrets) error {
	var msgs []string
	bad := func(format string, args ...any) {
		msgs = append(msgs, "connection: "+fmt.Sprintf(format, args...))
	}
	var b binding
	if err := protocol.Decode(raw, &b); err != nil {
		return ruleError([]string{"connection: " + err.Error() + "; the grpc binding has target, plaintext, ca_bundle, server_name, user_agent, metadata and secret_metadata"}, BindingRule)
	}
	if why := targetProblem(b.Target); why != "" {
		bad("target %q %s", b.Target, why)
	}
	switch {
	case strings.TrimSpace(b.UserAgent) == "":
		bad("user_agent is required, such as user_agent: proctor-e2e, so the server's log can tell Proctor's calls apart")
	case hasControl(b.UserAgent):
		bad("user_agent holds a control character")
	}
	var roots *x509.CertPool
	switch {
	case b.Plaintext && (b.CABundle != "" || b.ServerName != ""):
		bad("plaintext: true sends unencrypted HTTP/2, so ca_bundle and server_name, which are for TLS, can't be given with it; leave them out, or drop plaintext to use TLS")
	case b.CABundle != "":
		pool, err := loadCABundle(b.CABundle)
		if err != nil {
			bad("ca_bundle %s %v", b.CABundle, err)
		}
		roots = pool
	}
	if b.ServerName != "" && !b.Plaintext {
		if why := hostNameProblem(b.ServerName); why != "" {
			bad("server_name %q %s", b.ServerName, why)
		}
	}
	defaults, problems := parseDefaults(b, secrets)
	msgs = append(msgs, problems...)
	if len(msgs) > 0 {
		return ruleError(msgs, BindingRule)
	}
	creds := insecure.NewCredentials()
	var tlsConf *tls.Config
	if !b.Plaintext {
		tlsConf = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: b.ServerName}
		creds = credentials.NewTLS(tlsConf.Clone())
	}
	conn, err := grpclib.NewClient("passthrough:///"+b.Target,
		grpclib.WithTransportCredentials(creds),
		grpclib.WithNoProxy(),
		grpclib.WithUserAgent(b.UserAgent),
		grpclib.WithConnectParams(grpclib.ConnectParams{
			Backoff:           backoff.Config{BaseDelay: 100 * time.Millisecond, Multiplier: 1.6, Jitter: 0.2, MaxDelay: time.Second},
			MinConnectTimeout: 5 * time.Second,
		}),
		grpclib.WithDefaultCallOptions(grpclib.MaxCallRecvMsgSize(MaxMessage), grpclib.MaxCallSendMsgSize(MaxSend)),
	)
	if err != nil {
		return ruleError([]string{fmt.Sprintf("connection: target %q: %v", b.Target, err)}, BindingRule)
	}
	d.conn, d.target, d.tls, d.tlsConf, d.agent, d.binding = conn, b.Target, !b.Plaintext, tlsConf, b.UserAgent, defaults
	return nil
}

func targetProblem(t string) string {
	if t == "" {
		return "is required: give the server's host and port, such as 127.0.0.1:50051"
	}
	if strings.Contains(t, "://") || strings.Contains(t, "/") {
		return "must be <host>:<port>, without a scheme or path, such as 127.0.0.1:50051; plaintext: true chooses unencrypted HTTP/2"
	}
	host, port, err := net.SplitHostPort(t)
	if err != nil {
		return "must be <host>:<port>, such as 127.0.0.1:50051 or [::1]:50051"
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "has a port that isn't a number from 1 to 65535"
	}
	if net.ParseIP(host) != nil {
		return ""
	}
	return hostNameProblem(host)
}

func hostNameProblem(host string) string {
	if host == "" || len(host) > 253 {
		return "isn't a host name"
	}
	for label := range strings.SplitSeq(host, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "isn't a host name"
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return "isn't a host name"
			}
		}
	}
	return ""
}

func metadataKeyProblem(key string) (rule, why string) {
	switch {
	case key == "authorization", key == "proxy-authorization", key == "cookie":
		return "AUTH-02", "credentials come from identities, never from specifications or the binding: remove it, and send the credential through the step's identity"
	case key == "user-agent":
		return ArgRule, "set user_agent in the binding"
	case strings.HasPrefix(key, "grpc-"):
		return ArgRule, "gRPC reserves grpc-* metadata for itself"
	case key == "content-type", key == "te", key == "host", key == "connection", key == "transfer-encoding", key == "content-length":
		return ArgRule, "the gRPC client sets it"
	case key == "":
		return ArgRule, "it is empty"
	case key != strings.ToLower(key):
		return ArgRule, fmt.Sprintf("gRPC metadata keys are lower case, so write %s", strings.ToLower(key))
	case !metadataKeyRE.MatchString(key):
		return ArgRule, "it isn't a gRPC metadata key: only lower-case letters, digits, -, _ and . may be used"
	}
	return "", ""
}

func metadataValueProblem(key, value string) string {
	if strings.HasSuffix(key, binSuffix) {
		if _, err := decodeBin(value); err != nil {
			return fmt.Sprintf("metadata %s ends in -bin, so its value is base64 of the bytes to send, and %v", key, err)
		}
		return ""
	}
	for _, c := range value {
		if c < 0x20 || c > 0x7e {
			return fmt.Sprintf("metadata %s holds a character that isn't printable ASCII; send bytes under a key ending in -bin, as base64", key)
		}
	}
	return ""
}

func decodeBin(s string) ([]byte, error) {
	if b, err := base64.StdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	b, err := base64.RawStdEncoding.DecodeString(s)
	if err != nil {
		return nil, errors.New("it isn't valid base64")
	}
	return b, nil
}

func parseDefaults(b binding, secrets protocol.Secrets) ([]defaultEntry, []string) {
	var out []defaultEntry
	var msgs []string
	bad := func(format string, args ...any) { msgs = append(msgs, "connection: "+fmt.Sprintf(format, args...)) }
	if len(b.Metadata)+len(b.SecretMetadata) > maxBindingEntries {
		bad("metadata and secret_metadata name %d keys; at most %d are allowed", len(b.Metadata)+len(b.SecretMetadata), maxBindingEntries)
	}
	seen := map[string]bool{}
	check := func(field, key string) bool {
		if _, why := metadataKeyProblem(key); why != "" {
			bad("%s: key %q can't be set by the binding: %s", field, key, why)
			return false
		}
		if seen[key] {
			bad("%s: key %q is also given in metadata; give it once", field, key)
			return false
		}
		seen[key] = true
		return true
	}
	for _, key := range sortedKeys(b.Metadata) {
		if !check("metadata", key) {
			continue
		}
		v := b.Metadata[key]
		if strings.TrimSpace(v) == "" {
			bad("metadata: %s is empty; leave it out to send none", key)
			continue
		}
		if why := metadataValueProblem(key, v); why != "" {
			bad("metadata: %s", why)
			continue
		}
		out = append(out, defaultEntry{key: key, value: v})
	}
	named := map[string]string{}
	for _, key := range sortedKeys(b.SecretMetadata) {
		name := b.SecretMetadata[key]
		prev, dup := named[name]
		if !dup {
			named[name] = key
		}
		if !check("secret_metadata", key) {
			continue
		}
		switch {
		case !secretKeyRE.MatchString(name):
			bad("secret_metadata: %s names %q; name a key in lower-case letters, digits and _, whose <key>_env the binding sets", key, name)
			continue
		case dup:
			bad("secret_metadata: %s and %s both take %s_env; give each key a variable of its own", prev, key, name)
			continue
		}
		v, ok := secrets[name]
		switch {
		case !ok:
			bad("secret_metadata: %s takes its value from %s_env, which the binding doesn't set; set %s_env in the binding", key, name, name)
			continue
		case metadataValueProblem(key, v) != "":
			bad("secret_metadata: the value of %s_env, for %s, isn't one gRPC metadata can carry: printable ASCII, or base64 under a key ending in -bin", name, key)
			continue
		case len(strings.TrimSpace(v)) < minSecretValue:
			bad("secret_metadata: the value of %s_env, for %s, is shorter than %d characters, so it couldn't be hidden in the report; use a longer secret", name, key, minSecretValue)
			continue
		}
		out = append(out, defaultEntry{key: key, value: v, secret: true})
	}
	for _, name := range sortedKeys(secrets) {
		if _, used := named[name]; !used {
			bad("%s_env: the grpc driver takes a secret only as the value of a secret_metadata entry; name %s there, or remove %s_env", name, name, name)
		}
	}
	return out, msgs
}

func (d *Driver) bindingMetadata() metadata.MD {
	md := metadata.MD{}
	for _, e := range d.binding {
		md.Set(e.key, binValue(e.key, e.value))
	}
	return md
}

func binValue(key, value string) string {
	if strings.HasSuffix(key, binSuffix) {
		if b, err := decodeBin(value); err == nil {
			return string(b)
		}
	}
	return value
}

func (d *Driver) hiddenKey(key string) bool {
	switch key {
	case "authorization", "proxy-authorization", "cookie", "set-cookie":
		return true
	}
	for _, e := range d.binding {
		if e.secret && e.key == key {
			return true
		}
	}
	return false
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

func tlsHint(msg string) string {
	switch {
	case strings.Contains(msg, "certificate is valid for"), strings.Contains(msg, "certificate is not valid for any names"):
		return "; the certificate doesn't hold the host name the driver checks, so set server_name in the binding to one it holds"
	case strings.Contains(msg, "certificate signed by unknown authority"), strings.Contains(msg, "x509:"):
		return "; set ca_bundle in the binding to the CA certificate that signs the server's certificate"
	case strings.Contains(msg, "first record does not look like a TLS handshake"), strings.Contains(msg, "tls: "):
		return "; the server may not speak TLS: set plaintext: true in the binding for a server without it"
	case strings.Contains(msg, "looked like an HTTP/1.1 header"):
		return "; the server answered in HTTP/1.1, so it isn't a gRPC server: check target"
	case strings.Contains(msg, "error reading server preface"), strings.Contains(msg, "frame too large"):
		return "; the server may speak TLS: remove plaintext: true from the binding for a server with it"
	}
	return ""
}
