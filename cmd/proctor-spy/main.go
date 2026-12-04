package main

import (
	"bufio"
	"bytes"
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
	envOut      = "PROCTOR_SPY_OUT"
	envSecrets  = "PROCTOR_SPY_SECRETS"
	envRealDir  = "PROCTOR_SPY_REAL_DIR"
	minSecret   = 8
	maxSecrets  = 1 << 20
	redacted    = "[redacted]"
	exitNoStart = 127
	exitNoExec  = 126
)

type record struct {
	Time           string   `json:"time"`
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
		fail(exitNoStart, "usage: %s=DIR [%s=FILE] %s -- PROGRAM [ARGS...]", envOut, envSecrets, self)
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
		Time:           time.Now().UTC().Format(time.RFC3339Nano),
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
		if name == envOut || name == envSecrets || name == envRealDir {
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
	dir := os.Getenv(envOut)
	if dir == "" || !filepath.IsAbs(dir) {
		fail(exitNoStart, "%s must name a folder by its absolute path, where each run's record is written", envOut)
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		fail(exitNoStart, "%s %s doesn't exist and couldn't be made: %v; make its parent folder, or point it at a folder the program's user can write", envOut, dir, err)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		fail(exitNoStart, "%s %s isn't a folder; point it at a folder the program's user can write", envOut, dir)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rec); err != nil {
		fail(exitNoStart, "couldn't encode the record: %v", err)
	}
	name := fmt.Sprintf("%d-%d.json", time.Now().UnixNano(), rec.PID)
	part := filepath.Join(dir, "."+name+".part")
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		fail(exitNoStart, "couldn't write a record in %s: %v", dir, err)
	}
	_, werr := f.Write(buf.Bytes())
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(part)
		fail(exitNoStart, "couldn't write %s: %v", part, errors.Join(werr, cerr))
	}
	if err := os.Rename(part, filepath.Join(dir, name)); err != nil {
		_ = os.Remove(part)
		fail(exitNoStart, "couldn't write a record in %s: %v", dir, err)
	}
}
