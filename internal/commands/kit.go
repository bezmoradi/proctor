package commands

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"proctor/internal/lifecycle"
)

func newKitCmd(stdout, stderr io.Writer) *cobra.Command {
	var sims string
	cmd := &cobra.Command{
		Use:   "kit [--sims linux/ARCH] DIR",
		Short: "Write this build's environment kit, the shell library and emulator recipes, into DIR",
		Long: `Writes the environment kit of this build of Proctor into DIR, making the folder (mode 0700)
when it doesn't exist and replacing the kit's files in it: proctor-env.sh, the POSIX sh library
that environment scripts source, and the Compose recipes aws.compose.yaml, kafka.compose.yaml
and redis.compose.yaml.
It prints DIR as an absolute path, for PROCTOR_KIT_DIR.

proctor run, proctor env and proctor mutate write the same kit themselves and give its folder
to prepare, up and down as PROCTOR_KIT_DIR; use this command for a script that runs outside
Proctor. To keep the environment up between runs, use proctor env up; in a trusted CI job,
proctor run --authoritative --base-environment. See docs/guides/environments.md.

With --sims linux/amd64 or linux/arm64, a release build also downloads its own release's
archive for that platform and writes the simulators and proctor-spy from it into DIR, for
containers on Docker, a Mac's included, each checked against the SHA-256 this proctor holds;
nothing is written unless every one matches. A development build holds no such checksums and
refuses; cross-build the programs with Go instead. See
docs/reference/drivers/fakes.md#simulators-in-containers.`,
		Example: `  export PROCTOR_KIT_DIR="$(proctor kit "$HOME/.cache/proctor-kit")"
  proctor kit /tmp/kit && cat /tmp/kit/proctor-env.sh
  proctor kit --sims "linux/$(docker version --format '{{.Server.Arch}}')" .proctor-sims`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("sims") && !slices.Contains(simPlatforms, sims) {
				fmt.Fprintf(stderr, "proctor kit: --sims takes %s, the platform Docker runs, not %q\n", strings.Join(simPlatforms, " or "), safe(sims))
				return exitCode(exitInvalid)
			}
			dir, err := filepath.Abs(args[0])
			if err == nil {
				err = lifecycle.WriteKit(dir, Version)
			}
			if err == nil && sims != "" {
				var written []string
				if written, err = writeLinuxSims(dir, sims); err == nil {
					fmt.Fprintf(stderr, "proctor kit: wrote %s for %s, from release %s, each matching its pinned SHA-256\n", strings.Join(written, ", "), sims, Version)
				}
			}
			if err != nil {
				fmt.Fprintf(stderr, "proctor kit: %s\n", safe(err.Error()))
				return exitCode(exitError)
			}
			fmt.Fprintln(stdout, dir)
			return nil
		},
	}
	cmd.Flags().StringVar(&sims, "sims", "", "also write this release's simulators and proctor-spy for linux/amd64 or linux/arm64, checked against the SHA-256 this proctor holds")
	return cmd
}
