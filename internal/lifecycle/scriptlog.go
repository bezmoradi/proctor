package lifecycle

import (
	"context"
	"io"
	"os"
	"os/exec"
	"strings"

	"proctor/internal/runlog"
)

func logScript(ctx context.Context, s Script, env []string, outputPath string) {
	log := runlog.From(ctx).With("script", s.Path, "duration_ms", s.DurationMS)
	if s.OK() {
		log.Info("script ended")
		return
	}
	for _, set := range env {
		if name, value, _ := strings.Cut(set, "="); name == EnvFileVar {
			runlog.Hide(ctx, EnvFileSecrets(value))
		}
	}
	log = log.With("exit_code", s.ExitCode, "problem", s.Problem())
	output, err := lastOf(outputPath, runlog.MaxOutput)
	if err != nil {
		log.Warn("script failed, and its output can't be read", "error", err.Error())
		return
	}
	log.Warn("script failed", "output", output)
}

func logCommand(ctx context.Context, cmd *exec.Cmd, s Script) {
	log := runlog.From(ctx).With("command", runlog.Cut(strings.Join(cmd.Args, " "), runlog.MaxNote), "duration_ms", s.DurationMS)
	if s.OK() {
		log.Info("command ended")
		return
	}
	log.Warn("command failed", "exit_code", s.ExitCode, "problem", s.Problem())
}

func lastOf(path string, limit int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	from := max(fi.Size()-limit, 0)
	text, err := io.ReadAll(io.NewSectionReader(f, from, limit))
	if err != nil {
		return "", err
	}
	if from == 0 {
		return string(text), nil
	}
	return runlog.CutStart(string(text), fi.Size()), nil
}
