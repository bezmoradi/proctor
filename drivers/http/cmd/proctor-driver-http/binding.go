package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
)

const (
	maxCABundle     = 1 << 20
	minSecretHeader = 4
	maxBindingHdrs  = 32
)

var secretKeyRE = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

type defaultHeader struct {
	name   string
	value  string
	secret bool
}

func bindingHeaderProblem(name string) string {
	switch strings.ToLower(name) {
	case "host":
		return "the target comes from base_url (HTTP-05)"
	case "user-agent":
		return "set user_agent instead (HTTP-04)"
	case "authorization", "proxy-authorization", "cookie":
		return "credentials come from identities and cookies from a step's cookie jar, so remove it from the binding (AUTH-02)"
	case "content-length", "transfer-encoding", "connection":
		return "the HTTP client sets it, so remove it (EXE-01)"
	case traceHeader:
		return "a step's trace: true sends its own"
	case "content-type":
		return "a body's type belongs to the step that sends it"
	}
	if !validHeaderName(name) {
		return "it isn't a valid HTTP header name"
	}
	return ""
}

func parseDefaults(c connection, secrets protocol.Secrets) ([]defaultHeader, []string) {
	var out []defaultHeader
	var msgs []string
	bad := func(format string, args ...any) { msgs = append(msgs, fmt.Sprintf(format, args...)) }
	if len(c.Headers)+len(c.SecretHeaders) > maxBindingHdrs {
		bad("connection: headers and secret_headers name %d headers; at most %d are allowed", len(c.Headers)+len(c.SecretHeaders), maxBindingHdrs)
	}
	seen := map[string]string{}
	named := map[string]string{}
	check := func(key, name string) bool {
		if why := bindingHeaderProblem(name); why != "" {
			bad("connection: %s: header %q can't be set by the binding: %s", key, name, why)
			return false
		}
		lower := strings.ToLower(name)
		if prev, dup := seen[lower]; dup {
			bad("connection: %s: header %q is also given as %s (header names ignore case); give it once", key, name, prev)
			return false
		}
		seen[lower] = key + " " + name
		return true
	}
	for _, name := range sortedKeys(c.Headers) {
		if !check("headers", name) {
			continue
		}
		v := c.Headers[name]
		switch {
		case strings.TrimSpace(v) == "":
			bad("connection: headers: header %s is empty; leave it out to send none", name)
			continue
		case strings.ContainsAny(v, "\r\n") || hasControl(v):
			bad("connection: headers: header %s contains a line break or control character", name)
			continue
		}
		out = append(out, defaultHeader{name: name, value: v})
	}
	for _, name := range sortedKeys(c.SecretHeaders) {
		key := c.SecretHeaders[name]
		prev, dup := named[key]
		if !dup {
			named[key] = name
		}
		if !check("secret_headers", name) {
			continue
		}
		switch {
		case !secretKeyRE.MatchString(key):
			bad("connection: secret_headers: header %s names %q; name a key in lower-case letters, digits and _, whose <key>_env the binding sets", name, key)
			continue
		case dup:
			bad("connection: secret_headers: headers %s and %s both take %s_env; give each header a variable of its own", prev, name, key)
			continue
		}
		v, ok := secrets[key]
		switch {
		case !ok:
			bad("connection: secret_headers: header %s takes its value from %s_env, which the binding doesn't set", name, key)
			continue
		case strings.ContainsAny(v, "\r\n") || hasControl(v):
			bad("connection: secret_headers: the value of %s_env, for header %s, contains a line break or control character", key, name)
			continue
		case len(strings.TrimSpace(v)) < minSecretHeader:
			bad("connection: secret_headers: the value of %s_env, for header %s, is shorter than %d characters, so it couldn't be hidden in the report", key, name, minSecretHeader)
			continue
		}
		out = append(out, defaultHeader{name: name, value: v, secret: true})
	}
	for _, key := range sortedKeys(secrets) {
		if _, used := named[key]; !used {
			bad("connection: %s_env: the http driver takes a secret only as the value of a secret_headers entry; name %s there, or remove %s_env", key, key, key)
		}
	}
	return out, msgs
}

func (d *driver) applyDefaults(req *http.Request) {
	for _, h := range d.defaults {
		req.Header.Set(h.name, h.value)
	}
}

func (d *driver) hidden(name string) bool {
	if sensitiveHeader(name) {
		return true
	}
	for _, h := range d.defaults {
		if h.secret && strings.EqualFold(h.name, name) {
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

func tlsConfig(pool *x509.CertPool) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}
}

func tlsHint(err error) string {
	var unknown x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var host x509.HostnameError
	var verify *tls.CertificateVerificationError
	switch {
	case errors.As(err, &host):
		return "; the certificate doesn't hold the host name the request names, so name the server by one it holds"
	case errors.As(err, &unknown), errors.As(err, &invalid), errors.As(err, &verify):
		return "; set ca_bundle in the binding to the CA certificate that signs the server's certificate"
	}
	return ""
}
