package main

import (
	"context"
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

	"proctor/simulators/ses"
)

type list []string

func (l *list) String() string { return strings.Join(*l, ",") }

func (l *list) Set(v string) error {
	for p := range strings.SplitSeq(v, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			return errors.New("each identity must be a domain or an address, and none may be empty; leave --identity out to accept every sender")
		}
		*l = append(*l, p)
	}
	return nil
}

func runSES(args []string) {
	flags := flag.NewFlagSet("proctor-sim ses", flag.ContinueOnError)
	addr := flags.String("addr", "127.0.0.1:18193", "address to listen on")
	var identities list
	flags.Var(&identities, "identity", "verified sender identity, a domain or an address (repeatable or comma-separated); none means every sender is accepted")
	parseFlags(flags, args)
	logger := log.New(os.Stderr, "proctor-sim ses: ", log.LstdFlags|log.LUTC)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "proctor-sim ses: %v\n", err)
		os.Exit(1)
	}
	srv := &http.Server{
		Handler:           ses.New(Version, identities, logger),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()
	logger.Printf("version %s listening on http://%s (verified identities: %s); keeps the newest %d emails and %d MiB, and a read reports overflow when it reaches past them", Version, ln.Addr(), describe(identities), ses.MaxKept, ses.MaxKeptBytes>>20)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "proctor-sim ses: %v\n", err)
		os.Exit(1)
	}
	<-done
}

func describe(ids list) string {
	if len(ids) == 0 {
		return "any sender"
	}
	return ids.String()
}
