package lifecycle

import (
	"math"
	"sort"

	"proctor/internal/model"
)

type PlanFile struct {
	Path      string
	Group     string
	Place     string
	Scenarios int
	Weight    float64
}

type Plan struct {
	First, Last []int
	Shares      [][]int
	Weights     []float64
	Units       int
}

type unit struct {
	files  []int
	weight float64
}

type Floor struct {
	Files  []int
	Weight float64
	Enough int
	AtMax  float64
}

func PlanFloor(files []PlanFile, max int) Floor {
	var f Floor
	for _, u := range planUnits(files, &Plan{}) {
		if u.weight > f.Weight {
			f.Files, f.Weight = u.files, u.weight
		}
	}
	for n := 1; n <= max; n++ {
		span := 0.0
		for _, w := range MakePlan(files, n).Weights {
			span = math.Max(span, w)
		}
		f.AtMax = span
		if f.Enough == 0 && span <= f.Weight*1.001 {
			f.Enough = n
		}
	}
	return f
}

func planUnits(files []PlanFile, p *Plan) []unit {
	var units []unit
	for i, f := range files {
		if f.Scenarios == 0 {
			continue
		}
		switch f.Place {
		case model.PlaceFirst:
			p.First = append(p.First, i)
			continue
		case model.PlaceLast:
			p.Last = append(p.Last, i)
			continue
		}
		if f.Group != "" && len(units) > 0 {
			last := &units[len(units)-1]
			if files[last.files[0]].Group == f.Group {
				last.files = append(last.files, i)
				last.weight += f.Weight
				continue
			}
		}
		units = append(units, unit{files: []int{i}, weight: f.Weight})
	}
	return units
}

func MakePlan(files []PlanFile, n int) Plan {
	var p Plan
	units := planUnits(files, &p)
	p.Units = len(units)
	used := min(n, max(len(units), 1))
	p.Shares = make([][]int, used)
	p.Weights = make([]float64, used)
	order := make([]int, len(units))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return units[order[a]].weight > units[order[b]].weight })
	for _, u := range order {
		to := 0
		for k := 1; k < used; k++ {
			if p.Weights[k] < p.Weights[to] {
				to = k
			}
		}
		p.Shares[to] = append(p.Shares[to], units[u].files...)
		p.Weights[to] += units[u].weight
	}
	for k := range p.Shares {
		sort.Ints(p.Shares[k])
	}
	return p
}
