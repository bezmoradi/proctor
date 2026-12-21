package commands

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"github.com/spf13/cobra"

	"proctor/internal/integrity"
)

const configRule = "MODE-01"

var worktreeConfig = map[string]string{
	"proctor validate":    "commit",
	"proctor run":         "authoritative",
	"proctor mutate":      "",
	"proctor discover":    "",
	"proctor approve":     "",
	"proctor drivers pin": "",
	"proctor env up":      "",
	"proctor env down":    "",
	"proctor env status":  "",
}

func configFileRefusal(cmd *cobra.Command, top string) (string, error) {
	commitFlag, reads := worktreeConfig[cmd.CommandPath()]
	if !reads || commitFlag != "" && cmd.Flags().Changed(commitFlag) {
		return "", nil
	}
	f := cmd.Flags().Lookup("config")
	config := f.Value.String()
	atTop := path.Dir(config) == "."
	if integrity.ConfigPathProblem(config) != "" && !atTop {
		return "", nil
	}
	if top == "" {
		dir := cmd.Flags().Lookup("repo").Value.String()
		if fi, err := os.Stat(dir); cmd.CommandPath() != "proctor validate" || err != nil || !fi.IsDir() {
			return "", nil
		}
		top = dir
	}
	fi, err := os.Lstat(filepath.Join(top, filepath.FromSlash(config)))
	switch {
	case errors.Is(err, fs.ErrNotExist) && atTop:
		return "", nil
	case errors.Is(err, fs.ErrNotExist) && !f.Changed:
		return fmt.Sprintf("there is no %s in this folder or a folder above it, up to the repository's top level; run proctor init to write one, or give the path of proctor.yaml with -c (%s)", defaultConfig, configRule), nil
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Sprintf("-c %s names no file; give the path of proctor.yaml from the repository's top level, such as %s (%s)", config, defaultConfig, configRule), nil
	case err != nil:
		return "", fmt.Errorf("-c %s: %w", config, err)
	case fi.IsDir():
		return fmt.Sprintf("-c %s names a folder, not a file; give the path of the proctor.yaml in it from the repository's top level, such as %s (%s)", config, path.Join(config, "proctor.yaml"), configRule), nil
	}
	return "", nil
}
