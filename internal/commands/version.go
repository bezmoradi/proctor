package commands

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"proctor/internal/integrity"
	"proctor/internal/runner"
)

func newVersionCmd(stdout, stderr io.Writer) *cobra.Command {
	var listFeatures, asJSON bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print Proctor's version, or with --features the features this build has",
		Long: `Prints Proctor's version, and with --features the features this build has and the release that
brought each. A build made between releases says on stderr which series requires.proctor may
name.`,
		Example: `  proctor version
  proctor version --features
  proctor version --json`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case asJSON && listFeatures:
				return exitWith(refuseCommand(stdout, stderr, "proctor version", true, exitInvalid, "--features and --json are two output forms; --json already lists the features"))
			case asJSON:
				return exitWith(writeJSON(stdout, stderr, "proctor version", struct {
					Result   string            `json:"result"`
					ExitCode int               `json:"exit_code"`
					Version  string            `json:"version"`
					Protocol int               `json:"protocol"`
					Features map[string]string `json:"features"`
				}{resultName(exitOK), exitOK, Version, runner.ProtocolVersion, featureReleases()}, exitOK))
			case listFeatures:
				for _, f := range sortedFeatures() {
					fmt.Fprintln(stdout, f.name, f.release)
				}
			default:
				fmt.Fprintln(stdout, Version)
				if b := integrity.SeriesOf(Version); b.Development {
					fmt.Fprintf(stderr, "proctor version: a development build made after %s: it runs projects whose requires.proctor names %q or %q, and only %q lets one use what was added since\n", b.At, b.From, b.From.Next(), b.From.Next())
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&listFeatures, "features", false, "print the features this build has, sorted, one per line: the name, a space and the release that brought it")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print the version, the driver protocol version and the features as one JSON object; not with --features")
	return cmd
}
