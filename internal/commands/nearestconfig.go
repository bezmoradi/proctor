package commands

import (
	"errors"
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

func resolveConfig(cmd *cobra.Command) string {
	repoFlag := cmd.Flags().Lookup("repo")
	if repoFlag == nil {
		return ""
	}
	top, start, ok := repoTop(repoFlag.Value.String())
	if !ok {
		return ""
	}
	config := cmd.Flags().Lookup("config")
	if config == nil || config.Changed || cmd.Flags().Changed("base-dir") || cmd.Flags().Changed("head-dir") {
		return top
	}
	if rel := nearestConfig(top, start); rel != "" {
		v := config.Value
		if g, recorded := v.(*givenValue); recorded {
			v = g.Value
		}
		if err := v.Set(rel); err != nil {
			return top
		}
	}
	return top
}

func repoTop(dir string) (top, start string, ok bool) {
	repo, err := gitrepo.Open(dir)
	if err != nil {
		return "", "", false
	}
	_ = repo.Close()
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", "", false
	}
	if start, err = filepath.EvalSymlinks(abs); err != nil {
		return "", "", false
	}
	if top, err = filepath.EvalSymlinks(repo.Dir()); err != nil {
		return "", "", false
	}
	return top, start, true
}

func nearestConfig(top, start string) string {
	for d := start; ; d = filepath.Dir(d) {
		rel, err := filepath.Rel(top, d)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return ""
		}
		if _, err := os.Lstat(filepath.Join(d, filepath.FromSlash(defaultConfig))); !errors.Is(err, fs.ErrNotExist) {
			return filepath.ToSlash(filepath.Join(rel, filepath.FromSlash(defaultConfig)))
		}
		if d == top || filepath.Dir(d) == d {
			return ""
		}
	}
}
