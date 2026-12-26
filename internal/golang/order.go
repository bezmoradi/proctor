package golang

import (
	"go/token"
	"maps"
	"regexp"
	"strings"

	"proctor/internal/proof"
)

var copyMark = regexp.MustCompile(`~[0-9]+`)

type order struct {
	reads     map[string]bool
	panics    int
	panicking int
	kinds     map[string]bool
}

func newOrder() order { return order{reads: map[string]bool{}, kinds: map[string]bool{}} }

func (o *order) add(other order) {
	maps.Copy(o.reads, other.reads)
	maps.Copy(o.kinds, other.kinds)
	o.panics += other.panics
}

func (t *translator) ordered(at token.Pos, do func() error) error {
	outer, from := t.order, len(t.steps)
	t.order = newOrder()
	err := do()
	t.order = outer
	if err != nil {
		return err
	}
	panics, changed := effects(t.steps[from:], t.order.reads)
	if panics && outer.panics > 0 {
		return t.unsupported("an operation that can panic before a call that can panic in one statement, an order Go leaves open,", at)
	}
	return t.unchanged(at, "a call", changed)
}

func (t *translator) written(at token.Pos, what string, do func() error) error {
	outer, from := t.order, len(t.steps)
	t.order = newOrder()
	t.order.panics = outer.panics
	err := do()
	t.order = outer
	if err != nil {
		return err
	}
	_, changed := effects(t.steps[from:], t.order.reads)
	return t.unchanged(at, what, changed)
}

func (t *translator) unchanged(at token.Pos, what, changed string) error {
	if changed == "" {
		return nil
	}
	return t.unsupported("a read of "+shownRead(changed)+" before "+what+" that changes it in one statement, an order Go leaves open,", at)
}

func shownRead(name string) string {
	if strings.Contains(name, memoryOf) {
		return "a list's items"
	}
	return copyMark.ReplaceAllString(name, "")
}

func effects(steps []proof.Step, read map[string]bool) (panics bool, changed string) {
	for _, s := range steps {
		panics = panics || s.Kind == proof.StepPanic
		for _, v := range s.Targets {
			if read[v.Name] && changed == "" {
				changed = v.Name
			}
		}
		parts := [][]proof.Step{s.Then, s.Else, s.Body}
		if s.Loop != nil {
			parts = append(parts, s.Loop.Test, s.Loop.After)
		}
		for _, part := range parts {
			p, c := effects(part, read)
			panics = panics || p
			if changed == "" {
				changed = c
			}
		}
	}
	return panics, changed
}
