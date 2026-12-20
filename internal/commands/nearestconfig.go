package commands

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"proctor/internal/gitrepo"
)

func addConfigFlag(f *pflag.FlagSet, p *string, what string) {
	f.StringVarP(p, "config", "c", defaultConfig, "path of proctor.yaml from the repository's top level"+what+"; without it, the nearest proctor/proctor.yaml in -r's folder or a folder above it, up to the top level")
	f.Lookup("config").DefValue = ""
}

func resolveConfig(cmd *cobra.Command, stderr io.Writer) (string, error) {
	repoFlag := cmd.Flags().Lookup("repo")
	if repoFlag == nil {
		return "", nil
	}
	repo, err := gitrepo.Open(repoFlag.Value.String())
	if err != nil {
		return "", nil
	}
	closeRepo(repo, cmd.CommandPath(), stderr)
	top, err := filepath.EvalSymlinks(repo.Dir())
	if err != nil {
		return "", fmt.Errorf("the repository's top level: %w", err)
	}
	config := cmd.Flags().Lookup("config")
	if config == nil || config.Changed || cmd.Flags().Changed("base-dir") || cmd.Flags().Changed("head-dir") {
		return top, nil
	}
	abs, err := filepath.Abs(repoFlag.Value.String())
	if err != nil {
		return "", fmt.Errorf("-r: %w", err)
	}
	start, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("-r: %w", err)
	}
	rel, err := nearestConfig(top, start)
	if err != nil || rel == "" {
		return top, err
	}
	v := config.Value
	if g, recorded := v.(*givenValue); recorded {
		v = g.Value
	}
	if err := v.Set(rel); err != nil {
		return "", fmt.Errorf("-c %s: %w", rel, err)
	}
	return top, nil
}

func nearestConfig(top, start string) (string, error) {
	for d := start; ; d = filepath.Dir(d) {
		rel, err := filepath.Rel(top, d)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", nil
		}
		p := filepath.Join(d, filepath.FromSlash(defaultConfig))
		_, err = os.Lstat(p)
		switch {
		case err == nil:
			return filepath.ToSlash(filepath.Join(rel, filepath.FromSlash(defaultConfig))), nil
		case !errors.Is(err, fs.ErrNotExist):
			return "", fmt.Errorf("looking for the nearest %s: %w; give -c", defaultConfig, err)
		case d == top || filepath.Dir(d) == d:
			return "", nil
		}
	}
}
