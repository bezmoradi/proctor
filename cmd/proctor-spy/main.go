package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	self        = "proctor-spy"
	envFile     = "PROCTOR_SPY_FILE"
	envSecrets  = "PROCTOR_SPY_SECRETS"
	envRealDir  = "PROCTOR_SPY_REAL_DIR"
	minSecret   = 8
	maxSecrets  = 1 << 20
	redacted    = "[redacted]"
	exitNoStart = 127
	exitNoExec  = 126
)

type record struct {
	Kind           string   `json:"kind"`
	At             string   `json:"at"`
	PID            int      `json:"pid"`
	Program        string   `json:"program"`
	Dir            string   `json:"dir"`
	Argv           []string `json:"argv"`
	EnvNames       []string `json:"env_names"`
	SecretsChecked int      `json:"secrets_checked"`
	SecretHits     []string `json:"secret_hits"`
	SecretPlaces   []place  `json:"secret_places"`
}

type place struct {
	Name  string `json:"name"`
	Place string `json:"place"`
}

type secret struct{ name, value string }

func main() {
	program, argv := target(os.Args)
	path := resolve(program)
	secrets := readSecrets()
	env := os.Environ()
	write(build(path, argv, env, secrets))
	err := syscall.Exec(path, argv, env)
	code := exitNoStart
	if errors.Is(err, fs.ErrPermission) {
		code = exitNoExec
	}
	fail(code, "couldn't run %s: %v", path, err)
}

func fail(code int, format string, args ...any) {
	fmt.Fprintf(os.Stderr, self+": "+format+"\n", args...)
	os.Exit(code)
}

func target(args []string) (string, []string) {
	name := filepath.Base(args[0])
	if name != self {
		dir := os.Getenv(envRealDir)
		if dir == "" || !filepath.IsAbs(dir) {
			fail(exitNoStart, "started as %s, so it runs %s/%s, but %s isn't an absolute path; set it, or start it as %s -- PROGRAM [ARGS...]", name, envRealDir, name, envRealDir, self)
		}
		return filepath.Join(dir, name), append([]string(nil), args...)
	}
	if len(args) < 3 || args[1] != "--" || args[2] == "" {
		fail(exitNoStart, "usage: %s=FILE [%s=FILE] %s -- PROGRAM [ARGS...]", envFile, envSecrets, self)
	}
	return args[2], append([]string(nil), args[2:]...)
}

func resolve(program string) string {
	path := program
	if !strings.Contains(program, "/") {
		found, err := exec.LookPath(program)
		if err != nil {
			fail(exitNoStart, "%s isn't on PATH", program)
		}
		path = found
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		fail(exitNoStart, "couldn't resolve %s: %v", path, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		fail(exitNoStart, "%s: %v", abs, err)
	}
	if info.IsDir() {
		fail(exitNoExec, "%s is a folder", abs)
	}
	if me, err := os.Executable(); err == nil {
		if mine, err := os.Stat(me); err == nil && os.SameFile(mine, info) {
			fail(exitNoStart, "%s is %s itself, so it would run itself forever; give it the real program", abs, self)
		}
	}
	return abs
}

func readSecrets() []secret {
	file := os.Getenv(envSecrets)
	if file == "" {
		return nil
	}
	f, err := os.Open(file)
	if err != nil {
		fail(exitNoStart, "%s: %v", envSecrets, err)
	}
	defer func() { _ = f.Close() }()
	var out []secret
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), maxSecrets)
	line := 0
	for sc.Scan() {
		line++
		text := strings.TrimSuffix(sc.Text(), "\r")
		if strings.TrimSpace(text) == "" || strings.HasPrefix(text, "#") {
			continue
		}
		name, value, ok := strings.Cut(text, "=")
		if !ok || !validName(name) {
			fail(exitNoStart, "%s line %d isn't NAME=VALUE with a name of letters, digits and _; the value isn't shown", file, line)
		}
		if seen[name] {
			fail(exitNoStart, "%s names %s twice", file, name)
		}
		seen[name] = true
		if len(value) < minSecret {
			fail(exitNoStart, "%s: the value of %s is shorter than %d bytes, too short to search for without false hits; the value isn't shown", file, name, minSecret)
		}
		out = append(out, secret{name: name, value: value})
	}
	if err := sc.Err(); err != nil {
		fail(exitNoStart, "reading %s: %v", file, err)
	}
	return out
}

func validName(name string) bool {
	if name == "" || name[0] >= '0' && name[0] <= '9' {
		return false
	}
	for _, c := range name {
		if !(c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

func build(path string, argv, env []string, secrets []secret) record {
	dir, _ := os.Getwd()
	rec := record{
		Kind:           "exec",
		At:             time.Now().UTC().Format(time.RFC3339Nano),
		PID:            os.Getpid(),
		Program:        path,
		Dir:            dir,
		Argv:           make([]string, len(argv)),
		EnvNames:       []string{},
		SecretsChecked: len(secrets),
		SecretHits:     []string{},
		SecretPlaces:   []place{},
	}
	byLength := append([]secret(nil), secrets...)
	sort.SliceStable(byLength, func(i, j int) bool { return len(byLength[i].value) > len(byLength[j].value) })
	hits := map[string]bool{}
	hit := func(s secret, where string) {
		if !hits[s.name] {
			hits[s.name] = true
			rec.SecretHits = append(rec.SecretHits, s.name)
		}
		rec.SecretPlaces = append(rec.SecretPlaces, place{Name: s.name, Place: where})
	}
	for i, a := range argv {
		for _, s := range byLength {
			if strings.Contains(a, s.value) {
				hit(s, "argv "+strconv.Itoa(i))
			}
		}
		for _, s := range byLength {
			a = strings.ReplaceAll(a, s.value, redacted)
		}
		rec.Argv[i] = a
	}
	names := map[string]bool{}
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if name == envFile || name == envSecrets || name == envRealDir {
			continue
		}
		if !names[name] {
			names[name] = true
			rec.EnvNames = append(rec.EnvNames, name)
		}
		for _, s := range byLength {
			if strings.Contains(value, s.value) {
				hit(s, "env "+name)
			}
		}
	}
	sort.Strings(rec.EnvNames)
	sort.Strings(rec.SecretHits)
	sort.SliceStable(rec.SecretPlaces, func(i, j int) bool { return rec.SecretPlaces[i].Name < rec.SecretPlaces[j].Name })
	return rec
}

func write(rec record) {
	file := os.Getenv(envFile)
	if file == "" || !filepath.IsAbs(file) {
		fail(exitNoStart, "%s must name a file by its absolute path, where the spy appends one JSON line for each program it runs", envFile)
	}
	dir := filepath.Dir(file)
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		fail(exitNoStart, "%s: the folder %s doesn't exist and couldn't be made: %v; make it, or point %s at a file in a folder the program's user can write", envFile, dir, err, envFile)
	}
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(rec); err != nil {
		fail(exitNoStart, "couldn't encode the record: %v", err)
	}
	line := []byte(buf.String())
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		fail(exitNoStart, "couldn't open %s %s to append its record: %v", envFile, file, err)
	}
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		_ = f.Close()
		fail(exitNoStart, "%s %s isn't a regular file; point it at a file the spy appends to", envFile, file)
	}
	if err := lock(f); err != nil {
		_ = f.Close()
		fail(exitNoStart, "couldn't lock %s to append its record: %v", file, err)
	}
	n, werr := f.Write(line)
	if werr == nil && n != len(line) {
		werr = fmt.Errorf("wrote %d of %d bytes", n, len(line))
	}
	cerr := f.Close()
	if werr != nil || cerr != nil {
		fail(exitNoStart, "couldn't append its record to %s: %v", file, errors.Join(werr, cerr))
	}
}

func lock(f *os.File) error {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}
