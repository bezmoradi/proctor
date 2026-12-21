package commands

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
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

type namedCommit struct{ what, commit string }

func nearestDiffers(repo *gitrepo.Repo, repoArg, config string, commits ...namedCommit) string {
	top, err := filepath.EvalSymlinks(repo.Dir())
	if err != nil {
		return "MODE-01: the repository's top level: " + err.Error() + "; give -c"
	}
	abs, err := filepath.Abs(repoArg)
	if err != nil {
		return "MODE-01: -r: " + err.Error() + "; give -c"
	}
	start, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "MODE-01: -r: " + err.Error() + "; give -c"
	}
	rel, err := filepath.Rel(top, start)
	from := filepath.ToSlash(rel)
	if err != nil || from == ".." || strings.HasPrefix(from, "../") {
		from = "."
	}
	for _, c := range commits {
		if c.commit == "" {
			continue
		}
		tree, err := repo.Tree(c.commit)
		if err != nil {
			return fmt.Sprintf("MODE-01: reading %s %s to find its nearest %s: %v; give -c", c.what, c.commit, defaultConfig, err)
		}
		found := defaultConfig
		for d := from; ; d = path.Dir(d) {
			if _, ok := tree[path.Join(d, defaultConfig)]; ok {
				found = path.Join(d, defaultConfig)
				break
			}
			if d == "." {
				break
			}
		}
		if found != config {
			return fmt.Sprintf("MODE-01: without -c, the nearest %s from %s is %s in the working tree but %s in %s %s, so the change would choose the suite that judges it; give -c with the configuration's path from the repository's top level", defaultConfig, from, config, found, c.what, c.commit)
		}
	}
	return ""
}
