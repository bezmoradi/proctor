package integrity

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	proseWordsLeast = 8
	proseRule       = "EXE-19"
)

var proseWord = regexp.MustCompile(`^\p{L}+(?:['’-]\p{L}+)*[,.!?]?$`)

func proseFragment(t string) (int, bool) {
	s := strings.TrimSpace(t)
	fields := strings.Fields(s)
	if len(fields) < proseWordsLeast {
		return 0, false
	}
	for _, f := range fields {
		if !proseWord.MatchString(f) {
			return 0, false
		}
	}
	first, _ := utf8.DecodeRuneInString(s)
	whole := unicode.IsUpper(first) && strings.ContainsAny(s[len(s)-1:], ".!?")
	return len(fields), !whole
}

func (r *Report) checkProse(p, where, k, t string) {
	words, fragment := proseFragment(t)
	if !fragment {
		return
	}
	key := p + "\x00" + where + "\x00" + k + "\x00" + t
	for _, w := range r.Warnings {
		if w.key == key {
			return
		}
	}
	r.Warnings = append(r.Warnings, Warning{Rule: proseRule, Path: p, Message: fmtProse(where, k, t, words), key: key})
}

func fmtProse(where, k, t string, words int) string {
	return fmt.Sprintf("%s: contains of %s looks for %q, %d words that don't both start with a capital letter and end with ., ! or ?, so EXE-19 takes them for part of a sentence, as it does a whole sentence that starts with a lower-case letter; a wrong word before or after them, such as a negation, still passes; claim the whole sentence with equal, or use matches with what it must start and end with", where, k, t, words)
}
