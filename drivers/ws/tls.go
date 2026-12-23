package ws

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
)

func tlsConfig(pool *x509.CertPool) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool, NextProtos: []string{"http/1.1"}}
}

func tlsHint(err error) string {
	var unknown x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var host x509.HostnameError
	var verify *tls.CertificateVerificationError
	switch {
	case errors.As(err, &host):
		return "; the certificate doesn't hold the host name base_url names, so name the server by one it holds"
	case errors.As(err, &unknown), errors.As(err, &invalid), errors.As(err, &verify):
		return "; set ca_bundle in the binding to the CA certificate that signs the server's certificate"
	}
	return ""
}
