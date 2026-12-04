package commands

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/spf13/cobra"

	"proctor/internal/lifecycle"
)

func newKitCmd(stdout, stderr io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:   "kit DIR",
		Short: "Write this build's environment kit, the shell library and emulator recipes, into DIR",
		Long: `Writes the environment kit of this build of Proctor into DIR, making the folder (mode 0700)
when it doesn't exist and replacing the kit's files in it: proctor-env.sh, the POSIX sh library
that environment scripts source, and the Compose recipes aws.compose.yaml, kafka.compose.yaml
and redis.compose.yaml.
It prints DIR as an absolute path, for PROCTOR_KIT_DIR.

proctor run, proctor env and proctor mutate write the same kit themselves and give its folder
to prepare, up and down as PROCTOR_KIT_DIR; use this command for a script that runs outside
Proctor. To keep the environment up between runs, use proctor env up; in a trusted CI job,
proctor run --authoritative --base-environment. See docs/guides/environments.md.`,
		Example: `  export PROCTOR_KIT_DIR="$(proctor kit "$HOME/.cache/proctor-kit")"
  proctor kit /tmp/kit && cat /tmp/kit/proctor-env.sh`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := filepath.Abs(args[0])
			if err == nil {
				err = lifecycle.WriteKit(dir, Version)
			}
			if err != nil {
				fmt.Fprintf(stderr, "proctor kit: %s\n", safe(err.Error()))
				return exitCode(exitError)
			}
			fmt.Fprintln(stdout, dir)
			return nil
		},
	}
}
