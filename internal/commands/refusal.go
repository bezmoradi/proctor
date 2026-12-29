package commands

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type startRefusal struct {
	msg         string
	interrupted bool
}

func (e *startRefusal) Error() string { return e.msg }

const interruptedMsg = "interrupted (SIGINT, SIGTERM, SIGHUP or SIGPIPE)"

func interruptedStart(err error) *startRefusal {
	msg := interruptedMsg + " while it looked for the repository"
	if err != nil {
		msg = err.Error()
	}
	return &startRefusal{msg: msg, interrupted: true}
}

func errorDoc(code int, msgs []string) map[string]any {
	return map[string]any{"result": resultName(code), "exit_code": code, "errors": safeAll(msgs)}
}

func refuseCommand(stdout, stderr io.Writer, command string, asJSON bool, code int, msgs ...string) int {
	for _, m := range msgs {
		fmt.Fprintf(stderr, "%s: %s\n", command, safe(m))
	}
	if !asJSON {
		return code
	}
	return writeJSON(stdout, stderr, command, errorDoc(code, msgs), code)
}

func internalMessage(v any) string {
	return safe("Proctor failed internally (a panic, recovered): " + fmt.Sprint(v))
}

func panicked(root *cobra.Command, args []string, v any, stdout, stderr io.Writer) int {
	cmd, _, err := root.Find(args)
	if err != nil {
		cmd = root
	}
	msg := internalMessage(v)
	fmt.Fprintf(stderr, "%s: %s\n", cmd.CommandPath(), msg)
	return refusedBeforeStart(cmd, exitError, msg, "Proctor failed", wantsJSON(cmd, args), stdout, stderr)
}

func wantsJSON(cmd *cobra.Command, args []string) bool {
	f := cmd.Flags().Lookup("json")
	if f == nil {
		return false
	}
	if f.Changed {
		return f.Value.String() == "true"
	}
	probe := pflag.NewFlagSet(cmd.Name(), pflag.ContinueOnError)
	probe.ParseErrorsAllowlist.UnknownFlags = true
	probe.SetOutput(io.Discard)
	asJSON := probe.Bool("json", false, "")
	if probe.Parse(args) != nil {
		return false
	}
	return *asJSON
}

func refusedBeforeStart(cmd *cobra.Command, code int, msg, early string, asJSON bool, stdout, stderr io.Writer) int {
	path := cmd.CommandPath()
	switch {
	case path == "proctor run" || path == "proctor mutate" || path == "proctor discover" || path == proveCommand:
		var t reportTarget
		f := cmd.Flags().Lookup("report")
		switch {
		case f == nil || !f.Changed:
		case code == exitError:
			fmt.Fprintf(stderr, "%s: no report written: %s before the path was checked\n", path, early)
		default:
			ctx, stop := interruptContext(stdout, stderr)
			defer stop()
			_, err := resolveConfig(ctx, cmd, stderr)
			t, err = screenReport(ctx, path, f.Value.String(), cmd.Flags().Lookup("repo").Value.String(), cmd.Flags().Lookup("config").Value.String(), err == nil, stderr)
			if err != nil {
				fmt.Fprintf(stderr, "%s: no report written: %s\n", path, safe(err.Error()))
			}
		}
		defer t.noteWithheld(path, stderr)
		return refusalReport(path, t.path, refusedRunMode(cmd), asJSON, code, msg, stdout, stderr)
	case !asJSON:
		return code
	case path == "proctor drivers pin":
		return writeJSON(stdout, stderr, path, pinResult{Config: cmd.Flags().Lookup("config").Value.String(), Drivers: []pinDriver{}, Result: resultName(code), ExitCode: code, Errors: []string{safe(msg)}}, code)
	case cmd.HasParent() && cmd.Parent().CommandPath() == "proctor env":
		command := "env " + cmd.Name()
		return writeJSON(stdout, stderr, path, &envReport{Command: command, Result: resultName(code), ExitCode: code, Errors: []string{safe(msg)}}, code)
	}
	return writeJSON(stdout, stderr, path, errorDoc(code, []string{msg}), code)
}

func refusedRunMode(cmd *cobra.Command) string {
	if cmd.Name() != "run" {
		return ""
	}
	given := func(name string) bool {
		f := cmd.Flags().Lookup(name)
		return f != nil && f.Value.String() == "true"
	}
	return runOptions{authoritative: given("authoritative"), rehearse: given("rehearse")}.mode()
}
