package lifecycle

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
	"proctor/internal/model"
)

type Script struct {
	Path       string `json:"path"`
	ExitCode   int    `json:"exit_code"`
	TimedOut   bool   `json:"timed_out,omitempty"`
	Stopped    bool   `json:"interrupted,omitempty"`
	Error      string `json:"error,omitempty"`
	DurationMS int64  `json:"duration_ms"`
	Log        string `json:"log,omitempty"`
	limit      Limit
}

type Limit struct {
	Time time.Duration
	Flag string
}

func (s *Script) OK() bool { return s != nil && s.ExitCode == 0 && s.Error == "" }

func (s *Script) Problem() string {
	switch {
	case s.TimedOut:
		return fmt.Sprintf("timed out after %s (%s)", duration.Format(s.limit.Time), s.limit.Flag)
	case s.Stopped:
		return "was interrupted"
	case s.Error != "" && s.ExitCode == -1:
		return "couldn't run: " + s.Error
	case s.Error != "" && s.ExitCode == 0:
		return s.Error
	}
	return fmt.Sprintf("exited %d", s.ExitCode)
}

const (
	EnvFileVar   = "PROCTOR_ENV_FILE"
	CheckoutVar  = "PROCTOR_CHECKOUT"
	SharedDirVar = "PROCTOR_SHARED_DIR"
	maxEnvFile   = 1 << 20
	envNameChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz_0123456789"
)

func ScriptEnv(set ...string) []string {
	names := map[string]bool{}
	for _, kv := range set {
		name, _, _ := strings.Cut(kv, "=")
		names[name] = true
	}
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if !names[name] && !strings.HasPrefix(name, "PROCTOR_INSTANCE") && !strings.HasPrefix(name, "PROCTOR_MUTANT") && name != EnvFileVar {
			env = append(env, kv)
		}
	}
	return append(env, set...)
}

var minimalNames = append([]string{"PATH", "HOME", "TMPDIR", "USER", "LOGNAME", "LANG", "LC_ALL"}, model.DockerClientEnv...)

func MinimalScriptEnv(given []string, set ...string) []string {
	var env []string
	for _, name := range minimalNames {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return append(append(env, given...), set...)
}

func ValidEnvName(name string) bool {
	return name != "" && strings.Trim(name, envNameChars) == "" && (name[0] < '0' || name[0] > '9')
}

func ReadEnvFile(path string) (map[string]string, error) {
	fi, err := os.Lstat(path)
	switch {
	case err != nil:
		return nil, err
	case !fi.Mode().IsRegular():
		return nil, errors.New("it isn't a regular file any more; write NAME=value lines into it, don't replace it")
	case fi.Size() > maxEnvFile:
		return nil, fmt.Errorf("it holds %d bytes, more than %d", fi.Size(), maxEnvFile)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	vars := map[string]string{}
	for i, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		switch {
		case !ok:
			return nil, fmt.Errorf("line %d isn't NAME=value", i+1)
		case name == "" || strings.Trim(name, envNameChars) != "" || name[0] >= '0' && name[0] <= '9':
			return nil, fmt.Errorf("line %d: the name before = must be letters, digits and _, not starting with a digit", i+1)
		case strings.ContainsAny(value, "\r\x00"):
			return nil, fmt.Errorf("line %d: the value of %s holds a carriage return or a NUL byte", i+1, name)
		}
		if _, dup := vars[name]; dup {
			return nil, fmt.Errorf("line %d: %s is set twice", i+1, name)
		}
		vars[name] = value
	}
	return vars, nil
}

func EnvFileSecrets(path string) []string {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxEnvFile))
	if err != nil && len(data) == 0 {
		return nil
	}
	var out []string
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		value := line
		if _, v, ok := strings.Cut(line, "="); ok {
			value = v
		}
		for _, v := range []string{value, strings.TrimSpace(value), strings.Trim(strings.TrimSpace(value), `"'`)} {
			if v != "" {
				out = append(out, v)
			}
		}
	}
	return out
}
