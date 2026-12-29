package commands

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"proctor/internal/integrity"
	"proctor/internal/runner"
)

const devVersion = "0.0.0-phase0"

var Version = devVersion

const (
	exitOK        = 0
	exitFailed    = 1
	exitError     = 2
	exitInvalid   = 3
	exitIntegrity = 4
)

const defaultConfig = "proctor/proctor.yaml"

const (
	defaultUpTimeout   = 45 * time.Minute
	defaultDownTimeout = 10 * time.Minute
)

type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

func exitWith(code int) error {
	if code == exitOK {
		return nil
	}
	return exitCode(code)
}

type common struct {
	repo, config string
	json         bool
}

func addCommon(cmd *cobra.Command, c *common) {
	f := cmd.Flags()
	f.StringVarP(&c.repo, "repo", "r", ".", "repository folder")
	addConfigFlag(f, &c.config, "")
	f.BoolVar(&c.json, "json", false, "write machine-readable JSON")
}

func parentHelp(stderr io.Writer) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		cmd.SetOut(stderr)
		_ = cmd.Help()
		return exitCode(exitInvalid)
	}
}

type output struct {
	w   io.Writer
	err error
}

func (o *output) Write(p []byte) (int, error) {
	n, err := o.w.Write(p)
	if err != nil && o.err == nil {
		o.err = err
	}
	return n, err
}

func unwritten(w io.Writer) bool {
	out, ok := w.(*output)
	return ok && out.err != nil
}

func Execute(args []string, stdout, stderr io.Writer) int {
	out := &output{w: stdout}
	code := execute(args, out, stderr)
	if out.err != nil {
		fmt.Fprintf(stderr, "proctor: writing the output: %s\n", safe(out.err.Error()))
		return runner.WorseExit(code, exitError)
	}
	return code
}

func execute(args []string, stdout *output, stderr io.Writer) (code int) {
	if len(args) > 0 && args[0] == runner.WatchArg {
		return runner.Watch(args[1:])
	}
	runner.CoreVersion = Version
	integrity.Running = integrity.Build{Version: Version, Features: featureReleases(), Repo: proctorRepo}
	u := &updateCheck{}
	root := newRootCmd(stdout, stderr, u)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		if err.Error() == "unknown flag: --version" {
			return fmt.Errorf("%w; to print the version, run proctor version", err)
		}
		return flagValueError(err)
	})
	root.SetArgs(args)
	defer func() {
		if v := recover(); v != nil {
			code = panicked(root, args, v, stdout, stderr)
		}
	}()
	cmd, err := root.ExecuteC()
	u.report(stderr)
	var exit exitCode
	switch {
	case err == nil:
		return exitOK
	case errors.As(err, &exit):
		return int(exit)
	case stdout.err != nil && errors.Is(err, stdout.err):
		return exitError
	default:
		path := cmd.CommandPath()
		code := exitInvalid
		if refused, ok := errors.AsType[*startRefusal](err); ok {
			if refused.interrupted {
				code = exitError
			}
			fmt.Fprintf(stderr, "%s: %s\n", path, safe(err.Error()))
		} else {
			fmt.Fprintf(stderr, "%s: %s\nRun '%s --help' for usage.\n", path, safe(err.Error()), path)
		}
		return refusedBeforeStart(cmd, code, err.Error(), "the interrupt came", wantsJSON(cmd, args), stdout, stderr)
	}
}

func newRootCmd(stdout, stderr io.Writer, u *updateCheck) *cobra.Command {
	root := &cobra.Command{
		Use:   "proctor",
		Short: "Verify behavior, not implementation",
		Long: `Proctor checks that an application still does what people agreed it should do,
and refuses to report a pass when the agreement itself was quietly changed.

Exit codes: 0 passed, 1 failed, 2 error, 3 invalid, 4 integrity violation.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE:          parentHelp(stderr),
		PersistentPreRunE: func(cmd *cobra.Command, args []string) (err error) {
			ctx, stop := interruptContext()
			defer stop()
			defer func() {
				if ctx.Err() != nil {
					err = interruptedStart(err)
				}
			}()
			if cmd.Annotations[refusesFlagValuesItself] == "" {
				msg := badFlagValues(cmd)
				if msg == "" {
					msg = blankArg(args)
				}
				if msg != "" {
					return &startRefusal{msg: msg}
				}
			}
			top, err := resolveConfig(ctx, cmd, stderr)
			if err != nil {
				return &startRefusal{msg: err.Error()}
			}
			if msg := configFileRefusal(cmd, top); msg != "" {
				return &startRefusal{msg: msg}
			}
			if cmd.Flags().Lookup("repo") != nil {
				if err := screenTMPDIR(ctx, cmd, top, stderr); err != nil {
					return &startRefusal{msg: err.Error()}
				}
			}
			if ctx.Err() == nil && wantsUpdateCheck(cmd) {
				u.start(cmd, top)
			}
			return nil
		},
	}
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetUsageFunc(writeUsage)
	root.AddCommand(
		newInitCmd(stdout, stderr),
		newValidateCmd(stdout, stderr),
		newDiffCmd(stdout, stderr),
		newRunCmd(stdout, stderr),
		newApproveCmd(os.Stdin, stdout, stderr),
		newMutateCmd(stdout, stderr),
		newMutantsCmd(stdout, stderr),
		newDiscoverCmd(stdout, stderr),
		newProveCmd(stdout, stderr),
		newDriversCmd(stdout, stderr),
		newEnvCmd(stdout, stderr),
		newSimsCmd(stdout, stderr),
		newSkillCmd(stdout, stderr),
		newReportCmd(stdout, stderr),
		newCICmd(stdout, stderr),
		newVersionCmd(stdout, stderr),
	)
	root.SetHelpCommand(newHelpCmd(stdout, stderr))
	checkArgs(root, stderr)
	recordGivenValues(root)
	return root
}

func newHelpCmd(stdout, stderr io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Print the help of proctor or of the command named",
		Args:  cobra.ArbitraryArgs,
		RunE: func(c *cobra.Command, args []string) error {
			cmd, rest, err := c.Root().Find(args)
			if err != nil || len(rest) > 0 {
				next := "; run proctor help for the list of commands"
				if err == nil {
					if s := suggestion(cmd, rest[0], strings.TrimPrefix(cmd.CommandPath()+" ", c.Root().Name()+" ")); s != "" {
						next = "; " + s + " Run proctor help for the list of commands"
					}
				}
				fmt.Fprintf(stderr, "proctor help: no command %q%s\n", strings.Join(args, " "), safe(next))
				return exitCode(exitInvalid)
			}
			cmd.InitDefaultHelpFlag()
			cmd.SetOut(stdout)
			return cmd.Help()
		},
	}
}
