//go:build !unix

package lifecycle

import (
	"context"
	"errors"
	"os"
)

func Supported() error {
	return errors.New("environment scripts need a Unix system, so Proctor can stop a script's whole process group at its timeout")
}

type Group struct{}

func HoldGroup() (*Group, error) { return nil, Supported() }

func (g *Group) Run(ctx context.Context, path, workDir string, args, env []string, limit Limit, out *os.File) Script {
	return RunScript(ctx, path, workDir, args, env, limit, out)
}

func (g *Group) Stop() ([]string, error) { return nil, nil }

func (g *Group) Leave() []string { return nil }

func RunScript(ctx context.Context, path, workDir string, args, env []string, limit Limit, out *os.File) Script {
	return Script{Path: path, ExitCode: -1, Error: Supported().Error()}
}
