package ws

import (
	"crypto/tls"
	"crypto/x509"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/cabundle"
)

func tlsConfig(pool *x509.CertPool) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool, NextProtos: []string{"http/1.1"}}
}

func failed(err error, what, shown string) *protocol.Error {
	if advice := cabundle.Advice(err, cabundle.Setting("ca_bundle in the binding"), "base_url"); advice != "" {
		return protocol.Lastingf(dialCause(err), "%s: %s; %s", what, shown, advice)
	}
	return protocol.Errorf(dialCause(err), "%s: %s", what, shown)
}
