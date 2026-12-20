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
	"syscall"
	"time"

	simoidc "proctor/simulators/oidc"
)

func runOIDC(args []string) {
	flags := flag.NewFlagSet("proctor-sim oidc", flag.ExitOnError)
	addr := flags.String("addr", "127.0.0.1:18196", "address to listen on")
	configFile := flags.String("file", "", "the configuration file: clients, users and lifetimes (required)")
	issuer := flags.String("issuer", "", "the issuer URL the application reaches the sim at, such as http://oidc-sim:18196 (default: http:// or https:// and --addr)")
	certFile := flags.String("cert", "", "TLS: your own PEM certificate (with --key)")
	keyFile := flags.String("key", "", "TLS: your own PEM private key (with --cert)")
	tlsNames := flags.String("tls-name", "", "TLS: comma-separated host names and IP addresses for a certificate made at start (with --ca-out)")
	caOut := flags.String("ca-out", "", "TLS: where to write the CA certificate that signs the --tls-name certificate")
	_ = flags.Parse(args)
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "proctor-sim oidc: "+format+"\n", args...)
		os.Exit(2)
	}
	if flags.NArg() > 0 {
		fail("unexpected argument %q", flags.Arg(0))
	}
	if *configFile == "" {
		fail("--file FILE is required")
	}
	switch {
	case (*certFile == "") != (*keyFile == ""):
		fail("--cert and --key go together")
	case *tlsNames != "" && *caOut == "":
		fail("--tls-name needs --ca-out, the file the CA that signs its certificate is written to")
	case *caOut != "" && *tlsNames == "":
		fail("--ca-out writes the CA for --tls-name, and there is no --tls-name")
	case *certFile != "" && *tlsNames != "":
		fail("--cert/--key and --tls-name/--ca-out are two ways to serve TLS; give one")
	}
	serveTLS := *certFile != "" || *tlsNames != ""
	if *issuer == "" {
		host, _, err := net.SplitHostPort(*addr)
		if err != nil {
			fail("--addr %q: %v", *addr, err)
		}
		if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
			fail("--addr %s listens on every address, so give --issuer, the URL the application reaches the sim at, such as http://oidc-sim:18196", *addr)
		}
	} else if why := simoidc.CheckIssuer(*issuer, serveTLS); why != "" {
		fail("--issuer %s %s", *issuer, why)
	}
	config, err := simoidc.Load(*configFile, os.Getenv)
	if err != nil {
		fail("%s: %v", *configFile, err)
	}
	logger := log.New(os.Stderr, "proctor-sim oidc: ", log.LstdFlags|log.LUTC)

	var tlsConfig *tls.Config
	switch {
	case *certFile != "":
		cert, err := tls.LoadX509KeyPair(*certFile, *keyFile)
		if err != nil {
			fail("--cert/--key: %v", err)
		}
		tlsConfig = simoidc.ServerTLS(cert)
	case *tlsNames != "":
		dns, ips, err := simoidc.SplitNames(*tlsNames)
		if err != nil {
			fail("%v", err)
		}
		ca, err := simoidc.NewCA(dns, ips)
		if err != nil {
			fail("making the CA: %v", err)
		}
		cert, err := ca.Leaf(dns, ips)
		if err != nil {
			fail("making the TLS certificate: %v", err)
		}
		if err := simoidc.WriteCA(*caOut, ca.PEM); err != nil {
			fail("%v", err)
		}
		tlsConfig = simoidc.ServerTLS(cert)
	}
	signer, err := simoidc.NewSigner()
	if err != nil {
		fail("making the signing key: %v", err)
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "proctor-sim oidc: %v\n", err)
		os.Exit(1)
	}
	if *issuer == "" {
		scheme := "http"
		if serveTLS {
			scheme = "https"
		}
		*issuer = scheme + "://" + ln.Addr().String()
	}
	sim, err := simoidc.New(config, signer, *issuer, Version, logger)
	if err != nil {
		fail("--issuer: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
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
	logger.Printf("version %s listening on %s://%s, issuer %s, signing key %s made at start (%d clients and %d users from %s, sha256 %s)", Version, scheme, ln.Addr(), *issuer, signer.Kid, len(config.Clients), len(config.Users), *configFile, config.SHA256)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "proctor-sim oidc: %v\n", err)
		os.Exit(1)
	}
	<-done
	logger.Printf("stopped")
}
