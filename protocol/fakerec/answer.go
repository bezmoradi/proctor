package fakerec

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/bezmoradi/proctor/protocol/onejson"
)

const (
	MaxEntries     = 100
	MaxEntryBytes  = 12 << 20
	narrowAdvice   = "narrow the read with after or where"
	maxListedSeqs  = 10
	FieldEntries   = "entries"
	FieldCount     = "count"
	FieldUnmatched = "unmatched"
	FieldLastSeq   = "last_seq"
	FieldPartial   = "partial_bytes"
	FieldOverflow  = "overflow"
	FieldReason    = "overflow_reason"
)

type Answer struct {
	Count          int              `json:"count"`
	Entries        []map[string]any `json:"entries"`
	Unmatched      int              `json:"unmatched"`
	LastSeq        uint64           `json:"last_seq"`
	PartialBytes   int64            `json:"partial_bytes"`
	Overflow       bool             `json:"overflow"`
	OverflowReason string           `json:"overflow_reason,omitempty"`
}

func (a Answer) Fact() map[string]any {
	entries := make([]any, len(a.Entries))
	for i, e := range a.Entries {
		entries[i] = e
	}
	f := map[string]any{
		FieldCount:     a.Count,
		FieldEntries:   entries,
		FieldUnmatched: a.Unmatched,
		FieldLastSeq:   a.LastSeq,
		FieldPartial:   a.PartialBytes,
		FieldOverflow:  a.Overflow,
	}
	if a.OverflowReason != "" {
		f[FieldReason] = a.OverflowReason
	}
	return f
}

func DecodeAnswer(b []byte) (Answer, error) {
	v, err := onejson.Decode(b)
	if err != nil {
		return Answer{}, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return Answer{}, errors.New("the answer isn't a JSON object")
	}
	for _, k := range []string{FieldCount, FieldEntries, FieldUnmatched, FieldLastSeq, FieldPartial, FieldOverflow} {
		if _, has := m[k]; !has {
			return Answer{}, fmt.Errorf("the answer has no %s", k)
		}
	}
	var a Answer
	var err2 error
	num := func(k string) uint64 {
		n, err := AfterValue(m[k])
		if err != nil && err2 == nil {
			err2 = fmt.Errorf("%s: %v", k, err)
		}
		return n
	}
	a.Count = int(num(FieldCount))
	a.Unmatched = int(num(FieldUnmatched))
	a.LastSeq = num(FieldLastSeq)
	a.PartialBytes = int64(num(FieldPartial))
	if err2 != nil {
		return Answer{}, err2
	}
	if a.Overflow, ok = m[FieldOverflow].(bool); !ok {
		return Answer{}, errors.New("overflow isn't true or false")
	}
	if r, has := m[FieldReason]; has {
		if a.OverflowReason, ok = r.(string); !ok {
			return Answer{}, errors.New("overflow_reason isn't text")
		}
	}
	list, ok := m[FieldEntries].([]any)
	if !ok {
		return Answer{}, errors.New("entries isn't a list")
	}
	a.Entries = make([]map[string]any, 0, len(list))
	for i, e := range list {
		rec, ok := e.(map[string]any)
		if !ok {
			return Answer{}, fmt.Errorf("entries[%d] isn't an object", i)
		}
		if _, err := AfterValue(rec[FieldSeq]); err != nil || rec[FieldSeq] == nil {
			return Answer{}, fmt.Errorf("entries[%d] has no whole-number seq", i)
		}
		if _, isBool := rec[FieldTrunc].(bool); !isBool {
			return Answer{}, fmt.Errorf("entries[%d] has no truncated", i)
		}
		a.Entries = append(a.Entries, rec)
	}
	return a, nil
}

type Builder struct {
	scope     Scope
	cutFields []string
	a         Answer
	size      int
	full      bool
	unsure    seqList
	reasons   []string
}

type seqList struct {
	seqs []uint64
	more int
}

func (l *seqList) add(seq uint64) {
	if len(l.seqs) < maxListedSeqs {
		l.seqs = append(l.seqs, seq)
	} else {
		l.more++
	}
}

func (l seqList) String() string {
	seqs := make([]string, len(l.seqs))
	for i, s := range l.seqs {
		seqs[i] = fmt.Sprint(s)
	}
	text := strings.Join(seqs, ", ")
	if l.more > 0 {
		text += fmt.Sprintf(" and %d more", l.more)
	}
	return text
}

func NewBuilder(s Scope, cutFields ...string) *Builder {
	return &Builder{scope: s, cutFields: cutFields, a: Answer{Entries: []map[string]any{}}}
}

func (b *Builder) Add(seq uint64, rec map[string]any) error {
	if seq <= b.scope.After {
		return nil
	}
	if r, has := rec[FieldRoute]; has && r == "" {
		b.a.Unmatched++
	}
	rec[FieldSeq] = json.Number(strconv.FormatUint(seq, 10))
	if _, has := rec[FieldTrunc]; !has {
		rec[FieldTrunc] = false
	}
	if !b.scope.Keeps(rec) {
		if b.scope.Undecided(rec, b.cutFields) {
			b.unsure.add(seq)
		}
		return nil
	}
	b.a.Count++
	if b.scope.Undecided(rec, b.cutFields) {
		b.unsure.add(seq)
	}
	if b.full {
		return nil
	}
	enc, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if len(b.a.Entries) >= MaxEntries || b.size+len(enc) > MaxEntryBytes {
		b.full = true
		return nil
	}
	b.size += len(enc)
	b.a.Entries = append(b.a.Entries, rec)
	return nil
}

func (b *Builder) Dropped(firstKept uint64, what string) {
	if firstKept > 0 && b.scope.After+1 < firstKept {
		b.Reason("records %d to %d were dropped from %s", b.scope.After+1, firstKept-1, what)
	}
}

func (b *Builder) Reason(format string, args ...any) {
	b.reasons = append(b.reasons, fmt.Sprintf(format, args...))
}

func (b *Builder) Finish(lastSeq uint64, partial int64) Answer {
	a := b.a
	a.LastSeq, a.PartialBytes = lastSeq, partial
	reasons := append([]string(nil), b.reasons...)
	if b.full {
		reasons = append(reasons, fmt.Sprintf("%d records are in scope, and a read answers at most %d (%d MiB) at once", a.Count, MaxEntries, MaxEntryBytes>>20))
	}
	if len(b.unsure.seqs) > 0 {
		what := "record %s was cut short (truncated) where the read's where or text_contains looks, so whether it is in scope can't be told"
		if len(b.unsure.seqs) > 1 {
			what = "records %s were cut short (truncated) where the read's where or text_contains looks, so whether they are in scope can't be told"
		}
		reasons = append(reasons, fmt.Sprintf(what, b.unsure))
	}
	if len(reasons) > 0 {
		a.Overflow = true
		a.OverflowReason = strings.Join(reasons, "; ") + "; " + narrowAdvice
	}
	return a
}
