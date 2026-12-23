package main

import (
	"fmt"
	"strings"
)

type block struct{ open, end string }

type syntax struct {
	line             []string
	blocks           []block
	quotes           []string
	backslash        bool
	quotesOpenAValue bool
	regexps          bool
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
			before, blank = c, true
		case c == ' ' || c == '\t' || c == '\r':
			if !s.regexps {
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
		if strings.HasPrefix(rest, mark) && !strings.HasPrefix(rest, "#>") && !strings.HasPrefix(rest, "#-") {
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
	return "/", s.regexps && rest[0] == '/' && strings.IndexByte("\n(,=:[!&|?{};", before) >= 0
}

func (s syntax) quoted(rest, quote string) (int, bool) {
	inClass := false
	for i := len(quote); i < len(rest); i++ {
		switch {
		case s.backslash && rest[i] == '\\' && quote[0] != '\'' || s.backslash && s.regexps && rest[i] == '\\':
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
