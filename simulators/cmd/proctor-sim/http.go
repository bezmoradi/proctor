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

	simhttp "proctor/simulators/http"
)

func runHTTP(args []string) {
	flags := flag.NewFlagSet("proctor-sim http", flag.ExitOnError)
	addr := flags.String("addr", "127.0.0.1:18194", "address to listen on")
	routesFile := flags.String("file", "", "the route file (required)")
	certFile := flags.String("cert", "", "TLS: your own PEM certificate (with --key)")
	keyFile := flags.String("key", "", "TLS: your own PEM private key (with --cert)")
	tlsNames := flags.String("tls-name", "", "TLS: comma-separated host names and IP addresses for a certificate made at start (with --ca-out)")
	caOut := flags.String("ca-out", "", "TLS: where to write the CA certificate that signs the --tls-name certificate and the route file's intercept hosts' certificates")
	proxy := flags.Bool("proxy", false, "also take requests meant for other hosts: open a TLS tunnel for each CONNECT to a host the route file's intercept lists and answer its requests from the routes, record every other CONNECT host:port and answer it 403, and match a plain-HTTP proxy request (GET http://host/path) against the routes")
	_ = flags.Parse(args)
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "proctor-sim http: "+format+"\n", args...)
		os.Exit(2)
	}
	if flags.NArg() > 0 {
		fail("unexpected argument %q", flags.Arg(0))
	}
	if *routesFile == "" {
		fail("--file FILE is required")
	}
	switch {
	case (*certFile == "") != (*keyFile == ""):
		fail("--cert and --key go together")
	case *tlsNames != "" && *caOut == "":
		fail("--tls-name needs --ca-out, the file the CA that signs its certificate is written to")
	case *certFile != "" && *tlsNames != "":
		fail("--cert/--key and --tls-name/--ca-out are two ways to serve TLS; give one")
	}
	routes, err := simhttp.Load(*routesFile)
	if err != nil {
		fail("%s: %v", *routesFile, err)
	}
	switch {
	case len(routes.Intercept) > 0 && !*proxy:
		fail("%s: intercept lists hosts that only --proxy tunnels to; start the sim with --proxy and --ca-out", *routesFile)
	case len(routes.Intercept) > 0 && *caOut == "":
		fail("%s: intercept lists hosts: give --ca-out FILE, where the sim writes the CA that signs their certificates, for the client to trust", *routesFile)
	case *caOut != "" && *tlsNames == "" && len(routes.Intercept) == 0:
		fail("--ca-out writes the CA for --tls-name or the route file's intercept hosts, and there are neither")
	}
	logger := log.New(os.Stderr, "proctor-sim http: ", log.LstdFlags|log.LUTC)

	var dns []string
	var ips []net.IP
	if *tlsNames != "" {
		dns, ips, err = simhttp.SplitNames(*tlsNames)
		if err != nil {
			fail("%v", err)
		}
	}
	signed := append([]string(nil), dns...)
	for _, h := range routes.Intercept {
		signed = append(signed, h.Name)
	}
	var ca *simhttp.CA
	if *caOut != "" {
		ca, err = simhttp.NewCA(signed, ips)
		if err != nil {
			fail("making the CA: %v", err)
		}
	}
	var tlsConfig *tls.Config
	switch {
	case *certFile != "":
		cert, err := tls.LoadX509KeyPair(*certFile, *keyFile)
		if err != nil {
			fail("--cert/--key: %v", err)
		}
		tlsConfig = simhttp.ServerTLS(cert)
	case *tlsNames != "":
		cert, err := ca.Leaf(dns, ips)
		if err != nil {
			fail("making the TLS certificate: %v", err)
		}
		tlsConfig = simhttp.ServerTLS(cert)
	}
	tunnels := map[string]*tls.Config{}
	for _, h := range routes.Intercept {
		cert, err := ca.Leaf([]string{h.Name}, nil)
		if err != nil {
			fail("making the certificate for %s: %v", h.Name, err)
		}
		tunnels[h.String()] = simhttp.ServerTLS(cert)
	}
	if ca != nil {
		if err := simhttp.WriteCA(*caOut, ca.PEM); err != nil {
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
			mode = fmt.Sprintf(", proxy: CONNECT to %s opens a TLS tunnel with a certificate from the CA in %s, and every other CONNECT is recorded and refused", strings.Join(names, ", "), *caOut)
		}
	}
	logger.Printf("version %s listening on %s://%s (%d routes from %s, sha256 %s%s)", Version, scheme, ln.Addr(), len(routes.List), *routesFile, routes.SHA256, mode)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "proctor-sim http: %v\n", err)
		os.Exit(1)
	}
	<-done
	logger.Printf("stopped")
}
