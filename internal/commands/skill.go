package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"proctor/agent-plugin"
)

const skillCommand = "proctor skill install"

type skillOptions struct {
	project, replace bool
}

func (o skillOptions) command() string {
	if o.project {
		return skillCommand + " --project"
	}
	return skillCommand
}

func newSkillCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "skill",
		Short: "Install the skill that teaches coding agents to work with Proctor",
		Args:  noArgs,
		RunE:  parentHelp(stderr),
	}
	var o skillOptions
	install := &cobra.Command{
		Use:   "install",
		Short: "Write this release's skill where coding agents look for skills",
		Long: `Writes the skill of this release, ` + agentplugin.SkillName + `, to ~/.agents/skills, where many
coding agents look for skills, or with --project to .agents/skills at the top level of the
repository the current folder is in. It contacts nothing. Claude Code gets the same skill with
Proctor's plugin instead.

Run it again after each update of Proctor: it replaces the copy an earlier release wrote. When a
file in the skill's folder was edited, removed or added since, it names the files, changes
nothing and exits 3, until --replace. To remove the skill, delete its folder. See
docs/guides/agents.md#the-skill.`,
		Example: `  proctor skill install
  proctor skill install --project`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return exitWith(installSkill(o, stdout, stderr))
		},
	}
	f := install.Flags()
	f.BoolVar(&o.project, "project", false, "write to .agents/skills at the repository's top level, for everyone who works in it, instead of to ~/.agents/skills")
	f.BoolVar(&o.replace, "replace", false, "replace the skill's folder even when files in it were edited, removed or added; what they held is lost")
	cmd.AddCommand(install)
	return cmd
}

func installSkill(o skillOptions, stdout, stderr io.Writer) int {
	refuse := func(code int, msg string) int {
		fmt.Fprintf(stderr, "%s: %s\n", skillCommand, safe(msg))
		return code
	}
	ctx, stop := interruptContext(stdout, stderr)
	defer stop()
	dir, refusal, err := skillDestination(o.project)
	switch {
	case err != nil:
		return refuse(exitError, err.Error())
	case refusal != "":
		return refuse(exitInvalid, refusal)
	}
	fresh, err := builtInSkill(o.command())
	if err != nil {
		return refuse(exitError, err.Error())
	}
	old, err := readSkillFolder(dir)
	switch {
	case err != nil:
		return refuse(exitError, fmt.Sprintf("nothing was changed: %v", err))
	case old.refusal != "":
		return refuse(exitInvalid, old.refusal)
	case len(old.changes) > 0 && !o.replace:
		return refuse(exitInvalid, fmt.Sprintf("%s isn't as Proctor wrote it: %s. Nothing was changed. Keep a copy elsewhere of what you need, then run %s --replace", dir, strings.Join(old.changes, ", "), o.command()))
	case len(old.changes) == 0 && old.holds(fresh):
		fmt.Fprintf(stdout, "Nothing changed: %s already holds the skill of Proctor %s.\n", safe(dir), safe(Version))
		return exitOK
	}
	if err := swapSkillFolder(ctx, dir, fresh, old.exists, stderr); err != nil {
		return refuse(exitError, fmt.Sprintf("the skill wasn't installed: %v", err))
	}
	switch {
	case len(old.changes) > 0:
		fmt.Fprintf(stdout, "Replaced %s, which wasn't as Proctor wrote it (%s), with the skill of Proctor %s.\n", safe(dir), safe(strings.Join(old.changes, ", ")), safe(Version))
	case old.record.Version != "":
		fmt.Fprintf(stdout, "Replaced the skill of Proctor %s in %s with that of Proctor %s.\n", safe(old.record.Version), safe(dir), safe(Version))
	default:
		fmt.Fprintf(stdout, "Wrote the skill of Proctor %s to %s.\n", safe(Version), safe(dir))
	}
	if docsRef() == docsBranch {
		fmt.Fprintf(stdout, "This is a development build, which has no release tag, so the skill's links lead to the docs on Proctor's %s branch, which can differ from this build.\n", docsBranch)
	}
	return exitOK
}

func skillDestination(project bool) (dir, refusal string, err error) {
	var root string
	if project {
		root, err = projectRoot()
		if err != nil {
			return "", "", err
		}
		if root == "" {
			return "", "--project needs a Git repository, and this folder isn't in one; run it in the repository, or without --project to write to ~/.agents/skills", nil
		}
		for _, name := range []string{".agents", filepath.Join(".agents", "skills")} {
			p := filepath.Join(root, name)
			fi, err := os.Lstat(p)
			switch {
			case errors.Is(err, fs.ErrNotExist):
			case err != nil:
				return "", "", err
			case fi.Mode()&fs.ModeSymlink != 0:
				return "", p + " is a symbolic link, which can lead out of the repository, and Proctor doesn't write through it; replace it with a folder", nil
			}
		}
	} else {
		root, err = os.UserHomeDir()
		if err != nil {
			return "", "", fmt.Errorf("your home folder isn't known: %w", err)
		}
		if !filepath.IsAbs(root) {
			return "", "", fmt.Errorf("your home folder, %q, isn't an absolute path", root)
		}
	}
	return filepath.Join(root, ".agents", "skills", agentplugin.SkillName), "", nil
}

func projectRoot() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", err
	}
	inGit, outer := gitRootOf(real)
	if inGit && outer == "" {
		return real, nil
	}
	return outer, nil
}

func swapSkillFolder(ctx context.Context, dir string, files []newFile, exists bool, stderr io.Writer) (err error) {
	skills := filepath.Dir(dir)
	if err := os.MkdirAll(skills, 0o755); err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(skills)
	if err != nil {
		return err
	}
	beside := filepath.Dir(real)
	tmp, err := os.MkdirTemp(beside, ".proctor-skill-")
	if err != nil {
		return fmt.Errorf("%s can't be written: %w", beside, pathCause(err))
	}
	keep := false
	defer func() {
		if !keep {
			sayIfLeft(stderr, skillCommand, tmp, os.RemoveAll(tmp))
		}
	}()
	fresh, previous := filepath.Join(tmp, "new"), filepath.Join(tmp, "old")
	for _, f := range files {
		if ctx.Err() != nil {
			return errors.New(interruptedMsg)
		}
		p := filepath.Join(fresh, filepath.FromSlash(f.path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := createFile(p, f); err != nil {
			return fmt.Errorf("writing %s: %w", filepath.Join(dir, filepath.FromSlash(f.path)), pathCause(err))
		}
	}
	if ctx.Err() != nil {
		return errors.New(interruptedMsg)
	}
	if !exists {
		return moveSkill(fresh, dir, dir)
	}
	if err := moveSkill(dir, previous, dir); err != nil {
		return err
	}
	if err := moveSkill(fresh, dir, dir); err != nil {
		if back := moveSkill(previous, dir, dir); back != nil {
			keep = true
			return fmt.Errorf("%w; the previous one couldn't be put back either (%w) and is in %s", err, back, previous)
		}
		return err
	}
	return nil
}

func moveSkill(from, to, dir string) error {
	err := os.Rename(from, to)
	if le, ok := errors.AsType[*os.LinkError](err); ok {
		return fmt.Errorf("%s can't be written: %w", dir, le.Err)
	}
	return err
}
