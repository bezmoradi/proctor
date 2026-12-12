package commands

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"proctor/internal/runner"
)

func newVersionCmd(stdout, stderr io.Writer) *cobra.Command {
	var listFeatures, asJSON bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print Proctor's version, and with --features the features this build has and the release that brought each",
		Example: `  proctor version
  proctor version --features
  proctor version --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case asJSON:
				return exitWith(writeJSON(stdout, stderr, "proctor version", struct {
					Version  string            `json:"version"`
					Protocol int               `json:"protocol"`
					Features map[string]string `json:"features"`
				}{Version, runner.ProtocolVersion, featureReleases()}, exitOK))
			case listFeatures:
				for _, f := range sortedFeatures() {
					fmt.Fprintln(stdout, f.name, f.release)
				}
			default:
				fmt.Fprintln(stdout, Version)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&listFeatures, "features", false, "print the features this build has, sorted, one per line: the name, a space and the release that brought it")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print {\"version\": ..., \"protocol\": <the driver protocol version>, \"features\": {<name>: <release>, ...}}")
	return cmd
}
