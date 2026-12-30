package schema

import "strings"

func Closest(name string, options []string) string {
	limit := max(1, len([]rune(name))/3)
	best, bestDistance := "", limit+1
	for _, o := range options {
		if d := distance(name, o); d < bestDistance {
			best, bestDistance = o, d
		}
	}
	return best
}

const shortestMistypable = 4

func Mistyped(name string, options []string) string {
	plain := func(s string) string { return strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(s)) }
	for _, o := range options {
		if len([]rune(name)) < shortestMistypable || len([]rune(o)) < shortestMistypable {
			continue
		}
		if plain(name) == plain(o) || distance(name, o) == 1 {
			return o
		}
	}
	return ""
}

func distance(a, b string) int {
	s, t := []rune(a), []rune(b)
	d := make([][]int, len(s)+1)
	for i := range d {
		d[i] = make([]int, len(t)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(s); i++ {
		for j := 1; j <= len(t); j++ {
			cost := 1
			if s[i-1] == t[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && s[i-1] == t[j-2] && s[i-2] == t[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(s)][len(t)]
}
