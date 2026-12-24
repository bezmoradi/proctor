package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/bezmoradi/proctor/protocol/plural"
	simhttp "proctor/simulators/http"
	"proctor/simulators/simtls"
)

func runHTTP(args []string) {
	flags := flag.NewFlagSet("proctor-sim http", flag.ContinueOnError)
	addr := flags.String("addr", "127.0.0.1:18194", "address to listen on")
	routesFile := flags.String("file", "", "the route file (required)")
	var serve simtls.Flags
	serve.Register(flags, "the --tls-name certificate and the route file's intercept hosts' certificates")
	proxy := flags.Bool("proxy", false, "also take requests meant for other hosts: open a TLS tunnel for each CONNECT to a host the route file's intercept lists and answer its requests from the routes, record every other CONNECT host:port and answer it 403, and match a plain-HTTP proxy request (GET http://host/path) against the routes")
	parseFlags(flags, args)
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "proctor-sim http: "+format+"\n", args...)
		os.Exit(2)
	}
	if *routesFile == "" {
		fail("--file FILE is required")
	}
	if err := serve.Check(); err != nil {
		fail("%v", err)
	}
	routes, err := simhttp.Load(*routesFile)
	if err != nil {
		fail("%s: %v", *routesFile, err)
	}
	switch {
	case len(routes.Intercept) > 0 && !*proxy:
		fail("%s: intercept lists hosts that only --proxy tunnels to; start the sim with --proxy and --ca-out", *routesFile)
	case len(routes.Intercept) > 0 && serve.CAOut == "":
		fail("%s: intercept lists hosts: give --ca-out FILE, where the sim writes the CA that signs their certificates, for the client to trust", *routesFile)
	case serve.CAOut != "" && serve.Names == "" && len(routes.Intercept) == 0:
		fail("--ca-out writes the CA for --tls-name or the route file's intercept hosts, and there are neither")
	}
	logger := log.New(os.Stderr, "proctor-sim http: ", log.LstdFlags|log.LUTC)

	var dns []string
	var ips []net.IP
	if serve.Names != "" {
		dns, ips, err = simtls.SplitNames(serve.Names)
		if err != nil {
			fail("%v", err)
		}
	}
	signed := append([]string(nil), dns...)
	for _, h := range routes.Intercept {
		signed = append(signed, h.Name)
	}
	var ca *simtls.CA
	if serve.CAOut != "" {
		ca, err = simtls.NewCA(signed, ips)
		if err != nil {
			fail("making the CA: %v", err)
		}
	}
	var tlsConfig *tls.Config
	switch {
	case serve.Cert != "":
		tlsConfig, err = serve.Own("http/1.1")
		if err != nil {
			fail("%v", err)
		}
	case serve.Names != "":
		cert, err := ca.Leaf(dns, ips)
		if err != nil {
			fail("making the TLS certificate: %v", err)
		}
		tlsConfig = simtls.ServerTLS(cert, "http/1.1")
	}
	tunnels := map[string]*tls.Config{}
	for _, h := range routes.Intercept {
		cert, err := ca.Leaf([]string{h.Name}, nil)
		if err != nil {
			fail("making the certificate for %s: %v", h.Name, err)
		}
		tunnels[h.String()] = simtls.ServerTLS(cert, "http/1.1")
	}
	if ca != nil {
		if err := simtls.WriteCA(serve.CAOut, ca.PEM); err != nil {
			fail("%v", err)
		}
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "proctor-sim http: %v\n", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	sim := simhttp.New(routes, Version, logger)
	sim.Proxy = *proxy
	sim.Tunnels = tunnels
	srv := &http.Server{
		Handler:           sim,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		TLSNextProto:      map[string]func(*http.Server, *tls.Conn, http.Handler){},
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shut); err != nil {
			_ = srv.Close()
		}
	}()
	scheme := "http"
	if tlsConfig != nil {
		scheme = "https"
		ln = tls.NewListener(ln, tlsConfig)
	}
	mode := ""
	if *proxy {
		mode = ", proxy: CONNECT is recorded and refused"
		if len(routes.Intercept) > 0 {
			names := make([]string, len(routes.Intercept))
			for i, h := range routes.Intercept {
				names[i] = h.String()
			}
			mode = fmt.Sprintf(", proxy: CONNECT to %s opens a TLS tunnel with a certificate from the CA in %s, and every other CONNECT is recorded and refused", strings.Join(names, ", "), serve.CAOut)
		}
	}
	logger.Printf("version %s listening on %s://%s (%s from %s, sha256 %s%s)", Version, scheme, ln.Addr(), plural.Count(len(routes.List), "route"), *routesFile, routes.SHA256, mode)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "proctor-sim http: %v\n", err)
		os.Exit(1)
	}
	<-done
	logger.Printf("stopped")
}
