package main

import (
	"fmt"
	"os"
	"strings"
)

var Version = "0.0.0-dev"

var modes = []string{"http", "ws", "grpc", "oidc", "mail", "ses", "otel", "mcp"}

func main() {
	if len(os.Args) < 2 {
		usage("")
	}
	args := os.Args[2:]
	switch os.Args[1] {
	case "http":
		runHTTP(args)
	case "ws":
		runWs(args)
	case "grpc":
		runGRPC(args)
	case "oidc":
		runOIDC(args)
	case "mail":
		runMail(args)
	case "ses":
		runSES(args)
	case "otel":
		runOtel(args)
	case "mcp":
		runMCP(args)
	case "version", "--version":
		fmt.Println(Version)
	case "-h", "--help", "help":
		fmt.Println(usageLine)
	default:
		usage(os.Args[1])
	}
}

var usageLine = "usage: proctor-sim MODE [flags], MODE one of " + strings.Join(modes, ", ") + "; proctor-sim MODE -h lists the mode's flags"

func usage(got string) {
	switch {
	case got == "":
		fmt.Fprintln(os.Stderr, "proctor-sim: give a mode")
	case strings.HasPrefix(got, "-"):
		fmt.Fprintf(os.Stderr, "proctor-sim: give a mode before the flags, not %q\n", got)
	default:
		fmt.Fprintf(os.Stderr, "proctor-sim: unknown mode %q\n", got)
	}
	fmt.Fprintln(os.Stderr, usageLine)
	os.Exit(2)
}
