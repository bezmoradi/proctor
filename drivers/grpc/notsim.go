package grpc

import (
	"context"
	"crypto/tls"
	"net/http"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/simprobe"
)

func (d *Driver) probeClients() []*http.Client {
	var tlsConf *tls.Config
	if d.tlsConf != nil {
		tlsConf = d.tlsConf.Clone()
	}
	first := http.DefaultTransport.(*http.Transport).Clone()
	first.Proxy = nil
	first.DisableCompression = true
	first.TLSClientConfig = tlsConf
	clients := []*http.Client{{Transport: first, CheckRedirect: noRedirect}}
	if !d.tls {
		h2c := http.DefaultTransport.(*http.Transport).Clone()
		h2c.Proxy = nil
		h2c.DisableCompression = true
		h2c.Protocols = new(http.Protocols)
		h2c.Protocols.SetUnencryptedHTTP2(true)
		clients = append(clients, &http.Client{Transport: h2c, CheckRedirect: noRedirect})
	}
	return clients
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func (d *Driver) probeSim(ctx context.Context) protocol.Proof {
	scheme := "http"
	if d.tls {
		scheme = "https"
	}
	return simprobe.Probe(ctx, simprobe.Target{Origin: scheme + "://" + d.target, Clients: d.probeClients(), Tried: " over HTTP/1.1 and HTTP/2", UserAgent: d.agent, Allowed: d.policy.SimTarget, Field: "target"})
}
