package main

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	wordBeforeARegexp = regexp.MustCompile(`\b(return|typeof|case|in|of|delete|void|throw|new|else|do|instanceof|yield|await)\s*$`)
	oddBackslashes    = regexp.MustCompile(`[^\\](\\\\)*\\['"]`)
	codeInText        = regexp.MustCompile("\\$\\{[^}]*[/'\"`{]")
)

type block struct{ open, end string }

type syntax struct {
	line             []string
	blocks           []block
	quotes           []string
	backslash        bool
	quotesOpenAValue bool
	javaScript       bool
	eitherSQL        bool
	hash             bool
	hashNeedsSpace   bool
	hashOnlyAtStart  bool
}

func (s syntax) read(_ string, source []byte) ([]comment, error) {
	text := string(source)
	var found []comment
	line, blank := 1, true
	before := byte('\n')
	for i := 0; i < len(text); {
		rest := text[i:]
		if why := s.undecided(rest, text[:i], before); why != "" {
			return nil, fmt.Errorf("line %d: %s", line, why)
		}
		if s.startsLineComment(rest, before, blank) {
			said := firstLine(rest)
			found = append(found, comment{line, said})
			end := strings.IndexByte(rest, '\n')
			if end < 0 {
				return found, nil
			}
			i += end
			continue
		}
		if b, ok := s.startsBlock(rest); ok {
			length := strings.Index(rest[len(b.open):], b.end)
			if length < 0 {
				return nil, fmt.Errorf("line %d: %s has no %s after it", line, b.open, b.end)
			}
			length += len(b.open) + len(b.end)
			found = append(found, comment{line, firstLine(rest[:length])})
			line += strings.Count(rest[:length], "\n")
			i += length
			continue
		}
		if quote, ok := s.startsQuote(rest, before); ok {
			length, closed := s.quoted(rest, quote)
			if why := s.undecidedText(rest[:length], quote); why != "" {
				return nil, fmt.Errorf("line %d: %s", line, why)
			}
			if !closed && !s.quotesOpenAValue {
				return nil, fmt.Errorf("line %d: %s has no closing %s after it", line, quote, quote)
			}
			line += strings.Count(rest[:length], "\n")
			i += length
			before, blank = quote[0], false
			continue
		}
		c := text[i]
		i++
		switch {
		case c == '\n':
			line++
			blank = true
			if !s.javaScript {
				before = c
			}
		case c == ' ' || c == '\t' || c == '\r':
			if !s.javaScript {
				before = c
			}
		default:
			before, blank = c, false
		}
	}
	return found, nil
}

func (s syntax) startsLineComment(rest string, before byte, blank bool) bool {
	for _, mark := range s.line {
		if strings.HasPrefix(rest, mark) {
			return true
		}
	}
	if !s.hash || rest[0] != '#' {
		return false
	}
	if s.hashOnlyAtStart {
		return blank
	}
	return !s.hashNeedsSpace || before == '\n' || before == ' ' || before == '\t'
}

func (s syntax) startsBlock(rest string) (block, bool) {
	for _, b := range s.blocks {
		if strings.HasPrefix(rest, b.open) {
			return b, true
		}
	}
	return block{}, false
}

func (s syntax) startsQuote(rest string, before byte) (string, bool) {
	for _, quote := range s.quotes {
		if strings.HasPrefix(rest, quote) && (!s.quotesOpenAValue || strings.IndexByte("\n \t=", before) >= 0) {
			return quote, true
		}
	}
	return "/", s.javaScript && rest[0] == '/' && strings.IndexByte("\n(,=:[!&|?{;", before) >= 0
}

func (s syntax) undecided(rest, read string, before byte) string {
	switch {
	case s.eitherSQL && (strings.HasPrefix(rest, "#-") || strings.HasPrefix(rest, "#>")):
		return rest[:2] + " is an operator to PostgreSQL and starts a comment to MySQL, so this check can't read it"
	case s.javaScript && rest[0] == '/' && !strings.HasPrefix(rest, "//") && !strings.HasPrefix(rest, "/*") && (before == ')' || before == '}' || wordBeforeARegexp.MatchString(read)):
		return "a / here may divide or start a regular expression, so this check can't read it; give the value or the expression a name first"
	}
	return ""
}

func (s syntax) undecidedText(text, quote string) string {
	switch {
	case s.eitherSQL && quote != "`" && oddBackslashes.MatchString(text):
		return "a backslash before a quote ends the text to PostgreSQL and not to MySQL, so this check can't read it; double the quote instead"
	case s.javaScript && quote == "`" && codeInText.MatchString(text):
		return "the code in this template text can't be read; give its value a name first"
	}
	return ""
}

func (s syntax) quoted(rest, quote string) (int, bool) {
	inClass := false
	for i := len(quote); i < len(rest); i++ {
		switch {
		case s.backslash && rest[i] == '\\' && quote[0] != '\'' || s.backslash && s.javaScript && rest[i] == '\\':
			i++
		case rest[i] == '\n' && s.quotesOpenAValue:
			return i, false
		case quote == "/" && (rest[i] == '[' || rest[i] == ']'):
			inClass = rest[i] == '['
		case !inClass && strings.HasPrefix(rest[i:], quote):
			return i + len(quote), true
		}
	}
	return len(rest), false
}
