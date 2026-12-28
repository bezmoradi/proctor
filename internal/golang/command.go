package golang

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/version"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"proctor/internal/lifecycle"
)

const (
	goLimit     = 10 * time.Minute
	outputGrace = time.Second
	shownErrors = 1000
)

var (
	ownOverlay  = regexp.MustCompile(`(^|[\s'"])--?overlay=`)
	missedCache = regexp.MustCompile(`[/\\][0-9a-f]{64}-[ad]: no such file or directory`)
	errTooLong  = errors.New("didn't end within")
)

type toolchain struct {
	GOVERSION, GOFLAGS string
}

func (r *Reader) goCommand(ctx context.Context, dir string, set []string, args ...string) ([]byte, error) {
	cmd := exec.Command(r.goProgram, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), append([]string{"PWD=" + dir, "GOOS=" + runtime.GOOS, "GOARCH=" + runtime.GOARCH}, set...)...)
	cmd.WaitDelay = outputGrace
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	s := lifecycle.RunCommand(ctx, cmd, lifecycle.Limit{Time: goLimit})
	switch {
	case s.Stopped:
		return nil, errInterrupted
	case s.TimedOut:
		return nil, fmt.Errorf("go %s %w %s", args[0], errTooLong, s.After)
	case !s.OK() && missedCache.Match(stderr.Bytes()):
		return nil, fmt.Errorf("go %s: files of Go's build cache went missing while go used them, so something else emptied the cache; run the command again: %s", args[0], oneLineOf(stderr.String()))
	case !s.OK() && stderr.Len() > 0:
		return nil, goRefusal("go " + args[0] + ": " + oneLineOf(stderr.String()))
	case !s.OK():
		return nil, fmt.Errorf("go %s: %s", args[0], s.Error)
	}
	return stdout.Bytes(), nil
}

type goRefusal string

func (g goRefusal) Error() string { return string(g) }

func oneLineOf(text string) string {
	line := strings.Join(strings.FieldsFunc(text, func(c rune) bool { return c == '\n' || c == '\r' }), "; ")
	if len(line) > shownErrors {
		return strings.ToValidUTF8(line[:shownErrors], "") + "..."
	}
	return line
}

func (r *Reader) toolchain(ctx context.Context, dir string) (toolchain, error) {
	var t toolchain
	text, err := r.goCommand(ctx, dir, nil, "env", "-json", "GOVERSION", "GOFLAGS")
	if err != nil {
		return t, err
	}
	if err := json.Unmarshal(text, &t); err != nil {
		return t, fmt.Errorf("go env gave an answer that can't be read: %w", err)
	}
	if !version.IsValid(strings.Fields(t.GOVERSION + " ?")[0]) {
		return t, fmt.Errorf("go env gave the version %q, which can't be read", t.GOVERSION)
	}
	if ownOverlay.MatchString(t.GOFLAGS) {
		return t, errors.New("GOFLAGS holds -overlay, which Proctor needs for a file of its own; take it out for this command")
	}
	return t, nil
}

func (t toolchain) newer() bool {
	return newerLanguage(strings.Fields(t.GOVERSION)[0])
}

func newerLanguage(than string) bool {
	return version.Compare(version.Lang(than), version.Lang(ownVersion())) > 0
}

func ownVersion() string { return strings.Fields(runtime.Version())[0] }
