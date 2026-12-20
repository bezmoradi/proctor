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

	simws "proctor/simulators/ws"
)

func runWs(args []string) {
	flags := flag.NewFlagSet("proctor-sim ws", flag.ExitOnError)
	addr := flags.String("addr", "127.0.0.1:18195", "address to listen on")
	routesFile := flags.String("file", "", "the route file (required)")
	certFile := flags.String("cert", "", "TLS: your own PEM certificate (with --key)")
	keyFile := flags.String("key", "", "TLS: your own PEM private key (with --cert)")
	tlsNames := flags.String("tls-name", "", "TLS: comma-separated host names and IP addresses for a certificate made at start (with --ca-out)")
	caOut := flags.String("ca-out", "", "TLS: where to write the CA certificate that signs the --tls-name certificate")
	_ = flags.Parse(args)
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "proctor-sim ws: "+format+"\n", args...)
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
		fail("--ca-out writes the CA for --tls-name, and there is no --tls-name")
	case *certFile != "" && *tlsNames != "":
		fail("--cert/--key and --tls-name/--ca-out are two ways to serve TLS; give one")
	}
	routes, err := simws.Load(*routesFile)
	if err != nil {
		fail("%s: %v", *routesFile, err)
	}
	logger := log.New(os.Stderr, "proctor-sim ws: ", log.LstdFlags|log.LUTC)

	var tlsConfig *tls.Config
	switch {
	case *certFile != "":
		cert, err := tls.LoadX509KeyPair(*certFile, *keyFile)
		if err != nil {
			fail("--cert/--key: %v", err)
		}
		tlsConfig = simws.ServerTLS(cert)
	case *tlsNames != "":
		dns, ips, err := simws.SplitNames(*tlsNames)
		if err != nil {
			fail("%v", err)
		}
		ca, err := simws.NewCA(dns, ips)
		if err != nil {
			fail("making the CA: %v", err)
		}
		cert, err := ca.Leaf(dns, ips)
		if err != nil {
			fail("making the TLS certificate: %v", err)
		}
		if err := simws.WriteCA(*caOut, ca.PEM); err != nil {
			fail("%v", err)
		}
		tlsConfig = simws.ServerTLS(cert)
	}

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "proctor-sim ws: %v\n", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	sim := simws.New(routes, Version, logger)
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
		sim.Stop(3 * time.Second)
		shut, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := srv.Shutdown(shut); err != nil {
			_ = srv.Close()
		}
	}()
	scheme, control := "ws", "http"
	if tlsConfig != nil {
		scheme, control = "wss", "https"
		ln = tls.NewListener(ln, tlsConfig)
	}
	logger.Printf("version %s listening on %s://%s, control API %s://%s/%s/ (%d routes from %s, sha256 %s)", Version, scheme, ln.Addr(), control, ln.Addr(), simws.ControlRoot, len(routes.List), *routesFile, routes.SHA256)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "proctor-sim ws: %v\n", err)
		os.Exit(1)
	}
	<-done
	logger.Printf("stopped")
}
