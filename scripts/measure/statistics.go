package main

import (
	"math"
	"slices"
)

func median(values []float64) float64 {
	sorted := slices.Sorted(slices.Values(values))
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return (sorted[middle-1] + sorted[middle]) / 2
}

func chanceOfNoise(a, b []float64) float64 {
	pooled := slices.Sorted(slices.Values(slices.Concat(a, b)))
	doubledRank := func(v float64) int {
		first, _ := slices.BinarySearch(pooled, v)
		after := first
		for after < len(pooled) && pooled[after] == v {
			after++
		}
		return first + after + 1
	}
	total := len(pooled) * (len(pooled) + 1)
	ways := make([][]float64, len(a)+1)
	for i := range ways {
		ways[i] = make([]float64, total+1)
	}
	ways[0][0] = 1
	for _, v := range pooled {
		rank := doubledRank(v)
		for taken := len(a); taken > 0; taken-- {
			for sum := total; sum >= rank; sum-- {
				ways[taken][sum] += ways[taken-1][sum-rank]
			}
		}
	}
	expected := len(a) * (len(pooled) + 1)
	seen := -expected
	for _, v := range a {
		seen += doubledRank(v)
	}
	var all, asFar float64
	for sum, count := range ways[len(a)] {
		all += count
		if math.Abs(float64(sum-expected)) >= math.Abs(float64(seen)) {
			asFar += count
		}
	}
	return asFar / all
}
