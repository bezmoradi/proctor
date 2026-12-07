package lifecycle

import (
	"sort"

	"proctor/internal/model"
)

type PlanFile struct {
	Path      string
	Group     string
	Place     string
	Scenarios int
	Steps     float64
}

type Plan struct {
	First, Last []int
	Units       [][]int
}

func MakePlan(files []PlanFile) Plan {
	var p Plan
	var steps []float64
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
		if n := len(p.Units); f.Group != "" && n > 0 && files[p.Units[n-1][0]].Group == f.Group {
			p.Units[n-1] = append(p.Units[n-1], i)
			steps[n-1] += f.Steps
			continue
		}
		p.Units = append(p.Units, []int{i})
		steps = append(steps, f.Steps)
	}
	order := make([]int, len(p.Units))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return steps[order[a]] > steps[order[b]] })
	units := make([][]int, len(order))
	for i, u := range order {
		units[i] = p.Units[u]
	}
	p.Units = units
	return p
}
