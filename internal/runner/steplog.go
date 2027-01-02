package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"proctor/internal/model"
	"proctor/internal/runlog"
)

func logLevel(res Result) slog.Level {
	if res == Pass {
		return slog.LevelInfo
	}
	return slog.LevelWarn
}

func logScenario(ctx context.Context, res ScenarioResult) {
	log := runlog.From(ctx).With("result", res.Result, "duration_ms", res.DurationMS)
	if res.Result == Pass {
		log.Info("scenario ended")
		return
	}
	log.Log(ctx, logLevel(res.Result), "scenario ended", "reason", res.Reason, "message", res.Message, "cause", res.Cause, "first_failure", res.FirstFailure, "cleanup_failure", res.CleanupFailure)
}

func (r *Runner) logStep(ctx context.Context, st model.Step, sr StepResult) {
	log := runlog.From(ctx)
	level := logLevel(sr.Result)
	if !log.Enabled(ctx, level) {
		return
	}
	log = log.With("step", sr.ID, "phase", sr.Phase, "do", st.Do, "result", sr.Result, "duration_ms", sr.DurationMS)
	if sr.Samples > 0 {
		log = log.With("samples", sr.Samples, "samples_skipped", sr.SamplesSkipped)
	}
	if sr.WaitedMS > 0 {
		log = log.With("waited_ms", sr.WaitedMS)
	}
	if len(sr.Repetitions) > 0 {
		log = log.With("repetitions", len(sr.Repetitions))
	}
	if sr.Result == Pass {
		log.Info("step ended")
		return
	}
	s := r.scrub.with(sr.local)
	log.Log(ctx, level, "step ended", "reason", sr.Reason, "cause", sr.Cause, "message", s.clean(sr.Message))
}

func (r *Runner) logAnswer(ctx context.Context, sr StepResult, args, fact any, op protocol.Operation) {
	log := runlog.From(ctx)
	level := logLevel(sr.Result)
	if !log.Enabled(ctx, level) {
		return
	}
	s := r.scrub.with(sr.local)
	shown := r.redactTranscript(r.redactValue("$", fact, op.Redact))
	s.trimCuts(shown, factShape(op.FactSchema))
	sent := s.walk(r.redactTranscript(r.redactValue("$", args, nil)))
	if sr.Result != Pass {
		log = log.With("claims", failedClaims(s, sr.Assertions))
	}
	log.Log(ctx, level, "step answer", "step", sr.ID, "phase", sr.Phase, "sent", limited(sent), "answer", limited(s.walk(shown)))
}

type failedClaim struct {
	Kind     string `json:"kind"`
	Target   string `json:"target,omitempty"`
	Result   Result `json:"result"`
	Expected any    `json:"expected,omitempty"`
	Actual   any    `json:"actual,omitempty"`
	Message  string `json:"message,omitempty"`
}

func failedClaims(s *scrubber, as []Assertion) any {
	claims := []failedClaim{}
	for _, a := range as {
		if a.Result != Pass {
			claims = append(claims, failedClaim{Kind: a.Kind, Target: s.clean(a.Target), Result: a.Result, Expected: s.walk(a.Expected), Actual: s.walk(a.Actual), Message: s.clean(a.Message)})
		}
	}
	return limited(claims)
}

func limited(v any) any {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "can't be written as JSON: " + err.Error()
	}
	if b.Len() <= runlog.MaxOutput {
		return json.RawMessage(b.Bytes())
	}
	return runlog.Cut(strings.TrimSuffix(b.String(), "\n"), runlog.MaxOutput)
}
