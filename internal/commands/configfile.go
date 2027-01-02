package commands

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"

	"proctor/internal/integrity"
)

var worktreeConfig = map[string]string{
	"proctor validate":    "commit",
	"proctor run":         "authoritative",
	"proctor mutate":      "",
	"proctor discover":    "",
	"proctor prove":       "",
	"proctor approve":     "",
	"proctor drivers pin": "",
	"proctor env up":      "",
	"proctor env down":    "",
	"proctor env status":  "",
	"proctor env clean":   "",
}

func configFileRefusal(cmd *cobra.Command, top string) string {
	commitFlag, reads := worktreeConfig[cmd.CommandPath()]
	if !reads || commitFlag != "" && cmd.Flags().Changed(commitFlag) {
		return ""
	}
	f := cmd.Flags().Lookup("config")
	config := f.Value.String()
	atTop := path.Dir(config) == "."
	if integrity.ConfigPathProblem(config) != "" && !atTop {
		return ""
	}
	if top == "" {
		dir := cmd.Flags().Lookup("repo").Value.String()
		if fi, err := os.Stat(dir); cmd.CommandPath() != "proctor validate" || err != nil || !fi.IsDir() {
			return ""
		}
		real, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return fmt.Sprintf("MODE-01: -r %s can't be read: %v", dir, pathCause(err))
		}
		top = real
	}
	fi, err := os.Lstat(filepath.Join(top, filepath.FromSlash(config)))
	missing := errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
	switch {
	case missing && atTop:
		return ""
	case missing && !f.Changed:
		return fmt.Sprintf("MODE-01: there is no %s in this folder or a folder above it, up to the repository's top level; run proctor init to write one, or give the path of proctor.yaml with -c", defaultConfig)
	case missing:
		return fmt.Sprintf("MODE-01: -c %s names no file; give the path of proctor.yaml from the repository's top level, such as %s", config, defaultConfig)
	case err != nil:
		return fmt.Sprintf("MODE-01: -c %s can't be read: %v", config, pathCause(err))
	case fi.IsDir():
		return fmt.Sprintf("MODE-01: -c %s names a folder, not a file; give the path of the proctor.yaml in it from the repository's top level, such as %s", config, path.Join(config, "proctor.yaml"))
	}
	spelled, err := spelledOnDisk(top, config)
	switch {
	case err != nil:
		return "MODE-01: " + configSpellingProblem(config, err)
	case spelled != config:
		return fmt.Sprintf("MODE-01: -c %s is %s on disk; give -c %s, spelled as the file system spells it, since Git and the protected paths tell names apart by letter case", config, spelled, spelled)
	}
	return ""
}
