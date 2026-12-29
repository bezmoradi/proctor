package main

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const connectTogether = time.Second

type preparedConn struct {
	ready chan struct{}
	conn  net.Conn
	err   error
}

type preparedConns struct {
	conns []*preparedConn
	left  chan *preparedConn
	stop  context.CancelFunc
	wg    sync.WaitGroup
}

func (d *driver) clientAtOnce(ctx context.Context, to *url.URL, requests int) (*http.Client, func()) {
	host := to.Hostname()
	if strings.ContainsFunc(host, func(r rune) bool { return r > 127 }) {
		return d.client, func() {}
	}
	port := to.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[to.Scheme]
	}
	transport := d.client.Transport.(*http.Transport).Clone()
	dial := transport.DialContext
	if to.Scheme == "https" {
		config := transport.TLSClientConfig.Clone()
		config.ServerName = host
		config.NextProtos = []string{"h2", "http/1.1"}
		dial = dialTLS(dial, config, transport.TLSHandshakeTimeout)
	}
	ctx, stop := context.WithCancel(ctx)
	p := &preparedConns{left: make(chan *preparedConn, requests), stop: stop}
	for range requests {
		c := &preparedConn{ready: make(chan struct{})}
		p.conns = append(p.conns, c)
		p.left <- c
		p.wg.Go(func() {
			defer close(c.ready)
			c.conn, c.err = dial(ctx, "tcp", net.JoinHostPort(host, port))
		})
	}
	take := func(ctx context.Context, network, addr string) (net.Conn, error) {
		select {
		case c := <-p.left:
			select {
			case <-c.ready:
				return c.conn, c.err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		default:
			return dial(ctx, network, addr)
		}
	}
	if to.Scheme == "https" {
		transport.DialTLSContext = take
	} else {
		transport.DialContext = take
	}
	p.await(connectTogether)
	return &http.Client{Transport: transport, CheckRedirect: d.client.CheckRedirect}, func() {
		p.close()
		transport.CloseIdleConnections()
	}
}

func (p *preparedConns) await(limit time.Duration) {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for _, c := range p.conns {
		select {
		case <-c.ready:
		case <-timer.C:
			return
		}
	}
}

func (p *preparedConns) close() {
	p.stop()
	p.wg.Wait()
	for _, c := range p.conns {
		if c.conn != nil {
			_ = c.conn.Close()
		}
	}
}

type dialFunc = func(ctx context.Context, network, addr string) (net.Conn, error)

func dialTLS(dial dialFunc, config *tls.Config, limit time.Duration) dialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		raw, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		ctx, stop := context.WithTimeout(ctx, limit)
		defer stop()
		conn := tls.Client(raw, config)
		if err := conn.HandshakeContext(ctx); err != nil {
			_ = raw.Close()
			return nil, err
		}
		return conn, nil
	}
}
