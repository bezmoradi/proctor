package golang

import (
	"bufio"
	"context"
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
	runProcessor  = 10 * time.Second
	runLimit      = time.Minute
	longestAnswer = 256
	longestValue  = 32
	runtimeFault  = "runtime error: "
	setKind       = "set"
	givenKind     = "given"
	mostListed    = 1 << 16
)

func (r *Reader) Run(ctx context.Context, name string, cases []proof.Case) ([]proof.Outcome, error) {
	folder, function, _ := strings.CutLast(name, ".")
	folder, function = r.owner(folder, function)
	src, p, err := r.built(ctx, folder)
	if err != nil {
		return nil, err
	}
	index := slices.Index(p.functions, function)
	if index < 0 {
		return nil, fmt.Errorf("the program that runs the function doesn't hold %s", function)
	}
	f := src.translated[function]
	asked, most, err := requests(index, f, cases)
	if err != nil {
		return nil, err
	}
	r.turn.Lock()
	defer r.turn.Unlock()
	outcomes, err := p.run(ctx, asked, most, cases, f)
	return outcomes, proof.MarkScarcity(err)
}

func (r *Reader) built(ctx context.Context, folder string) (*source, *program, error) {
	l := r.lock(folder)
	defer l.Unlock()
	src, err := r.load(ctx, folder, l)
	if err != nil {
		return nil, nil, err
	}
	p, err := r.build(ctx, src)
	return src, p, err
}

func requests(index int, f translation, cases []proof.Case) (asked string, most int64, err error) {
	var b strings.Builder
	for _, c := range cases {
		if len(c.Values) != len(f.Params) || len(c.Memories) != len(f.Memories) {
			return "", 0, fmt.Errorf("an input with %d values and %d memories for a function with %d and %d", len(c.Values), len(c.Memories), len(f.Params), len(f.Memories))
		}
		b.WriteString(strconv.Itoa(index))
		for i, n := range c.Values {
			writeWord(&b, f.Params[i].Type, n)
		}
		count := cellsOf(c)
		b.WriteString(" " + strconv.Itoa(count))
		for i, m := range c.Memories {
			if len(m) != count {
				return "", 0, fmt.Errorf("an input whose memories hold %d and %d items", count, len(m))
			}
			for _, n := range m {
				writeWord(&b, itemType(f.Memories[i]), n)
			}
		}
		b.WriteByte('\n')
		most += longestAnswer + longestValue*f.mostWords(int64(count))
	}
	return b.String() + "end\n", most, nil
}

func (f translation) slowest() string {
	inits := "the package's init functions and variables, which run first"
	if f.loopCount > 0 {
		return "the function's loops, one of which may never end, and at " + inits
	}
	return inits
}

func cellsOf(c proof.Case) int {
	if len(c.Memories) == 0 {
		return 0
	}
	return len(c.Memories[0])
}

func writeWord(b *strings.Builder, of proof.Type, n *big.Int) {
	if b.WriteByte(' '); of.IsBool() {
		b.WriteString(strconv.FormatBool(n.Sign() != 0))
	} else {
		b.WriteString(n.String())
	}
}

func (f translation) mostWords(count int64) int64 {
	most := mostSeen(f.Results, f.Returned)
	for _, l := range f.loops {
		most += proof.MostTurns * mostSeen(l.Variables, l.Lists)
	}
	return most + 2*proof.MostWatched + int64(len(f.Memories))*count*(1+proof.MostTurns)
}

func mostSeen(variables []proof.Variable, lists []proof.List) int64 {
	words := int64(len(variables))
	for _, l := range lists {
		words += int64(l.Entries()) * (1 + mostListed)
	}
	return words
}

type answered struct {
	outcomes []proof.Outcome
	err      error
}

func (p *program) run(ctx context.Context, asked string, most int64, cases []proof.Case, f translation) ([]proof.Outcome, error) {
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
		outcomes, err := answers(io.LimitReader(answersOut, most+longestAnswer), cases, f)
		read <- answered{outcomes, err}
	}()
	s := lifecycle.RunCommand(ctx, cmd, lifecycle.Limit{Time: runLimit, Processor: runProcessor})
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
		return nil, fmt.Errorf("the program that runs the function didn't end within %s, so it was stopped; look at %s", s.After, f.slowest())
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

func answers(pipe io.Reader, cases []proof.Case, f translation) ([]proof.Outcome, error) {
	in := bufio.NewReader(pipe)
	out, count := make([]proof.Outcome, len(cases)), len(cases)
	for i := range out {
		line, err := in.ReadString('\n')
		if fault, failed := strings.CutPrefix(line, "fault "); failed {
			return nil, fmt.Errorf("case %d: %s", i, oneLineOf(fault))
		}
		if err != nil {
			return nil, fmt.Errorf("it ended after %d of %d answers", i, count)
		}
		if out[i], err = f.outcome(line, i, cellsOf(cases[i])); err != nil {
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

func (f translation) outcome(line string, i, count int) (proof.Outcome, error) {
	body, ours := strings.CutPrefix(strings.TrimSuffix(line, "\n"), strconv.Itoa(i)+" ")
	out, rest, ok := f.panicked(body)
	w := &words{left: strings.Split(rest, " "), good: ours && ok, cells: f.Memories, inCase: count, same: map[string]*big.Int{}}
	if out.Panic == "" {
		w.word("values")
		out.Seen = w.seen(f.Results, f.Returned)
	}
	w.word("turns")
	for range w.count(proof.MostTurns) {
		number := w.count(mostSteps)
		at := slices.IndexFunc(f.loops, func(l loopCopy) bool { return l.Number == number })
		if at < 0 {
			w.good = false
			break
		}
		out.Turns = append(out.Turns, proof.Turn{Loop: number, Seen: w.seen(f.loops[at].Variables, f.loops[at].Lists)})
	}
	w.word("watched")
	out.Watched = w.watched(f.watching.sites)
	if !w.good || len(w.left) > 0 {
		return proof.Outcome{}, fmt.Errorf("answer %d can't be read: %q", i, oneLineOf(line))
	}
	return out, nil
}

func (f translation) panicked(body string) (out proof.Outcome, rest string, ok bool) {
	if rest, called := strings.CutPrefix(body, "panic called "); called {
		return proof.Outcome{Panic: panicCalled}, rest, true
	}
	text, raised := strings.CutPrefix(body, "panic runtime ")
	if !raised {
		return proof.Outcome{}, body, true
	}
	quoted, err := strconv.QuotedPrefix(text)
	if err != nil {
		return proof.Outcome{}, "", false
	}
	said, err := strconv.Unquote(quoted)
	said, known := strings.CutPrefix(said, runtimeFault)
	for _, short := range []string{indexRange, sliceRange} {
		if strings.HasPrefix(said, short+" [") {
			said = short
		}
	}
	rest, more := strings.CutPrefix(text[len(quoted):], " ")
	return proof.Outcome{Panic: said}, rest, err == nil && known && said != "" && more
}

type words struct {
	left   []string
	good   bool
	cells  []proof.Variable
	inCase int
	same   map[string]*big.Int
}

func (w *words) seen(variables []proof.Variable, lists []proof.List) proof.Seen {
	out := proof.Seen{Values: make([]*big.Int, len(variables))}
	for i, v := range variables {
		out.Values[i] = w.value(v)
	}
	for _, l := range lists {
		out.Items = append(out.Items, w.items(l.Items)...)
	}
	for _, m := range w.cells {
		out.Memories = append(out.Memories, w.memory(m, w.inCase))
	}
	return out
}

func (w *words) items(list []proof.Item) []proof.Memory {
	cells := func(name string) proof.Variable {
		return w.cells[slices.IndexFunc(w.cells, func(m proof.Variable) bool { return m.Name == name })]
	}
	var out []proof.Memory
	for _, item := range list {
		switch {
		case item.Text != "":
			out = append(out, w.memory(cells(item.Length), w.count(mostListed)), w.memory(cells(item.Text), w.count(mostListed)))
		case item.Capacity != "":
			out = append(out, w.memory(cells(item.Length), w.count(mostListed)), w.memory(cells(item.Set), w.count(mostListed)))
			out = append(out, w.items(item.Items)...)
		default:
			out = append(out, w.memory(cells(item.Memory), w.count(mostListed)))
		}
	}
	return out
}

func (w *words) memory(of proof.Variable, count int) proof.Memory {
	out := make(proof.Memory, count)
	for i := range out {
		out[i] = w.value(proof.Variable{Type: itemType(of)})
	}
	return out
}

func itemType(memory proof.Variable) proof.Type {
	return proof.Type{Bits: memory.Type.Bits, Signed: memory.Type.Signed}
}

func (w *words) next() string {
	if len(w.left) == 0 {
		w.good = false
		return ""
	}
	word := w.left[0]
	w.left = w.left[1:]
	return word
}

func (w *words) word(wanted string) { w.good = w.next() == wanted && w.good }

func (w *words) count(most int) int {
	n, err := strconv.Atoi(w.next())
	if err != nil || n < 0 || n > most {
		w.good = false
		return 0
	}
	return n
}

func (w *words) value(of proof.Variable) *big.Int {
	n, ok := answeredValue(w.next(), w.next(), of)
	if w.good = w.good && ok; !w.good {
		return n
	}
	text := n.String()
	if w.same[text] == nil {
		w.same[text] = n
	}
	return w.same[text]
}

func answeredValue(kind, text string, of proof.Variable) (*big.Int, bool) {
	if (kind == setKind) != of.Nilable {
		return nil, false
	}
	if !of.Nilable && kind != givenKind {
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
