package smt

import (
	"fmt"
	"math/big"

	"proctor/internal/proof"
)

type constants struct {
	of     proof.Type
	first  int64
	values []*big.Int
}

func longConstants(memory proof.Expr) (rest proof.Expr, c constants, ok bool) {
	at := map[int64]*big.Int{}
	rest = memory
	for rest.Op == proof.OpPut && len(rest.Args) == 3 {
		place, value := rest.Args[1], rest.Args[2]
		if place.Op != proof.OpConst || value.Op != proof.OpConst || place.Number == nil || value.Number == nil || !place.Number.IsInt64() {
			break
		}
		n := place.Number.Int64()
		if _, twice := at[n]; twice || value.Type != item(memory.Type) {
			return memory, constants{}, false
		}
		at[n], rest = value.Number, rest.Args[0]
		if len(at) == 1 || n < c.first {
			c.first = n
		}
	}
	if len(at) <= writtenOut {
		return memory, constants{}, false
	}
	c.of = item(memory.Type)
	for i := range int64(len(at)) {
		value, there := at[c.first+i]
		if !there {
			return memory, constants{}, false
		}
		c.values = append(c.values, value)
	}
	return rest, c, true
}

func (s *script) constantItem(c constants, old string) (string, error) {
	first, err := s.constant(number, big.NewInt(c.first))
	if err != nil {
		return "", err
	}
	at := fmt.Sprintf("(bvsub a %s)", first)
	if s.whole {
		at = fmt.Sprintf("(- a %s)", first)
	}
	name, err := s.constantItems(c)
	return fmt.Sprintf("(ite (let ((a %s)) %s) (%s %s) %s)", at, s.below(len(c.values)), name, at, old), err
}

func (s *script) constantItems(c constants) (string, error) {
	items := make([]string, len(c.values))
	for i, n := range c.values {
		var err error
		if items[i], err = s.constant(c.of, n); err != nil {
			return "", err
		}
	}
	name := s.function(fmt.Sprint("constants ", c.of, c.values), func(name string) string {
		return fmt.Sprintf("(define-fun %s ((a %s)) %s %s)", name, s.sort(number), s.sort(c.of), s.lookup(items, 0, big.NewInt(int64(len(items)-1)).BitLen()))
	})
	return name, nil
}

func (s *script) lookup(items []string, first, bit int) string {
	if len(items) == 1 {
		return items[0]
	}
	bit--
	half := 1 << bit
	if len(items) <= half {
		return s.lookup(items, first, bit)
	}
	low := fmt.Sprintf("(= ((_ extract %d %[1]d) a) #b0)", bit)
	if s.whole {
		low = fmt.Sprintf("(< a %d)", first+half)
	}
	return fmt.Sprintf("(ite %s %s %s)", low, s.lookup(items[:half], first, bit), s.lookup(items[half:], first+half, bit))
}
