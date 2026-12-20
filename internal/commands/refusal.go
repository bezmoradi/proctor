package commands

import (
	"fmt"
	"io"
)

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
