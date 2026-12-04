package commands

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

func newSimsCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sims",
		Short: "Get this release's simulators and proctor-spy for containers",
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SetOut(stderr)
			_ = cmd.Help()
			return exitCode(exitInvalid)
		},
	}
	var platform string
	download := &cobra.Command{
		Use:   "download --platform linux/ARCH DIR",
		Short: "Download this release's Linux simulators and proctor-spy into DIR, each checked against the SHA-256 this proctor holds",
		Long: `Downloads the release archive of this build of Proctor for linux/amd64 or linux/arm64, the
platform Docker runs, a Mac's included, and writes the simulators and proctor-spy from it into
DIR, making the folder (mode 0700) when it doesn't exist, for containers to mount. Each program
is checked against the SHA-256 this proctor holds, which its release build recorded; nothing is
written unless every one matches, and the archive itself isn't kept. It prints DIR as an
absolute path.

A development build holds no such checksums and refuses; cross-build the programs with Go
instead. See docs/reference/drivers/fakes.md#simulators-in-containers.`,
		Example: `  proctor sims download --platform "linux/$(docker version --format '{{.Server.Arch}}')" .proctor-sims`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if platform == "" {
				fmt.Fprintf(stderr, "proctor sims download: give --platform %s, the platform Docker runs\n", strings.Join(simPlatforms, " or "))
				return exitCode(exitInvalid)
			}
			if !slices.Contains(simPlatforms, platform) {
				fmt.Fprintf(stderr, "proctor sims download: --platform takes %s, the platform Docker runs, not %q\n", strings.Join(simPlatforms, " or "), safe(platform))
				return exitCode(exitInvalid)
			}
			dir, err := filepath.Abs(args[0])
			var written []string
			if err == nil {
				written, err = writeLinuxSims(dir, platform)
			}
			if err != nil {
				fmt.Fprintf(stderr, "proctor sims download: %s\n", safe(err.Error()))
				return exitCode(exitError)
			}
			fmt.Fprintf(stderr, "proctor sims download: wrote %s for %s, from release %s, each matching its pinned SHA-256\n", strings.Join(written, ", "), platform, Version)
			fmt.Fprintln(stdout, dir)
			return nil
		},
	}
	download.Flags().StringVar(&platform, "platform", "", "linux/amd64 or linux/arm64, the platform Docker runs, which docker version --format '{{.Server.Os}}/{{.Server.Arch}}' prints")
	cmd.AddCommand(download)
	return cmd
}
