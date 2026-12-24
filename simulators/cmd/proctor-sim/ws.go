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
	"proctor/simulators/simtls"
	simws "proctor/simulators/ws"
)

func runWs(args []string) {
	flags := flag.NewFlagSet("proctor-sim ws", flag.ContinueOnError)
	addr := flags.String("addr", "127.0.0.1:18195", "address to listen on")
	routesFile := flags.String("file", "", "the route file (required)")
	var serve simtls.Flags
	serve.Register(flags, "the --tls-name certificate")
	parseFlags(flags, args)
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "proctor-sim ws: "+format+"\n", args...)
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
	routes, err := simws.Load(*routesFile)
	if err != nil {
		fail("%s: %v", *routesFile, err)
	}
	logger := log.New(os.Stderr, "proctor-sim ws: ", log.LstdFlags|log.LUTC)

	tlsConfig, err := serve.Config("http/1.1")
	if err != nil {
		fail("%v", err)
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
	logger.Printf("version %s listening on %s://%s, control API %s://%s/%s/ (%s from %s, sha256 %s)", Version, scheme, ln.Addr(), control, ln.Addr(), simws.ControlRoot, plural.Count(len(routes.List), "route"), *routesFile, routes.SHA256)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "proctor-sim ws: %v\n", err)
		os.Exit(1)
	}
	<-done
	logger.Printf("stopped")
}
