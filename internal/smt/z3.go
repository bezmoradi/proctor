package smt

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"proctor/internal/lifecycle"
	"proctor/internal/proof"
	"proctor/internal/runlog"
)

const (
	workLimit   = 20_000_000
	quickLimit  = 5_000_000
	briefLimit  = 1_000_000
	memoryLimit = 1024
	outputLimit = 1 << 20
	shownOutput = 200
	lastWords   = 200 * time.Millisecond

	slowQuestion = time.Second
)

var hangLimit = lifecycle.Limit{Time: time.Hour, Processor: 10 * time.Minute}

const (
	notEveryItem = "Z3 found values that could break it, but they may not meet every rule about all items of a list, which Z3 gets only for the items the question names"
	notCounted   = "Z3 found values that could break it, but it isn't told how many items of a list equal a value, so they may be wrong"
	notInWhole   = "Z3 found values that could break it, but it was asked in whole numbers, which can't say what an operator such as ^, | or a shift by a variable gives, so they may be wrong"
)

type Z3 struct {
	Program string
}

type hungError struct{ cause error }

func (e hungError) Error() string { return e.cause.Error() }

func (e hungError) Unwrap() error { return e.cause }

func (z Z3) Find(ctx context.Context, q proof.Question) proof.Answer {
	began := time.Now()
	a, err := z.find(ctx, q)
	logQuestion(ctx, a, err, time.Since(began))
	if err != nil {
		return proof.Answer{Undecided: err.Error(), Work: a.Work, Hung: a.Hung, Scarce: a.Scarce}
	}
	return a
}

func logQuestion(ctx context.Context, a proof.Answer, err error, took time.Duration) {
	log := runlog.From(ctx).With("duration_ms", took.Milliseconds(), "work", a.Work)
	switch {
	case err != nil:
		log.Info("the solver didn't answer", "error", err.Error(), "hung", a.Hung, "short_of_time_or_memory", a.Scarce)
	case took >= slowQuestion:
		log.Info("the solver was slow", "found", a.Found, "undecided", a.Undecided)
	}
}

func (z Z3) find(ctx context.Context, q proof.Question) (proof.Answer, error) {
	s, err := write(ctx, q, true)
	if err != nil {
		return proof.Answer{}, err
	}
	var before proof.Answer
	if s.dropped {
		before, err = z.answer(ctx, q, s)
		if err == nil && !before.Found && before.Undecided == "" {
			return before, nil
		}
		if s, err = write(ctx, q, false); err != nil {
			return proof.Answer{Work: before.Work, Hung: before.Hung, Scarce: before.Scarce}, err
		}
	}
	a, err := z.answer(ctx, q, s)
	a.Work += before.Work
	a.Hung = a.Hung || before.Hung
	a.Scarce = a.Scarce || before.Scarce
	return a, err
}

func (z Z3) answer(ctx context.Context, q proof.Question, s *script) (proof.Answer, error) {
	list, ask, err := s.wants(q)
	if err != nil {
		return proof.Answer{}, err
	}
	var a proof.Answer
	a.Work, err = z.converse(ctx, int64(outputLimit+longestLine*len(list)), func(in io.WriteCloser, out *bufio.Reader) (int64, error) {
		text, found, work, err := talk(in, out, s.question(), ask)
		if err != nil || !found {
			return work, err
		}
		a.Found = true
		a.Case, err = readCase(text, list, q)
		return work, err
	})
	_, a.Hung = errors.AsType[hungError](err)
	if errors.Is(err, errTooMuchWork) || errors.Is(err, errTooMuchMemory) {
		err = fmt.Errorf("%w; %s", err, advice(q))
	}
	a.Scarce = proof.IsScarcity(err)
	if a.Found {
		a.Undecided = s.left()
		a.Found = a.Undecided == ""
	}
	return a, err
}

func (s *script) left() string {
	switch {
	case len(s.open) > 0:
		return notEveryItem
	case s.uncounted:
		return notCounted
	case s.guessed:
		return notInWhole
	}
	return ""
}

func (z Z3) converse(ctx context.Context, most int64, talk func(io.WriteCloser, *bufio.Reader) (int64, error)) (int64, error) {
	limited, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(limited, z.Program, "-in", "-smt2", fmt.Sprintf("-memory:%d", memoryLimit))
	cmd.Env = []string{}
	cmd.WaitDelay = time.Second
	var complaint bounded
	cmd.Stderr = &complaint
	in, err := cmd.StdinPipe()
	if err != nil {
		return 0, proof.MarkScarcity(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return 0, proof.MarkScarcity(err)
	}
	if err := cmd.Start(); err != nil && ctx.Err() != nil {
		return 0, proof.Stopped(ctx)
	} else if err != nil {
		return 0, proof.MarkScarcity(fmt.Errorf("Z3 can't be started: %w", err))
	}
	reached := make(chan error, 1)
	go func() {
		after, err := hangLimit.Reached(limited, cmd.Process.Pid)
		if after != "" {
			err = fmt.Errorf("Z3 hung: it reached neither an answer nor its work limit in %s, so it was stopped", after)
		}
		cancel()
		reached <- err
	}()
	work, talkErr := talk(in, bufio.NewReader(io.LimitReader(out, most)))
	if talkErr != nil && work == 0 {
		defer time.AfterFunc(lastWords, cancel).Stop()
	}
	waitErr := cmd.Wait()
	cancel()
	hung := <-reached
	switch {
	case ctx.Err() != nil:
		return work, proof.Stopped(ctx)
	case hung != nil:
		return proof.HungWork, hungError{hung}
	case complaint.String() == "(error \"out of memory\")\n":
		return workLimit, outOfMemory(ctx)
	}
	switch err = talkErr; {
	case talkErr != nil && complaint.Len() > 0:
		err = fmt.Errorf("%w; it complained: %q", talkErr, complaint.String())
	case talkErr == nil && waitErr != nil:
		err = fmt.Errorf("Z3 failed: %w", waitErr)
	case talkErr == nil && complaint.Len() > 0:
		err = fmt.Errorf("Z3 complained: %q", complaint.String())
	}
	if proof.IsScarcity(proof.MarkScarcity(waitErr)) {
		err = proof.Scarcity{Err: err}
	}
	return work, proof.MarkScarcity(err)
}

func outOfMemory(ctx context.Context) error {
	refused := lifecycle.NeverRefused(memoryLimit << 20)
	if refused == nil {
		return errTooMuchMemory
	}
	runlog.From(ctx).Info("Z3 ran out of memory, and the system may have refused it before Proctor's limit", "why", refused.Error())
	return proof.Scarcity{Err: errTooMuchMemory}
}

func talk(in io.WriteCloser, out *bufio.Reader, text, ask string) (values string, found bool, work int64, err error) {
	if _, err := io.WriteString(in, text); err != nil {
		return "", false, 0, fmt.Errorf("Z3 didn't read the question: %w", err)
	}
	line, err := out.ReadString('\n')
	if err != nil {
		return "", false, 0, fmt.Errorf("Z3 ended without an answer: %q", cut(line))
	}
	question := ""
	switch line {
	case "unsat\n":
	case "sat\n":
		question = ask
	case "unknown\n":
		question = "(get-info :reason-unknown)\n"
	default:
		return "", false, 0, fmt.Errorf("Z3 gave an answer that can't be read: %q", cut(line))
	}
	if _, err := io.WriteString(in, question+askWork); err != nil {
		return "", false, 0, fmt.Errorf("Z3 didn't read the question: %w", err)
	}
	if err := in.Close(); err != nil {
		return "", false, 0, err
	}
	rest, err := io.ReadAll(out)
	if err != nil {
		return "", false, 0, fmt.Errorf("reading Z3's answer: %w", err)
	}
	said, work, err := readWork(string(rest))
	switch {
	case err != nil:
		return "", false, 0, err
	case line == "unknown\n":
		return "", false, work, unknown(said)
	case line == "sat\n":
		return said, true, work, nil
	case said != "":
		return "", false, work, fmt.Errorf("Z3 said more than unsat: %q", cut(said))
	}
	return "", false, work, nil
}

const askWork = "(get-info :rlimit)\n"

var workLine = regexp.MustCompile(`(?:^|\n)\(:rlimit ([0-9]{1,18})\)\n$`)

func readWork(text string) (before string, work int64, err error) {
	at := workLine.FindStringSubmatchIndex(text)
	if at == nil {
		return "", 0, fmt.Errorf("Z3 didn't say how much work it did: %q", cut(text))
	}
	if work, err = strconv.ParseInt(text[at[2]:at[3]], 10, 64); err != nil {
		return "", 0, fmt.Errorf("Z3 didn't say how much work it did: %w", err)
	}
	return text[:strings.LastIndex(text, "(")], work, nil
}

var (
	errTooMuchWork   = errors.New("Z3 found no answer within the work Proctor allows for one question, which is the same on every machine")
	errTooMuchMemory = fmt.Errorf("Z3 needed more than the %d GB of memory Proctor allows it", memoryLimit/1024)
)

func advice(q proof.Question) string {
	all, constants := slices.Clone(q.Conditions), map[string]bool{}
	for _, d := range q.Definitions {
		all = append(all, d.Value)
		constants[d.Variable.Name] = isConstant(d.Value, constants)
	}
	switch {
	case slices.ContainsFunc(all, onUnknowns(constants, proof.OpMul)):
		return "two unknown numbers are multiplied, so let requires keep one of them small"
	case slices.ContainsFunc(all, onUnknowns(constants, proof.OpDiv, proof.OpRem)):
		return "an unknown number is divided by another, so let requires keep one of them small"
	}
	return "split the function, or let requires allow fewer inputs"
}

func onUnknowns(constants map[string]bool, ops ...proof.Op) func(proof.Expr) bool {
	var is func(proof.Expr) bool
	is = func(e proof.Expr) bool {
		known := slices.ContainsFunc(e.Args, func(a proof.Expr) bool { return isConstant(a, constants) })
		return slices.Contains(ops, e.Op) && !known || slices.ContainsFunc(e.Args, is)
	}
	return is
}

func isConstant(e proof.Expr, constants map[string]bool) bool {
	if e.Op == proof.OpVar {
		return constants[e.Name]
	}
	return !slices.ContainsFunc(e.Args, func(a proof.Expr) bool { return !isConstant(a, constants) })
}

func unknown(text string) error {
	switch text {
	case "(:reason-unknown \"canceled\")\n", "(:reason-unknown \"max. resource limit exceeded\")\n":
		return errTooMuchWork
	}
	return fmt.Errorf("Z3 found no answer: %q", cut(text))
}

func cut(s string) string {
	if len(s) > shownOutput {
		return strings.ToValidUTF8(s[:shownOutput], "") + "..."
	}
	return s
}

type bounded struct{ bytes.Buffer }

func (b *bounded) Write(p []byte) (int, error) {
	if room := shownOutput - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
