package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"

	"github.com/bezmoradi/proctor/protocol/plural"
	simmcp "proctor/simulators/mcp"
)

const relayReadLimit = simmcp.MaxFill + simmcp.MaxMessageRead

func runMCP(args []string) {
	flags := flag.NewFlagSet("proctor-sim mcp", flag.ContinueOnError)
	addr := flags.String("addr", "127.0.0.1:18196", "address to listen on")
	file := flags.String("file", "", "the sim's file (required, unless --connect)")
	connect := flags.String("connect", "", "relay: the address of a running proctor-sim mcp, such as http://127.0.0.1:18196; with --server, speak MCP's stdio transport on stdin and stdout for that server")
	server := flags.String("server", "", "relay: the id of the server in the sim's file to speak for (with --connect)")
	parseFlags(flags, args)
	fail := func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, "proctor-sim mcp: "+format+"\n", args...)
		os.Exit(2)
	}
	set := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })
	switch {
	case *connect != "" || *server != "":
		switch {
		case *connect == "" || *server == "":
			fail("--connect and --server go together: the relay speaks for one server of a running sim")
		case set["file"] || set["addr"]:
			fail("--file and --addr start the sim; the relay takes only --connect and --server")
		}
		os.Exit(relay(*connect, *server))
	case *file == "":
		fail("--file FILE is required")
	}
	f, err := simmcp.Load(*file)
	if err != nil {
		fail("%s: %v", *file, err)
	}
	logger := log.New(os.Stderr, "proctor-sim mcp: ", log.LstdFlags|log.LUTC)
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "proctor-sim mcp: %v\n", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	sim := simmcp.New(f, Version, logger)
	srv := &http.Server{
		Handler:           sim,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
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
	logger.Printf("version %s listening on http://%s, control API http://%s/%s/ (%s from %s, sha256 %s)", Version, ln.Addr(), ln.Addr(), simmcp.ControlRoot, plural.Count(len(f.Servers), "server"), *file, f.SHA256)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "proctor-sim mcp: %v\n", err)
		os.Exit(1)
	}
	<-done
	logger.Printf("stopped")
}

func relay(connect, server string) int {
	fail := func(format string, args ...any) int {
		fmt.Fprintf(os.Stderr, "proctor-sim mcp relay: "+format+"\n", args...)
		return 1
	}
	u, err := url.Parse(connect)
	switch {
	case err != nil:
		return fail("--connect: %v", err)
	case u.Scheme != "http" || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.User != nil || u.Fragment != "":
		return fail("--connect %q must be the sim's address, http://HOST:PORT, as it logs it", connect)
	}
	target := "ws://" + u.Host + simmcp.StdioPath + "?" + url.Values{"server": {server}}.Encode()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dial, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(dial, target, nil)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			return fail("the sim at %s has no server %q", connect, server)
		}
		return fail("connecting to the sim at %s: %v", connect, err)
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(relayReadLimit)
	var stdinClosed atomic.Bool
	go func() {
		if err := pumpStdin(ctx, conn); err != nil {
			fmt.Fprintf(os.Stderr, "proctor-sim mcp relay: %v\n", err)
			_ = conn.Close(websocket.StatusInternalError, "the relay couldn't read its stdin")
			return
		}
		stdinClosed.Store(true)
		_ = conn.Close(websocket.StatusNormalClosure, "stdin closed")
	}()
	out := bufio.NewWriter(os.Stdout)
	for {
		_, r, err := conn.Reader(ctx)
		if err != nil {
			var ce websocket.CloseError
			if errors.As(err, &ce) && (ce.Code == websocket.StatusNormalClosure || ce.Code == websocket.StatusGoingAway) {
				return 0
			}
			if ctx.Err() != nil || stdinClosed.Load() {
				return 0
			}
			return fail("the connection to the sim ended: %v", err)
		}
		var channel [1]byte
		if _, err := io.ReadFull(r, channel[:]); err != nil {
			if stdinClosed.Load() {
				return 0
			}
			return fail("reading from the sim: %v", err)
		}
		var w io.Writer
		switch channel[0] {
		case 'o':
			w = out
		case 'e':
			w = os.Stderr
		default:
			return fail("the sim sent a message for channel %q, which the relay doesn't have", channel[0])
		}
		if _, err := io.Copy(w, r); err != nil {
			if stdinClosed.Load() && errors.Is(err, net.ErrClosed) {
				return 0
			}
			return fail("writing what the sim sent: %v", err)
		}
		if err := out.Flush(); err != nil {
			return fail("writing to stdout: %v", err)
		}
	}
}

func pumpStdin(ctx context.Context, conn *websocket.Conn) error {
	in := bufio.NewReaderSize(os.Stdin, 64<<10)
	for {
		chunk, err := in.ReadSlice('\n')
		if len(chunk) == 0 && err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		w, werr := conn.Writer(ctx, websocket.MessageBinary)
		if werr != nil {
			return werr
		}
		for {
			last := len(chunk) > 0 && chunk[len(chunk)-1] == '\n'
			if last {
				chunk = chunk[:len(chunk)-1]
			}
			if _, werr := w.Write(chunk); werr != nil {
				return werr
			}
			if last || err != nil && !errors.Is(err, bufio.ErrBufferFull) {
				break
			}
			chunk, err = in.ReadSlice('\n')
		}
		if werr := w.Close(); werr != nil {
			return werr
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}
