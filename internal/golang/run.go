package golang

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"go/types"
	"io"
	"math/big"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"proctor/internal/lifecycle"
	"proctor/internal/proof"
)

const (
	runLimit      = 10 * time.Second
	longestAnswer = 256
	longestValue  = 32
	runtimeFault  = "runtime error: "
	errorKind     = "error"
)

func (r *Reader) Run(ctx context.Context, name string, cases []proof.Case) ([]proof.Outcome, error) {
	folder, function, _ := strings.CutLast(name, ".")
	folder, function = r.owner(folder, function)
	src, err := r.load(ctx, folder)
	if err != nil {
		return nil, err
	}
	p, err := r.build(ctx, src)
	if err != nil {
		return nil, err
	}
	index := slices.Index(p.functions, function)
	if index < 0 {
		return nil, fmt.Errorf("the program that runs the function doesn't hold %s", function)
	}
	if p.failed != nil {
		return nil, p.failed
	}
	f := src.translated[function]
	if len(f.Memories) > 0 || slices.ContainsFunc(cases, func(c proof.Case) bool { return len(c.Memories) > 0 }) {
		return nil, errors.New("a list or text can't be given to the function yet")
	}
	outcomes, err := p.run(ctx, requests(index, f.Function, cases), len(cases), f.Results)
	p.failed = err
	return outcomes, err
}

func requests(index int, f proof.Function, cases []proof.Case) string {
	var b strings.Builder
	for _, c := range cases {
		b.WriteString(strconv.Itoa(index))
		for i, n := range c.Values {
			if b.WriteByte(' '); f.Params[i].Type.IsBool() {
				b.WriteString(strconv.FormatBool(n.Sign() != 0))
			} else {
				b.WriteString(n.String())
			}
		}
		b.WriteByte('\n')
	}
	return b.String() + "end\n"
}

type answered struct {
	outcomes []proof.Outcome
	err      error
}

func (p *program) run(ctx context.Context, asked string, count int, results []proof.Variable) ([]proof.Outcome, error) {
	casesOut, casesIn, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer casesOut.Close()
	defer casesIn.Close()
	answersOut, answersIn, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer answersOut.Close()
	defer answersIn.Close()

	said := &complaint{}
	cmd := exec.Command(p.path)
	cmd.Dir = p.workDir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + p.workDir, "TMPDIR=" + p.workDir, "PWD=" + p.workDir}
	cmd.ExtraFiles = []*os.File{casesOut, answersIn}
	cmd.Stderr, cmd.WaitDelay = said, outputGrace

	sent := make(chan error, 1)
	go func() {
		_, err := io.WriteString(casesIn, asked)
		sent <- err
	}()
	read := make(chan answered, 1)
	go func() {
		outcomes, err := answers(answersOut, count, results)
		read <- answered{outcomes, err}
	}()
	s := lifecycle.RunCommand(ctx, cmd, lifecycle.Limit{Time: runLimit})
	casesOut.Close()
	answersIn.Close()
	for _, pipe := range []*os.File{casesIn, answersOut} {
		if err := pipe.SetDeadline(time.Now().Add(outputGrace)); err != nil {
			return nil, err
		}
	}
	sendErr, got := <-sent, <-read
	switch {
	case s.Stopped:
		return nil, errInterrupted
	case s.TimedOut:
		return nil, fmt.Errorf("the program that runs the function didn't end within %s, so it was stopped; look at the package's init functions and variables, which run first", runLimit)
	case !s.OK() && said.String() == "" && got.err != nil:
		return nil, fmt.Errorf("the program that runs the function failed (%s): %w", s.Error, got.err)
	case !s.OK():
		return nil, fmt.Errorf("the program that runs the function failed (%s)%s", s.Error, said)
	case got.err != nil:
		return nil, fmt.Errorf("the program that runs the function gave no usable answer: %w%s", got.err, said)
	case sendErr != nil:
		return nil, fmt.Errorf("the program that runs the function didn't read its inputs: %w%s", sendErr, said)
	}
	return got.outcomes, nil
}

func answers(pipe io.Reader, count int, results []proof.Variable) ([]proof.Outcome, error) {
	in := bufio.NewReader(io.LimitReader(pipe, int64(count+1)*int64(longestAnswer+len(results)*longestValue)))
	out := make([]proof.Outcome, count)
	for i := range out {
		line, err := in.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("it ended after %d of %d answers", i, count)
		}
		if out[i], err = outcome(line, i, results); err != nil {
			return nil, err
		}
	}
	rest, err := io.ReadAll(in)
	if err != nil {
		return nil, err
	}
	if string(rest) != fmt.Sprintf("end %d\n", count) {
		return nil, fmt.Errorf("after the last answer it said %q", oneLineOf(string(rest)))
	}
	return out, nil
}

func outcome(line string, i int, results []proof.Variable) (proof.Outcome, error) {
	unreadable := fmt.Errorf("answer %d can't be read: %q", i, line)
	body, ours := strings.CutPrefix(strings.TrimSuffix(line, "\n"), strconv.Itoa(i)+" ")
	if !ours {
		return proof.Outcome{}, unreadable
	}
	if body == "panic called" {
		return proof.Outcome{Panic: panicCalled}, nil
	}
	if quoted, ok := strings.CutPrefix(body, "panic runtime "); ok {
		text, err := strconv.Unquote(quoted)
		text, known := strings.CutPrefix(text, runtimeFault)
		if err != nil || !known || text == "" {
			return proof.Outcome{}, unreadable
		}
		return proof.Outcome{Panic: text}, nil
	}
	words := strings.Split(body, " ")
	if len(words) != 1+2*len(results) || words[0] != "values" {
		return proof.Outcome{}, unreadable
	}
	out := proof.Outcome{Values: make([]*big.Int, len(results))}
	for k, r := range results {
		n, ok := answeredValue(words[1+2*k], words[2+2*k], r)
		if !ok {
			return proof.Outcome{}, unreadable
		}
		out.Values[k] = n
	}
	return out, nil
}

func answeredValue(kind, text string, of proof.Variable) (*big.Int, bool) {
	if (kind == errorKind) != of.Nilable {
		return nil, false
	}
	if !of.Nilable {
		o := types.Universe.Lookup(kind)
		if o == nil {
			return nil, false
		}
		if got, ok := typeOf(o.Type()); !ok || got != of.Type {
			return nil, false
		}
	}
	if of.Type.IsBool() {
		return proof.Truth(text == "true").Number, text == "true" || text == "false"
	}
	return new(big.Int).SetString(text, 10)
}

type complaint struct {
	line  []byte
	first string
	last  string
}

func (c *complaint) Write(p []byte) (int, error) {
	for _, b := range p {
		if b != '\n' {
			if len(c.line) < longestAnswer {
				c.line = append(c.line, b)
			}
			continue
		}
		text := strings.TrimSpace(string(c.line))
		if c.first == "" && (strings.HasPrefix(text, "panic:") || strings.HasPrefix(text, "fatal error:")) {
			c.first = text
		}
		if text != "" {
			c.last = text
		}
		c.line = c.line[:0]
	}
	return len(p), nil
}

func (c *complaint) String() string {
	text := c.first
	if text == "" {
		text = c.last
	}
	if text == "" {
		return ""
	}
	return "; it said " + strconv.Quote(text)
}
