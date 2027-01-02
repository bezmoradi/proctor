package runlog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	MaxBytes    = 16 << 20
	forAllLines = MaxBytes / 2
	forMost     = MaxBytes - 1<<20
	probeBytes  = 4
	mostProbes  = 100

	MaxOutput = 1 << 20
	MaxNote   = 4 << 10

	alwaysKept  slog.Level = 50
	nothingMore slog.Level = 100
)

const (
	halfFull = "this log is half full, so from here it holds only what didn't pass and how far the run is"
	nearFull = "this log is nearly full, so from here it holds only how far the run is and how it ends"
	allFull  = "this log is full, so it ends here"
)

type Log struct {
	turn  sync.Mutex
	mu    sync.Mutex
	level slog.LevelVar
	file  *os.File
	text  []byte
	clean func(string) string
	err   error
	gone  bool
}

func New(file *os.File, clean func(string) string) *Log {
	return &Log{file: file, clean: clean}
}

func (l *Log) Handler() slog.Handler {
	return inTurn{Handler: slog.NewJSONHandler(l, &slog.HandlerOptions{Level: &l.level, ReplaceAttr: shownLevel}), turn: &l.turn}
}

type inTurn struct {
	slog.Handler
	turn *sync.Mutex
}

func (h inTurn) Handle(ctx context.Context, line slog.Record) error {
	h.turn.Lock()
	defer h.turn.Unlock()
	if !h.Enabled(ctx, line.Level) {
		return nil
	}
	return h.Handler.Handle(ctx, line)
}

func (h inTurn) WithAttrs(attrs []slog.Attr) slog.Handler {
	return inTurn{Handler: h.Handler.WithAttrs(attrs), turn: h.turn}
}

func (h inTurn) WithGroup(name string) slog.Handler {
	return inTurn{Handler: h.Handler.WithGroup(name), turn: h.turn}
}

func Kept(level slog.Level) slog.Level { return alwaysKept + level }

func shownLevel(groups []string, a slog.Attr) slog.Attr {
	if level, ok := a.Value.Any().(slog.Level); ok && len(groups) == 0 && level >= alwaysKept {
		a.Value = slog.AnyValue(level - alwaysKept)
	}
	return a
}

func (l *Log) Write(line []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return 0, l.err
	}
	if l.level.Level() == nothingMore {
		return len(line), nil
	}
	kept, err := cleanLine(line, l.clean)
	if err != nil {
		l.stop(fmt.Errorf("a line can't be read back: %w", err))
		return 0, l.err
	}
	level := l.level.Level()
	if level < alwaysKept && len(l.text)+len(kept) > forMost {
		l.level.Set(alwaysKept)
		l.add(note(nearFull))
		return len(line), l.err
	}
	if len(l.text)+len(kept) > MaxBytes {
		l.level.Set(nothingMore)
		l.add(note(allFull))
		return len(line), l.err
	}
	l.add(kept)
	if len(l.text) > forAllLines && level < slog.LevelWarn {
		l.level.Set(slog.LevelWarn)
		l.add(note(halfFull))
	}
	return len(line), l.err
}

func note(text string) []byte {
	return fmt.Appendf(nil, `{"time":%s,"level":"WARN","msg":%s}`+"\n", quote(time.Now().Format(time.RFC3339Nano)), quote(text))
}

func (l *Log) add(line []byte) {
	if _, err := l.file.WriteAt(line, int64(len(l.text))); err != nil {
		l.stop(errors.Join(err, l.file.Truncate(int64(len(l.text)))))
		return
	}
	l.text = append(l.text, line...)
}

func (l *Log) stop(err error) {
	l.err = err
	l.level.Set(nothingMore)
}

func (l *Log) Hide(values []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.gone {
		return
	}
	from := l.firstHolding(values)
	if from < 0 {
		return
	}
	var tail []byte
	for line := range bytes.Lines(l.text[from:]) {
		kept, err := cleanLine(line, l.clean)
		if err != nil {
			l.discard(err)
			return
		}
		tail = append(tail, kept...)
	}
	if bytes.Equal(tail, l.text[from:]) {
		return
	}
	padded := append(slices.Clone(tail), bytes.Repeat([]byte("\n"), max(len(l.text)-from-len(tail), 0))...)
	if _, err := l.file.WriteAt(padded, int64(from)); err != nil {
		l.discard(err)
		return
	}
	l.text = append(l.text[:from], tail...)
	if err := l.file.Truncate(int64(len(l.text))); err != nil {
		l.discard(err)
	}
}

func (l *Log) firstHolding(values []string) int {
	probes := map[string]bool{}
	for _, v := range values {
		probes[probe(v)] = true
	}
	if len(probes) > mostProbes {
		return 0
	}
	first := -1
	for text := range probes {
		if at := bytes.Index(l.text, []byte(text)); at >= 0 && (first < 0 || at < first) {
			first = at
		}
	}
	if at := bytes.Index(l.text, []byte(`"`+startCut)); at >= 0 && (first < 0 || at < first) {
		first = at
	}
	if first < 0 {
		return first
	}
	return bytes.LastIndexByte(l.text[:first], '\n') + 1
}

func probe(value string) string {
	n := 0
	for n < len(value) && n < probeBytes {
		_, size := utf8.DecodeRuneInString(value[n:])
		n += size
	}
	quoted := quote(value[:n])
	return string(quoted[1 : len(quoted)-1])
}

func (l *Log) discard(err error) {
	l.gone = true
	l.text = nil
	l.stop(errors.Join(fmt.Errorf("a secret Proctor learned during the run couldn't be taken out of it, so it was removed: %w", err),
		l.file.Truncate(0), os.Remove(l.file.Name())))
}

func (l *Log) End(keep bool) (kept bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.level.Set(nothingMore)
	err = l.err
	kept = keep && !l.gone && len(l.text) > 0
	if !kept && !l.gone {
		err = errors.Join(err, os.Remove(l.file.Name()))
	}
	return kept, errors.Join(err, l.file.Close())
}

const (
	startCut = "[the last "
	endCut   = " [cut at "
	cutEnd   = " bytes]"
)

func Cut(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return CutOf(text, limit, len(text))
}

func CutOf(text string, limit, whole int) string {
	kept := Head(text, limit)
	return fmt.Sprintf("%s%s%d of %d%s", kept, endCut, len(kept), whole, cutEnd)
}

func CutOfUnknown(text string, limit int) string {
	kept := Head(text, limit)
	return fmt.Sprintf("%s%s%d%s", kept, endCut, len(kept), cutEnd)
}

func Head(text string, limit int) string {
	n := min(limit, len(text))
	for n > 0 && n < len(text) && !utf8.RuneStart(text[n]) {
		n--
	}
	return text[:n]
}

func CutStart(last string, whole int64) string {
	if i := strings.IndexByte(last, '\n'); i >= 0 && i+1 < len(last) {
		last = last[i+1:]
	}
	last = FromRune(last)
	return fmt.Sprintf("%s%d of %d%s\n", startCut, len(last), whole, cutEnd) + last
}

func FromRune(text string) string {
	for text != "" && !utf8.RuneStart(text[0]) {
		text = text[1:]
	}
	return text
}

func Cuts(text string) (starts, ends []int) {
	if note, _, ok := strings.Cut(text, "\n"); ok && strings.HasPrefix(note, startCut) && strings.HasSuffix(note, cutEnd) {
		starts = []int{len(note) + 1}
	}
	if at := strings.LastIndex(text, endCut); at >= 0 && strings.HasSuffix(text, cutEnd) {
		ends = []int{at}
	}
	return starts, ends
}

func quote(text string) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(text); err != nil {
		panic(fmt.Sprintf("encoding a text as JSON: %v", err))
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

type carried struct {
	logger *slog.Logger
	hide   func(values []string)
}

type key struct{}

func Into(ctx context.Context, logger *slog.Logger, hide func(values []string)) context.Context {
	return context.WithValue(ctx, key{}, carried{logger: logger, hide: hide})
}

var silent = slog.New(slog.DiscardHandler)

func From(ctx context.Context) *slog.Logger {
	if c, ok := ctx.Value(key{}).(carried); ok {
		return c.logger
	}
	return silent
}

func With(ctx context.Context, args ...any) context.Context {
	c, ok := ctx.Value(key{}).(carried)
	if !ok {
		return ctx
	}
	return Into(ctx, c.logger.With(args...), c.hide)
}

func Hide(ctx context.Context, values []string) {
	if c, ok := ctx.Value(key{}).(carried); ok {
		c.hide(values)
	}
}
