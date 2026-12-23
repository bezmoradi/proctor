package control

import "strings"

func InHeader(value string) bool {
	return strings.ContainsFunc(value, func(c rune) bool { return c != '\t' && c < ' ' || c == 0x7f })
}
