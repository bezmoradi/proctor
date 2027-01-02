package commands

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/bezmoradi/proctor/protocol/plural"
)

const (
	meant           = "did you mean "
	nearbyNamed     = 5
	typosPerLetters = 3
)

func nearby(id string, known []string) string {
	pick := func(fits func(k string) bool) []string {
		var out []string
		for _, k := range known {
			if fits(k) && !slices.Contains(out, k) {
				out = append(out, k)
			}
		}
		return out
	}
	lower := strings.ToLower(id)
	if same := pick(func(k string) bool { return strings.EqualFold(k, id) }); len(same) > 0 {
		return didYouMean(same)
	}
	for _, part := range []struct {
		how  string
		fits func(k, id string) bool
	}{{"start with", strings.HasPrefix}, {"hold", strings.Contains}} {
		switch found := pick(func(k string) bool { return part.fits(strings.ToLower(k), lower) }); len(found) {
		case 0:
		case 1:
			return didYouMean(found)
		default:
			return fmt.Sprintf("%s %s %s: %s", plural.Count(len(found), "id"), part.how, id, shortList(found, nearbyNamed))
		}
	}
	least := max(1, utf8.RuneCountInString(id)/typosPerLetters)
	typos := map[string]int{}
	for _, k := range known {
		typos[k] = editDistance(lower, strings.ToLower(k))
		least = min(least, typos[k])
	}
	closest := pick(func(k string) bool { return typos[k] == least })
	if len(closest) > nearbyNamed {
		return ""
	}
	return didYouMean(closest)
}

func editDistance(a, b string) int {
	from, to := []rune(a), []rune(b)
	row := make([]int, len(to)+1)
	for j := range row {
		row[j] = j
	}
	for i, r := range from {
		diagonal := row[0]
		row[0] = i + 1
		for j, s := range to {
			change := diagonal
			if r != s {
				change++
			}
			diagonal = row[j+1]
			row[j+1] = min(change, row[j]+1, row[j+1]+1)
		}
	}
	return row[len(to)]
}

func nearbyEach(ids, known []string) string {
	var hints []string
	for _, id := range ids {
		if h := nearby(id, known); h != "" {
			if len(ids) > 1 && strings.HasPrefix(h, meant) {
				h = id + ": " + h
			}
			hints = append(hints, h)
		}
	}
	return strings.Join(hints, "; ")
}
