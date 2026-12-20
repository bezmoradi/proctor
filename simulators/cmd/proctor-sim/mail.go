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

	simmail "proctor/simulators/mail"
)

func runMail(args []string) {
	flags := flag.NewFlagSet("proctor-sim mail", flag.ExitOnError)
	configFile := flags.String("file", "", "the configuration file: users, their folders and seeded messages (required)")
	smtpAddr := flags.String("smtp", "127.0.0.1:18587", "SMTP submission with STARTTLS; empty turns it off")
	smtpsAddr := flags.String("smtps", "", "SMTP over implicit TLS (SMTPS); empty turns it off")
	imapAddr := flags.String("imap", "", "IMAP with STARTTLS; empty turns it off")
	imapsAddr := flags.String("imaps", "127.0.0.1:18993", "IMAP over implicit TLS; empty turns it off")
	controlAddr := flags.String("control", "127.0.0.1:18197", "the HTTP control API the fake driver reads")
	hostname := flags.String("hostname", "", "the name in the SMTP and IMAP greetings (default: the first --tls-name host name)")
	certFile := flags.String("cert", "", "TLS: your own PEM certificate (with --key)")
	keyFile := flags.String("key", "", "TLS: your own PEM private key (with --cert)")
	tlsNames := flags.String("tls-name", "", "TLS: comma-separated host names and IP addresses for a certificate made at start (with --ca-out)")
	caOut := flags.String("ca-out", "", "TLS: where to write the CA certificate that signs the --tls-name certificate")
	_ = flags.Parse(args)
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "proctor-sim mail: "+format+"\n", args...)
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
	case *certFile == "" && *tlsNames == "":
		fail("the sim speaks SMTP and IMAP only over TLS, as a real provider does: give --tls-name NAMES --ca-out FILE, or --cert FILE --key FILE")
	case *smtpAddr == "" && *smtpsAddr == "" && *imapAddr == "" && *imapsAddr == "":
		fail("--smtp, --smtps, --imap and --imaps are all off; turn on at least one")
	case *controlAddr == "":
		fail("--control is required: the fake driver reads the sim through it")
	}
	config, err := simmail.Load(*configFile, os.Getenv)
	if err != nil {
		fail("%s: %v", *configFile, err)
	}
	var tlsConfig *tls.Config
	if *certFile != "" {
		cert, err := tls.LoadX509KeyPair(*certFile, *keyFile)
		if err != nil {
			fail("--cert/--key: %v", err)
		}
		tlsConfig = simmail.ServerTLS(cert)
	} else {
		dns, ips, err := simmail.SplitNames(*tlsNames)
		if err != nil {
			fail("%v", err)
		}
		ca, err := simmail.NewCA(dns, ips)
		if err != nil {
			fail("making the CA: %v", err)
		}
		cert, err := ca.Leaf(dns, ips)
		if err != nil {
			fail("making the TLS certificate: %v", err)
		}
		if err := simmail.WriteCA(*caOut, ca.PEM); err != nil {
			fail("%v", err)
		}
		tlsConfig = simmail.ServerTLS(cert)
		if *hostname == "" && len(dns) > 0 {
			*hostname = strings.TrimPrefix(dns[0], "*.")
		}
	}
	if *hostname == "" {
		*hostname = simmail.SimName
	}
	if strings.ContainsAny(*hostname, " \r\n") {
		fail("--hostname %q holds a space or a line break", *hostname)
	}
	logger := log.New(os.Stderr, "proctor-sim mail: ", log.LstdFlags|log.LUTC)
	sim, err := simmail.New(config, tlsConfig, *hostname, Version, logger)
	if err != nil {
		fail("%s: %v", *configFile, err)
	}
	type bound struct {
		kind string
		ln   net.Listener
	}
	var listeners []bound
	for _, l := range []struct{ kind, addr string }{{"smtp", *smtpAddr}, {"smtps", *smtpsAddr}, {"imap", *imapAddr}, {"imaps", *imapsAddr}} {
		if l.addr == "" {
			continue
		}
		ln, err := net.Listen("tcp", l.addr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "proctor-sim mail: --%s %s: %v\n", l.kind, l.addr, err)
			os.Exit(1)
		}
		sim.AddListener(l.kind, ln)
		listeners = append(listeners, bound{l.kind, ln})
	}
	cln, err := net.Listen("tcp", *controlAddr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "proctor-sim mail: --control %s: %v\n", *controlAddr, err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{
		Handler:           sim,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	janitor := make(chan struct{})
	go sim.Janitor(janitor)
	errs := make(chan error, len(listeners)+1)
	for _, b := range listeners {
		go func() { errs <- sim.Serve(b.kind, b.ln) }()
	}
	go func() {
		if err := srv.Serve(cln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errs <- err
			return
		}
		errs <- nil
	}()
	var parts []string
	for _, b := range listeners {
		parts = append(parts, b.kind+" "+b.ln.Addr().String())
	}
	if !isLoopback(cln.Addr()) {
		logger.Printf("warning: the control API listens on %s, beyond loopback; it hands out every message the application sent, so keep it on a private network", cln.Addr())
	}
	logger.Printf("version %s as %s: %s, control http://%s (%d users from %s, sha256 %s); nothing is relayed", Version, *hostname, strings.Join(parts, ", "), cln.Addr(), len(config.Users), *configFile, config.SHA256)
	select {
	case <-ctx.Done():
	case err := <-errs:
		if err != nil {
			fmt.Fprintf(os.Stderr, "proctor-sim mail: %v\n", err)
			os.Exit(1)
		}
	}
	close(janitor)
	for _, b := range listeners {
		_ = b.ln.Close()
	}
	sim.CloseAll()
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shut); err != nil {
		_ = srv.Close()
	}
	logger.Printf("stopped")
}

func isLoopback(a net.Addr) bool {
	ta, isTCP := a.(*net.TCPAddr)
	return isTCP && ta.IP.IsLoopback()
}
