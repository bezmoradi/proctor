package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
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
		noArguments(os.Args[1], args)
		fmt.Println(Version)
	case "-h", "--help", "help":
		noArguments(os.Args[1], args)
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

func noArguments(command string, args []string) {
	if len(args) > 0 {
		fmt.Fprintf(os.Stderr, "proctor-sim %s: unexpected argument %q\n", command, args[0])
		os.Exit(2)
	}
}

func parseFlags(flags *flag.FlagSet, args []string) {
	flags.SetOutput(io.Discard)
	err := flags.Parse(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		fmt.Printf("usage: %s [flags]\n", flags.Name())
		flags.SetOutput(os.Stdout)
		flags.PrintDefaults()
		os.Exit(0)
	case err != nil:
		fmt.Fprintf(os.Stderr, "%s: %s; %s -h lists its flags\n", flags.Name(), flagProblem(err), flags.Name())
		os.Exit(2)
	case flags.NArg() > 0:
		fmt.Fprintf(os.Stderr, "%s: unexpected argument %q\n", flags.Name(), flags.Arg(0))
		os.Exit(2)
	}
}

var (
	undefinedFlag = regexp.MustCompile(`^flag provided but not defined: -+(.+)$`)
	flagNeedsArg  = regexp.MustCompile(`^flag needs an argument: -+(.+)$`)
	badBoolValue  = regexp.MustCompile(`^invalid boolean value (".*") for -+([^:]+): `)
	badBoolFlag   = regexp.MustCompile(`^invalid boolean flag ([^:]+): `)
	badFlagSyntax = regexp.MustCompile(`^bad flag syntax: (.+)$`)
	badFlagValue  = regexp.MustCompile(`^invalid value (".*") for flag -+([^:]+): (.+)$`)
)

func flagProblem(err error) string {
	msg := err.Error()
	if m := undefinedFlag.FindStringSubmatch(msg); m != nil {
		return "unknown flag --" + m[1]
	}
	if m := flagNeedsArg.FindStringSubmatch(msg); m != nil {
		return "--" + m[1] + " needs a value"
	}
	if m := badBoolValue.FindStringSubmatch(msg); m != nil {
		return "--" + m[2] + " takes true or false, or no value for true, not " + m[1]
	}
	if m := badBoolFlag.FindStringSubmatch(msg); m != nil {
		return "--" + m[1] + " takes true or false, or no value for true"
	}
	if m := badFlagValue.FindStringSubmatch(msg); m != nil {
		return "--" + m[2] + " can't be " + m[1] + ": " + m[3]
	}
	if m := badFlagSyntax.FindStringSubmatch(msg); m != nil {
		return fmt.Sprintf("%q isn't a flag; write --name or --name=value", m[1])
	}
	return msg
}
