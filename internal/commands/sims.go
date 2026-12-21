package commands

import (
	"context"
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
		Short: "Get this release's proctor-sim and proctor-spy for containers",
		Args:  noArgs,
		RunE:  parentHelp(stderr),
	}
	var platform string
	download := &cobra.Command{
		Use:   "download --platform linux/ARCH [DIR]",
		Short: "Get this build's Linux proctor-sim and proctor-spy, each checked against the SHA-256 this proctor holds, and print their folder",
		Long: `Gets this build's proctor-sim and proctor-spy for linux/amd64 or linux/arm64, the platform
Docker runs, a Mac's included, for containers to mount, and prints the absolute path of the
folder that holds them. Each program is checked against the SHA-256 this proctor holds, which
its release build, or scripts/build.sh, recorded.

They come from beside proctor when they are there: a Linux release's own on that architecture,
or the proctor-sims-linux-ARCH folder scripts/build.sh cross-builds. Otherwise they come from
this release's archive, which is downloaded and not kept.

Without DIR, it prints that folder beside proctor, or else a folder in this user's cache folder,
proctor/sims/VERSION/linux-ARCH, downloading into it only when a program there is missing or
doesn't match. Every call checks the programs again. With DIR, it writes the programs into DIR,
making the folder (mode 0700) when it doesn't exist, and nothing is written unless every one
matches. Only the path goes to standard output.

A build made without scripts/build.sh holds no checksums and refuses. See
docs/reference/drivers/fakes.md#simulators-in-containers.`,
		Example: `  sims=$(proctor sims download --platform "linux/$(docker version --format '{{.Server.Arch}}')")
  proctor sims download --platform linux/arm64 /tmp/proctor-sims`,
		Args: atMostOneArg("DIR"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if platform == "" {
				fmt.Fprintf(stderr, "proctor sims download: give --platform %s, the platform Docker runs\n", strings.Join(simPlatforms, " or "))
				return exitCode(exitInvalid)
			}
			if !slices.Contains(simPlatforms, platform) {
				fmt.Fprintf(stderr, "proctor sims download: --platform takes %s, the platform Docker runs, not %q\n", strings.Join(simPlatforms, " or "), safe(platform))
				return exitCode(exitInvalid)
			}
			fail := func(err error) error {
				fmt.Fprintf(stderr, "proctor sims download: %s\n", safe(err.Error()))
				return exitCode(exitError)
			}
			if len(args) == 1 {
				if msg := simsDirRefusal(args[0]); msg != "" {
					fmt.Fprintf(stderr, "proctor sims download: %s\n", safe(msg))
					return exitCode(exitInvalid)
				}
			}
			arch, pins, err := simsPins(platform)
			if err != nil {
				return fail(err)
			}
			local, err := localSims(arch, pins)
			if err != nil {
				return fail(err)
			}
			if len(args) == 0 {
				dir := local
				if dir == "" {
					if dir, err = cachedSims(arch, pins, stderr); err != nil {
						return fail(err)
					}
				}
				fmt.Fprintln(stdout, dir)
				return nil
			}
			dir, err := filepath.Abs(args[0])
			if err != nil {
				return fail(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), simsTimeout)
			defer cancel()
			written, err := writeLinuxSims(ctx, dir, arch, pins, local)
			if err != nil {
				return fail(err)
			}
			from := "release " + Version
			if local != "" {
				from = local
			}
			fmt.Fprintf(stderr, "proctor sims download: wrote %s for %s, from %s, each matching its pinned SHA-256\n", strings.Join(written, ", "), platform, safe(from))
			fmt.Fprintln(stdout, dir)
			return nil
		},
	}
	download.Flags().StringVar(&platform, "platform", "", "linux/amd64 or linux/arm64, the platform Docker runs, which docker version --format '{{.Server.Os}}/{{.Server.Arch}}' prints")
	cmd.AddCommand(download)
	return cmd
}
