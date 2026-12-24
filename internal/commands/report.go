package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/spf13/cobra"

	"proctor/internal/runner"
)

const maxReportBytes = 1 << 30

type reportOptions struct {
	json bool
}

func newReportCmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "report",
		Short: "Read a saved JSON report: one scenario's steps, or whether a pipeline accepts it",
		Args:  noArgs,
		RunE:  parentHelp(stderr),
	}
	cmd.AddCommand(newReportShowCmd(stdout, stderr), newReportVerdictCmd(stdout, stderr))
	return cmd
}

func newReportShowCmd(stdout, stderr io.Writer) *cobra.Command {
	var o reportOptions
	cmd := &cobra.Command{
		Use:   "show ID... REPORT",
		Short: "Print named scenarios, tables or table cases from a saved JSON report",
		Long: `Prints each named scenario, table or table case from the JSON report proctor run wrote with
--report or --json, with its steps, expected and actual values, as a run's terminal output does.`,
		Example: `  proctor report show USR-001 /tmp/report.json
  proctor report show u5_fail U5-TABLE /tmp/report.json`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return exitWith(reportShow(o, args, stdout, stderr))
		},
	}
	cmd.Flags().BoolVar(&o.json, "json", false, "write machine-readable JSON")
	return cmd
}

func openReport(path string) (*os.File, error) {
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s doesn't exist", path)
	}
	if err == nil && !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s isn't a regular file", path)
	}
	var f *os.File
	if err == nil {
		f, err = os.Open(path)
	}
	if err != nil {
		return nil, fmt.Errorf("%s can't be read: %w", path, err)
	}
	return f, nil
}

func readReport(path string) (*runner.Outcome, error) {
	f, err := openReport(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxReportBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxReportBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, maxReportBytes)
	}
	var doc struct {
		runner.Outcome
		Scenarios *[]runner.ScenarioResult `json:"scenarios"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%s isn't a Proctor report: %s", path, jsonProblem(err))
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s isn't a Proctor report: it holds more than one JSON value", path)
	}
	if doc.Scenarios == nil {
		return nil, fmt.Errorf("%s isn't a Proctor run report: it has no scenarios", path)
	}
	out := doc.Outcome
	out.Scenarios = *doc.Scenarios
	return &out, nil
}

func reportShow(o reportOptions, args []string, stdout, stderr io.Writer) int {
	refuse := func(msg string) int {
		return refuseCommand(stdout, stderr, "proctor report show", o.json, exitInvalid, msg)
	}
	if len(args) < 2 {
		return refuse("give the scenario, table or table case ids, then the JSON report proctor run wrote: proctor report show ID... REPORT")
	}
	ids, path := args[:len(args)-1], args[len(args)-1]
	out, err := readReport(path)
	if err != nil {
		return refuse(err.Error())
	}
	var picked []runner.ScenarioResult
	tables := []runner.TableResult{}
	for _, id := range ids {
		found := false
		for _, t := range out.Tables {
			if t.ID == id {
				tables = append(tables, t)
			}
		}
		for _, sc := range out.Scenarios {
			if sc.ID == id || sc.Table == id || sc.Table != "" && sc.Table+"/"+sc.ID == id {
				picked = append(picked, sc)
				found = true
			}
		}
		if !found {
			return refuse(fmt.Sprintf("%s has no scenario, table or table case %q; report show takes scenario, table and table case ids, not specification ids", path, id))
		}
	}
	if o.json {
		return writeJSON(stdout, stderr, "proctor report show", map[string]any{"result": resultName(exitOK), "exit_code": exitOK, "report": path, "scenarios": picked, "tables": tables}, exitOK)
	}
	for i, sc := range picked {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		writeScenarioDetail(stdout, sc)
	}
	for _, t := range tables {
		if t.AppLogs == nil && t.ApprovedLog == nil {
			continue
		}
		line := fmt.Sprintf("\n%-8s table %s  %s  (%s)", t.Result, safe(t.ID), safe(t.Name), safe(t.Spec))
		if t.Reason != "" {
			line += "  (" + safe(t.Reason) + ")"
		}
		fmt.Fprintln(stdout, line)
		writeApprovedResult(stdout, t.ApprovedLog, "approved log")
		writeAppLogs(stdout, t.AppLogs)
	}
	return exitOK
}

func writeScenarioDetail(w io.Writer, sc runner.ScenarioResult) {
	id := safe(sc.ID)
	if sc.Table != "" {
		id = "table " + safe(sc.Table) + " case " + id
	}
	line := fmt.Sprintf("%-8s %s  %s  (%s)", sc.Result, id, safe(sc.Name), safe(sc.Spec))
	if sc.Reason != "" {
		line += "  (" + safe(sc.Reason) + causeText(sc.Cause) + ")"
	}
	fmt.Fprintln(w, line+cleanupNote(sc)+dirtyNote(sc))
	if sc.Message != "" {
		fmt.Fprintf(w, "           %s\n", safe(sc.Message))
	}
	writeSteps(w, sc)
	writeTranscript(w, sc)
	writeApprovedResult(w, sc.ApprovedLog, "approved log")
	writeHandles(w, sc)
	writeAppLogs(w, sc.AppLogs)
}
