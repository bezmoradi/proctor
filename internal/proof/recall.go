package proof

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
)

type written struct {
	version int
	number  *big.Int
}

type cells struct {
	items   map[int64][]written
	version int
}

type remembered struct {
	cells *cells
	at    int
}

type exactValue struct {
	number *big.Int
	memory remembered
}

func newMemory(m Memory) exactValue {
	c := &cells{items: map[int64][]written{}}
	for i, n := range m {
		c.items[int64(i)] = []written{{0, n}}
	}
	return exactValue{memory: remembered{cells: c}}
}

func (r remembered) item(at int64) *big.Int {
	for _, w := range slices.Backward(r.cells.items[at]) {
		if w.version <= r.at {
			return w.number
		}
	}
	return nil
}

func (r remembered) put(at int64, n *big.Int) remembered {
	if r.at < r.cells.version {
		own := &cells{items: map[int64][]written{}}
		for a := range r.cells.items {
			if was := r.item(a); was != nil {
				own.items[a] = []written{{0, was}}
			}
		}
		r = remembered{cells: own}
	}
	r.cells.version++
	r.cells.items[at] = append(r.cells.items[at], written{r.cells.version, n})
	return remembered{r.cells, r.cells.version}
}

func (r *exactRun) changed(op Op, args []exactValue) (remembered, error) {
	out := args[0].memory
	from, count := args[1].number, big.NewInt(1)
	switch op {
	case OpCopy:
		count = args[4].number
	case OpFill:
		count = args[2].number
	}
	if out.cells == nil || from == nil || count == nil {
		return remembered{}, errors.New("the translated function writes an item of something that has none")
	}
	if count.Sign() <= 0 {
		return out, nil
	}
	if count.Cmp(big.NewInt(int64(r.left))) > 0 {
		return remembered{}, errTooLarge
	}
	r.left -= int(count.Int64())
	if !from.IsInt64() || !plus(from, count.Int64()).IsInt64() {
		return remembered{}, fmt.Errorf("the translated function writes to address %s; %s", from, ourMistake)
	}
	items := make([]*big.Int, count.Int64())
	for i := range items {
		switch op {
		case OpPut:
			items[i] = args[2].number
		case OpFill:
			items[i] = args[3].number
		default:
			at := plus(args[3].number, int64(i))
			if args[2].memory.cells == nil || !at.IsInt64() || args[2].memory.item(at.Int64()) == nil {
				return remembered{}, fmt.Errorf("the translated function copies address %s, where nothing is; %s", at, ourMistake)
			}
			items[i] = args[2].memory.item(at.Int64())
		}
	}
	for i, n := range items {
		out = out.put(from.Int64()+int64(i), n)
	}
	r.top = max(r.top, from.Int64()+int64(len(items)))
	return out, nil
}
