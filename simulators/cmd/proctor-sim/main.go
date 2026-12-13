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
	default:
		usage(os.Args[1])
	}
}

func usage(got string) {
	if got != "" && !strings.HasPrefix(got, "-") {
		fmt.Fprintf(os.Stderr, "proctor-sim: unknown mode %q\n", got)
	}
	fmt.Fprintf(os.Stderr, "usage: proctor-sim MODE [flags], MODE one of %s; proctor-sim MODE -h lists the mode's flags\n", strings.Join(modes, ", "))
	os.Exit(2)
}
