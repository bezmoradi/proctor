package commands

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/gitrepo"
	"proctor/internal/golang"
	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/proof"
	"proctor/internal/runner"
	"proctor/internal/smt"
)

const proveCommand = "proctor prove"

type proveOptions struct {
	repo, config string
}

func newProveCmd(stdout, stderr io.Writer) *cobra.Command {
	var o proveOptions
	cmd := &cobra.Command{
		Use:   "prove",
		Short: "Prove rules about Go functions for every input, or show an input that breaks one",
		Long: `Reads the proof files the manifest lists under proofs. For each proof it translates the Go
function into formulas and lets the solver Z3 look for an input that meets requires and breaks a
rule of ensures or makes the function panic. PROVEN means there is none, BROKEN shows one, and
UNKNOWN says why it can't tell.

It needs the go command: it builds each package and runs the compiled function on this machine,
with the package's init functions, to compare it with the formulas before it says PROVEN or
BROKEN. A difference is UNKNOWN.

Exit codes: 0 every proof PROVEN; otherwise 3 with an INVALID one, else 1 with a BROKEN one,
else 2 with an UNKNOWN one.

It runs the Z3 program proctor-z3 beside proctor, else the one in this user's cache folder,
which it downloads when it isn't there; either must match the SHA-256 this proctor holds.
See docs/reference/proofs.md.`,
		Example: "  proctor prove",
		Args:    noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := interruptContext()
			defer stop()
			return exitWith(prove(ctx, o, stdout, stderr))
		},
	}
	f := cmd.Flags()
	f.StringVarP(&o.repo, "repo", "r", ".", "repository folder")
	addConfigFlag(f, &o.config, "")
	return cmd
}

func prove(ctx context.Context, o proveOptions, stdout, stderr io.Writer) int {
	refuse := func(code int, msg string) int {
		return refuseCommand(stdout, stderr, proveCommand, false, code, msg)
	}
	repo, err := gitrepo.Open(o.repo)
	if err != nil {
		return refuse(exitInvalid, openRefusal(err))
	}
	defer closeRepo(repo, proveCommand, stderr)
	rep := integrity.Load(integrity.WorkTreeSource{Root: repo.Dir()}, o.config)
	rep.CheckWorkTree(repo)
	if code := rep.ExitCode(); code != exitOK {
		return write(stdout, stderr, false, "PROVE", rep, &driverCheck{}, code, resultName(code))
	}
	if len(rep.Proofs) == 0 {
		return refuse(exitInvalid, fmt.Sprintf("PRF-01: the manifest %s/%s lists no proofs, so there is nothing to prove; write a file such as %s/proofs/billing.yaml and list it, as proofs: [{ id: billing, path: proofs/billing.yaml }]", rep.ProtectedRoot, rep.Config.Manifest, rep.ProtectedRoot))
	}
	z3, err := findZ3(ctx, proveCommand, stderr)
	if err != nil {
		return refuse(exitError, err.Error())
	}
	reader, err := golang.NewReader(repo.Dir())
	if err != nil {
		return refuse(exitError, err.Error())
	}
	code := proveAll(ctx, rep.Proofs, proof.NewEngine(reader, smt.Z3{Program: z3}, reader), stdout)
	if err := reader.Close(); err != nil {
		fmt.Fprintf(stderr, "%s: removing the temporary files: %s\n", proveCommand, safe(err.Error()))
		return runner.WorseExit(code, exitError)
	}
	return code
}

func proveAll(ctx context.Context, proofs []model.Proof, engine *proof.Engine, stdout io.Writer) int {
	code, counts := exitOK, map[proof.Result]int{}
	for _, p := range proofs {
		v := engine.Prove(ctx, proof.Claim{Function: p.Function, Requires: p.Requires, Ensures: p.Ensures})
		writeVerdict(stdout, p, v)
		counts[v.Result]++
		code = runner.WorseExit(code, proofExit(v.Result))
	}
	var parts []string
	for _, r := range []proof.Result{proof.Proven, proof.Broken, proof.Unknown, proof.Invalid} {
		if counts[r] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[r], strings.ToLower(string(r))))
		}
	}
	fmt.Fprintf(stdout, "\n%s: %s\nint and uint count as 64 bits wide.\nRESULT: %s (exit %d, %s)\n",
		plural.Count(len(proofs), "proof"), strings.Join(parts, ", "), strings.ToUpper(resultName(code)), code, localMode)
	return code
}

func proofExit(r proof.Result) int {
	switch r {
	case proof.Proven:
		return exitOK
	case proof.Broken:
		return exitFailed
	case proof.Invalid:
		return exitInvalid
	}
	return exitError
}

func writeVerdict(w io.Writer, p model.Proof, v proof.Verdict) {
	fmt.Fprintf(w, "%-8s %s  %s\n", v.Result, p.ID, safe(p.Name))
	switch v.Result {
	case proof.Proven:
		fmt.Fprintf(w, "  compared: the formula and the compiled function agree in %s\n", plural.Count(v.Cases, "case"))
	case proof.Broken:
		fmt.Fprintf(w, "  breaks: %s\n", safe(v.Breaks))
		if len(v.With) > 0 {
			fmt.Fprintf(w, "  with: %s\n", safe(strings.Join(v.With, ", ")))
		}
		if v.Gives != "" {
			fmt.Fprintf(w, "  gives: %s\n", safe(v.Gives))
		}
	case proof.Unknown:
		fmt.Fprintf(w, "  why: %s\n", safe(v.Why))
	case proof.Invalid:
		fmt.Fprintf(w, "  %s\n", safe(v.Why))
	}
}
