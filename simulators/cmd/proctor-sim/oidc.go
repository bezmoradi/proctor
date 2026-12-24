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

	"github.com/bezmoradi/proctor/protocol/plural"
	simoidc "proctor/simulators/oidc"
	"proctor/simulators/simtls"
)

func runOIDC(args []string) {
	flags := flag.NewFlagSet("proctor-sim oidc", flag.ContinueOnError)
	addr := flags.String("addr", "127.0.0.1:18196", "address to listen on")
	configFile := flags.String("file", "", "the configuration file: clients, users and lifetimes (required)")
	issuer := flags.String("issuer", "", "the issuer URL the application reaches the sim at, such as http://oidc-sim:18196 (default: http:// or https:// and --addr)")
	var serve simtls.Flags
	serve.Register(flags, "the --tls-name certificate")
	parseFlags(flags, args)
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "proctor-sim oidc: "+format+"\n", args...)
		os.Exit(2)
	}
	if *configFile == "" {
		fail("--file FILE is required")
	}
	if err := serve.Check(); err != nil {
		fail("%v", err)
	}
	if err := serve.CheckCAUsed(); err != nil {
		fail("%v", err)
	}
	if *issuer == "" {
		host, _, err := net.SplitHostPort(*addr)
		if err != nil {
			fail("--addr %q: %v", *addr, err)
		}
		if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
			fail("--addr %s listens on every address, so give --issuer, the URL the application reaches the sim at, such as http://oidc-sim:18196", *addr)
		}
	} else if why := simoidc.CheckIssuer(*issuer, serve.On()); why != "" {
		fail("--issuer %s %s", *issuer, why)
	}
	config, err := simoidc.Load(*configFile, os.Getenv)
	if err != nil {
		fail("%s: %v", *configFile, err)
	}
	logger := log.New(os.Stderr, "proctor-sim oidc: ", log.LstdFlags|log.LUTC)

	tlsConfig, err := serve.Config("http/1.1")
	if err != nil {
		fail("%v", err)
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
		if serve.On() {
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
	logger.Printf("version %s listening on %s://%s, issuer %s, signing key %s made at start (%s and %s from %s, sha256 %s)", Version, scheme, ln.Addr(), *issuer, signer.Kid, plural.Count(len(config.Clients), "client"), plural.Count(len(config.Users), "user"), *configFile, config.SHA256)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "proctor-sim oidc: %v\n", err)
		os.Exit(1)
	}
	<-done
	logger.Printf("stopped")
}
