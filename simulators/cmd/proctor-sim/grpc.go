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
	simgrpc "proctor/simulators/grpc"
	"proctor/simulators/simtls"
)

func runGRPC(args []string) {
	flags := flag.NewFlagSet("proctor-sim grpc", flag.ContinueOnError)
	addr := flags.String("addr", "127.0.0.1:18198", "address to listen on")
	routesFile := flags.String("file", "", "the route file (required)")
	var serve simtls.Flags
	serve.Register(flags, "the --tls-name certificate")
	parseFlags(flags, args)
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "proctor-sim grpc: "+format+"\n", args...)
		os.Exit(2)
	}
	if *routesFile == "" {
		fail("--file FILE is required")
	}
	if err := serve.Check(); err != nil {
		fail("%v", err)
	}
	if err := serve.CheckCAUsed(); err != nil {
		fail("%v", err)
	}
	routes, err := simgrpc.Load(*routesFile)
	if err != nil {
		fail("%s: %v", *routesFile, err)
	}
	logger := log.New(os.Stderr, "proctor-sim grpc: ", log.LstdFlags|log.LUTC)

	tlsConfig, err := serve.Config("h2", "http/1.1")
	if err != nil {
		fail("%v", err)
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
	logger.Printf("version %s listening on %s with %s (%s, %s from %s in %s, sha256 %s)", Version, ln.Addr(), scheme, plural.Count(len(routes.List), "route"), plural.Count(len(routes.Methods), "method"), plural.Count(len(routes.Files), "proto"), *routesFile, routes.SHA256)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "proctor-sim grpc: %v\n", err)
		os.Exit(1)
	}
	<-done
	logger.Printf("stopped")
}
