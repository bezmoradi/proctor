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

	simgrpc "proctor/simulators/grpc"
)

func runGRPC(args []string) {
	flags := flag.NewFlagSet("proctor-sim grpc", flag.ExitOnError)
	addr := flags.String("addr", "127.0.0.1:18198", "address to listen on")
	routesFile := flags.String("file", "", "the route file (required)")
	certFile := flags.String("cert", "", "TLS: your own PEM certificate (with --key)")
	keyFile := flags.String("key", "", "TLS: your own PEM private key (with --cert)")
	tlsNames := flags.String("tls-name", "", "TLS: comma-separated host names and IP addresses for a certificate made at start (with --ca-out)")
	caOut := flags.String("ca-out", "", "TLS: where to write the CA certificate that signs the --tls-name certificate")
	_ = flags.Parse(args)
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "proctor-sim grpc: "+format+"\n", args...)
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
	case *caOut != "" && *tlsNames == "":
		fail("--ca-out writes the CA for --tls-name, and there is none")
	case *certFile != "" && *tlsNames != "":
		fail("--cert/--key and --tls-name/--ca-out are two ways to serve TLS; give one")
	}
	routes, err := simgrpc.Load(*routesFile)
	if err != nil {
		fail("%s: %v", *routesFile, err)
	}
	logger := log.New(os.Stderr, "proctor-sim grpc: ", log.LstdFlags|log.LUTC)

	var tlsConfig *tls.Config
	switch {
	case *certFile != "":
		cert, err := tls.LoadX509KeyPair(*certFile, *keyFile)
		if err != nil {
			fail("--cert/--key: %v", err)
		}
		tlsConfig = simgrpc.ServerTLS(cert)
	case *tlsNames != "":
		dns, ips, err := simgrpc.SplitNames(*tlsNames)
		if err != nil {
			fail("%v", err)
		}
		ca, err := simgrpc.NewCA(dns, ips)
		if err != nil {
			fail("making the CA: %v", err)
		}
		cert, err := ca.Leaf(dns, ips)
		if err != nil {
			fail("making the TLS certificate: %v", err)
		}
		tlsConfig = simgrpc.ServerTLS(cert)
		if err := simgrpc.WriteCA(*caOut, ca.PEM); err != nil {
			fail("%v", err)
		}
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "proctor-sim grpc: %v\n", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	sim := simgrpc.New(routes, Version, logger)
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetHTTP2(true)
	protocols.SetUnencryptedHTTP2(true)
	srv := &http.Server{
		Handler:           sim,
		Protocols:         &protocols,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ErrorLog:          logger,
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		sim.Stop()
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shut); err != nil {
			_ = srv.Close()
		}
	}()
	scheme := "plaintext HTTP/2 (h2c) and HTTP/1.1"
	if tlsConfig != nil {
		scheme = "TLS"
		ln = tls.NewListener(ln, tlsConfig)
	}
	logger.Printf("version %s listening on %s with %s (%d routes, %d methods from %d protos in %s, sha256 %s)", Version, ln.Addr(), scheme, len(routes.List), len(routes.Methods), len(routes.Files), *routesFile, routes.SHA256)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "proctor-sim grpc: %v\n", err)
		os.Exit(1)
	}
	<-done
	logger.Printf("stopped")
}
