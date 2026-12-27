package smt

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"

	"proctor/internal/proof"
)

const (
	workLimit   = 20_000_000
	quickLimit  = 5_000_000
	hangLimit   = 2 * time.Minute
	memoryLimit = 1024
	outputLimit = 1 << 20
	shownOutput = 200
)

const (
	notEveryItem = "Z3 found values that could break it, but they may not meet every rule about all items of a list, which Z3 gets only for the items the question names"
	notCounted   = "Z3 found values that could break it, but it isn't told how many items of a list equal a value, so they may be wrong"
	notInWhole   = "Z3 found values that could break it, but it was asked in whole numbers, which can't say what an operator such as ^, | or a shift by a variable gives, so they may be wrong"
)

type Z3 struct {
	Program string
}

func (z Z3) Find(ctx context.Context, q proof.Question) proof.Answer {
	a, err := z.find(ctx, q)
	if err != nil {
		return proof.Answer{Undecided: err.Error(), Hung: a.Hung}
	}
	return a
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
			return proof.Answer{Hung: before.Hung}, err
		}
	}
	a, err := z.answer(ctx, q, s)
	a.Hung = a.Hung || before.Hung
	return a, err
}

func (z Z3) answer(ctx context.Context, q proof.Question, s *script) (proof.Answer, error) {
	list, ask, err := s.wants(q)
	if err != nil {
		return proof.Answer{}, err
	}
	var a proof.Answer
	err = z.converse(ctx, int64(outputLimit+longestLine*len(list)), func(in io.WriteCloser, out *bufio.Reader) error {
		text, found, err := talk(in, out, s.question(), ask)
		if err != nil || !found {
			return err
		}
		a.Found = true
		a.Case, err = readCase(text, list, q)
		return err
	})
	a.Hung = errors.Is(err, errHung)
	if errors.Is(err, errTooMuchWork) || errors.Is(err, errTooMuchMemory) {
		err = fmt.Errorf("%w; %s", err, advice(q))
	}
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

func (z Z3) converse(ctx context.Context, most int64, talk func(io.WriteCloser, *bufio.Reader) error) error {
	limited, cancel := context.WithTimeout(ctx, hangLimit)
	defer cancel()
	cmd := exec.CommandContext(limited, z.Program, "-in", "-smt2", fmt.Sprintf("-memory:%d", memoryLimit))
	cmd.Env = []string{}
	cmd.WaitDelay = time.Second
	var complaint bounded
	cmd.Stderr = &complaint
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil && ctx.Err() != nil {
		return proof.Stopped(ctx)
	} else if err != nil {
		return fmt.Errorf("Z3 can't be started: %w", err)
	}
	talkErr := talk(in, bufio.NewReader(io.LimitReader(out, most)))
	if talkErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	switch {
	case ctx.Err() != nil:
		return proof.Stopped(ctx)
	case errors.Is(limited.Err(), context.DeadlineExceeded):
		return errHung
	case complaint.String() == "(error \"out of memory\")\n":
		return errTooMuchMemory
	case talkErr != nil && complaint.Len() > 0:
		return fmt.Errorf("%w; it complained: %q", talkErr, complaint.String())
	case talkErr != nil:
		return talkErr
	case waitErr != nil:
		return fmt.Errorf("Z3 failed: %w", waitErr)
	case complaint.Len() > 0:
		return fmt.Errorf("Z3 complained: %q", complaint.String())
	}
	return nil
}

func talk(in io.WriteCloser, out *bufio.Reader, text, ask string) (values string, found bool, err error) {
	if _, err := io.WriteString(in, text); err != nil {
		return "", false, fmt.Errorf("Z3 didn't read the question: %w", err)
	}
	line, err := out.ReadString('\n')
	if err != nil {
		return "", false, fmt.Errorf("Z3 ended without an answer: %q", cut(line))
	}
	question := ""
	switch line {
	case "unsat\n":
	case "sat\n":
		question = ask
	case "unknown\n":
		question = "(get-info :reason-unknown)\n"
	default:
		return "", false, fmt.Errorf("Z3 gave an answer that can't be read: %q", cut(line))
	}
	if _, err := io.WriteString(in, question); err != nil {
		return "", false, fmt.Errorf("Z3 didn't read the question: %w", err)
	}
	if err := in.Close(); err != nil {
		return "", false, err
	}
	rest, err := io.ReadAll(out)
	if err != nil {
		return "", false, fmt.Errorf("reading Z3's answer: %w", err)
	}
	switch text := string(rest); {
	case line == "unknown\n":
		return "", false, unknown(text)
	case line == "sat\n":
		return text, true, nil
	case text != "":
		return "", false, fmt.Errorf("Z3 said more than unsat: %q", cut(text))
	}
	return "", false, nil
}

var (
	errTooMuchWork   = errors.New("Z3 found no answer within the work Proctor allows for one question, which is the same on every machine")
	errHung          = fmt.Errorf("Z3 hung: it reached neither an answer nor its work limit in %s, so it was stopped", hangLimit)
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
