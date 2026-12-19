package discover

import (
	"hash/fnv"
	"math"
	"math/rand/v2"
)

const GeneratorVersion = 1

type gen struct {
	pcg *rand.PCG
}

func newGen(seed int64, table string) *gen {
	h := fnv.New64a()
	_, _ = h.Write([]byte(table))
	return &gen{pcg: rand.NewPCG(uint64(seed), GeneratorVersion<<56^h.Sum64())}
}

func (g *gen) below(n uint64) uint64 {
	threshold := -n % n
	for {
		if v := g.pcg.Uint64(); v >= threshold {
			return v % n
		}
	}
}

func (g *gen) intn(n int) int {
	return int(g.below(uint64(n)))
}

func (g *gen) between(lo, hi int64) int64 {
	span := uint64(hi) - uint64(lo)
	if span == math.MaxUint64 {
		return int64(g.pcg.Uint64())
	}
	return int64(uint64(lo) + g.below(span+1))
}

func (g *gen) smallLength(lo, hi int) int {
	span := hi - lo
	if g.intn(4) != 0 {
		return lo + g.intn(min(span, shortSpan)+1)
	}
	return lo + g.intn(span+1)
}

const shortSpan = 32
