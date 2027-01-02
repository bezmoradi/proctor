package workcopy

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"proctor/internal/lifecycle"
)

type Script struct {
	lifecycle.Script
	LogTail []string `json:"log_tail,omitempty"`
}

type Env struct {
	Prefix      string
	Up, Down    string
	LogDir      string
	Marker      string
	Checkout    string
	InstanceDir string
	KeptEnv     string
	RunDir      string
	Env         []string
	UpLimit     lifecycle.Limit
	DownLimit   lifecycle.Limit
	Wait        lifecycle.Notice
}

type Copy struct {
	Up, Down    *Script
	LeftRunning []string
	Problem     string
	Stop        string
	Interrupted bool
	Hidden      []string
	Leftovers   []string
}

func (e Env) Prepare(ctx context.Context, path, lock, repoDir, sharedDir string) *Script {
	logPath := filepath.Join(e.LogDir, "prepare.log")
	release, err := lifecycle.LockInTurn(ctx, lock, e.Wait)
	if err != nil {
		return &Script{Path: path, ExitCode: -1, Error: "couldn't take its lock: " + err.Error(), Log: lifecycle.ShownPath(logPath)}
	}
	defer release()
	s := e.script(ctx, nil, path, repoDir, lifecycle.ScriptEnv("PROCTOR_INSTANCES=1", lifecycle.SharedDirVar+"="+sharedDir, lifecycle.RunDirVar+"="+e.RunDir, lifecycle.CheckoutVar+"="+repoDir), e.UpLimit, logPath)
	return &s
}

func (e Env) script(ctx context.Context, g *lifecycle.Group, path, workDir string, env []string, limit lifecycle.Limit, logPath string) Script {
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return Script{Path: path, ExitCode: -1, Error: "cannot open its log: " + err.Error(), Log: lifecycle.ShownPath(logPath)}
	}
	defer f.Close()
	s := g.Run(ctx, path, workDir, nil, env, limit, f)
	s.Log = lifecycle.ShownPath(logPath)
	return Script{Script: s}
}

func (e Env) Start(ctx context.Context, src, label string, vars func(dir string) []string, edit func(dir string) error,
	body func(ctx context.Context, dir string, env map[string]string)) (c Copy) {
	dir, err := os.MkdirTemp("", e.Prefix+"-*")
	if err != nil {
		c.Problem = "cannot create the copy: " + err.Error()
		c.Stop = "the copy for " + label + " couldn't be created: " + err.Error()
		return c
	}
	if err := Clone(src, dir); err != nil {
		c.Problem = "cannot copy the working tree: " + err.Error()
		c.Stop = "the copy for " + label + " couldn't be made: " + err.Error()
		if err := RemoveTree(dir); err != nil {
			c.Leftovers = append(c.Leftovers, dir)
		}
		return c
	}
	return e.StartIn(ctx, dir, label, vars, edit, body)
}

func (e Env) StartIn(ctx context.Context, dir, label string, vars func(dir string) []string, edit func(dir string) error,
	body func(ctx context.Context, dir string, env map[string]string)) (c Copy) {
	defer func() {
		if err := RemoveTree(dir); err != nil {
			c.Leftovers = append(c.Leftovers, dir)
		}
	}()
	if edit != nil {
		if err := edit(dir); err != nil {
			c.Problem = err.Error()
			return c
		}
	}
	if e.KeptEnv != "" {
		vars, err := lifecycle.ReadEnvFile(e.KeptEnv)
		if err != nil {
			c.Problem = "PROCTOR_ENV_FILE, as the up script left it: " + err.Error()
			return c
		}
		body(ctx, dir, vars)
		return c
	}
	envDir, err := os.MkdirTemp("", e.Prefix+"-env-*")
	if err != nil {
		c.Problem = "cannot create the folder for PROCTOR_ENV_FILE: " + err.Error()
		c.Stop = "the PROCTOR_ENV_FILE folder for " + label + " couldn't be created: " + err.Error()
		return c
	}
	defer func() {
		if err := os.RemoveAll(envDir); err != nil {
			c.Leftovers = append(c.Leftovers, envDir)
		}
	}()
	envFile := filepath.Join(envDir, "env")
	if err := os.WriteFile(envFile, nil, 0o600); err != nil {
		c.Problem = "cannot create PROCTOR_ENV_FILE: " + err.Error()
		c.Stop = "PROCTOR_ENV_FILE for " + label + " couldn't be created: " + err.Error()
		return c
	}
	if e.InstanceDir != "" {
		if err := emptyFolder(e.InstanceDir); err != nil {
			c.Problem = "cannot empty PROCTOR_INSTANCE_DIR: " + err.Error()
			c.Stop = "PROCTOR_INSTANCE_DIR for " + label + " couldn't be emptied: " + err.Error()
			return c
		}
	}
	group, err := lifecycle.HoldGroup()
	if err != nil {
		c.Problem, c.Stop = err.Error(), err.Error()
		return c
	}
	set := append(vars(dir), lifecycle.EnvFileVar+"="+envFile, lifecycle.CheckoutVar+"="+dir)
	env := lifecycle.ScriptEnv(append(set, e.Env...)...)
	up, down := filepath.Join(dir, filepath.FromSlash(e.Up)), filepath.Join(dir, filepath.FromSlash(e.Down))
	if e.Marker != "" {
		if err := os.WriteFile(e.Marker, []byte(e.Checkout+"\n"), 0o600); err != nil {
			_, _ = group.Stop()
			c.Problem = "cannot mark the instance as started: " + err.Error()
			c.Stop = c.Problem
			return c
		}
	}
	defer func() {
		c.Down = new(e.script(context.WithoutCancel(ctx), group, down, dir, env, e.DownLimit, filepath.Join(e.LogDir, label+".down.log")))
		left, err := group.Stop()
		c.LeftRunning = left
		if err != nil {
			c.LeftRunning = append(c.LeftRunning, err.Error())
		}
		if c.Down.OK() && e.Marker != "" {
			if err := os.Remove(e.Marker); err != nil && !errors.Is(err, fs.ErrNotExist) {
				c.Leftovers = append(c.Leftovers, e.Marker)
			}
		}
		if !c.Up.OK() || !c.Down.OK() {
			c.Hidden = lifecycle.EnvFileSecrets(envFile)
		}
	}()
	c.Up = new(e.script(ctx, group, up, dir, slices.Concat(env, []string{lifecycle.RunDirVar + "=" + e.RunDir}), e.UpLimit, filepath.Join(e.LogDir, label+".up.log")))
	c.Interrupted = ctx.Err() != nil
	if c.Up.OK() {
		vars, err := lifecycle.ReadEnvFile(envFile)
		if err != nil {
			c.Problem = "PROCTOR_ENV_FILE, as the up script left it: " + err.Error()
		} else {
			body(ctx, dir, vars)
		}
	} else {
		c.Problem = "the up script " + c.Up.Problem()
	}
	return c
}

func emptyFolder(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Mkdir(dir, 0o700)
}
