package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"proctor/internal/gitrepo"
)

func addConfigFlag(f *pflag.FlagSet, p *string, what string) {
	f.StringVarP(p, "config", "c", defaultConfig, "path of proctor.yaml from the repository's top level"+what+"; without it, the nearest proctor/proctor.yaml in -r's folder or a folder above it, up to the top level")
	f.Lookup("config").DefValue = ""
}

func resolveConfig(ctx context.Context, cmd *cobra.Command, stderr io.Writer) (string, error) {
	repoFlag := cmd.Flags().Lookup("repo")
	if repoFlag == nil {
		return "", nil
	}
	repo, err := gitrepo.Open(ctx, repoFlag.Value.String())
	if err != nil {
		if gitrepo.Stopped(err) {
			return "", err
		}
		return "", nil
	}
	closeRepo(repo, cmd.CommandPath(), stderr)
	top, err := filepath.EvalSymlinks(repo.Dir())
	if err != nil {
		return "", fmt.Errorf("the repository's top level: %w", err)
	}
	config := cmd.Flags().Lookup("config")
	if config == nil || config.Changed || comparesFolders(cmd) {
		return top, nil
	}
	start, err := realFolder(repoFlag.Value.String())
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

func comparesFolders(cmd *cobra.Command) bool {
	return cmd.Flags().Changed("base-dir") || cmd.Flags().Changed("head-dir")
}

func nearestConfig(top, start string) (string, error) {
	from, inside, err := relOnDisk(top, start)
	if err != nil || !inside {
		return "", err
	}
	for d := from; ; d = path.Dir(d) {
		rel := path.Join(d, defaultConfig)
		_, err := os.Lstat(filepath.Join(top, filepath.FromSlash(rel)))
		switch {
		case err == nil:
			found, err := spelledOnDisk(top, rel)
			if err != nil {
				return "", fmt.Errorf("looking for the nearest %s: %w; give -c", defaultConfig, err)
			}
			return found, nil
		case !errors.Is(err, fs.ErrNotExist):
			return "", fmt.Errorf("looking for the nearest %s: %w; give -c", defaultConfig, err)
		case d == ".":
			return "", nil
		}
	}
}

func relOnDisk(top, dir string) (string, bool, error) {
	tfi, err := os.Stat(top)
	if err != nil {
		return "", false, fmt.Errorf("the repository's top level: %w", err)
	}
	parts, inside := below(dir, tfi)
	if !inside {
		return "", false, nil
	}
	rel, err := spelledOnDisk(top, path.Join(append([]string{"."}, parts...)...))
	if err != nil {
		return "", false, fmt.Errorf("the path from the repository's top level: %w", err)
	}
	return rel, true, nil
}

type namedCommit struct{ what, commit string }

func nearestDiffers(repo *gitrepo.Repo, repoArg, config string, commits ...namedCommit) string {
	top, err := filepath.EvalSymlinks(repo.Dir())
	if err != nil {
		return "MODE-01: the repository's top level: " + err.Error() + "; give -c"
	}
	start, err := realFolder(repoArg)
	if err != nil {
		return "MODE-01: -r: " + err.Error() + "; give -c"
	}
	from, inside, err := relOnDisk(top, start)
	if err != nil {
		return "MODE-01: -r: " + err.Error() + "; give -c"
	}
	if !inside {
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
