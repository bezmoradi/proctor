package plural

import "strconv"

func Word(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func Count(n int, noun string) string {
	return strconv.Itoa(n) + " " + Word(n, noun, noun+"s")
}
