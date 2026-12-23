package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

type shell struct {
	text     string
	at       int
	line     int
	found    []comment
	heredocs []heredoc
}

type heredoc struct {
	end  string
	tabs bool
}

var interpreter = regexp.MustCompile(`\A#!/\S+( \S+)?\r?(\n|\z)`)

const wordsBeforeACommand = " if then elif else while until do ! { time "

func readShell(_ string, source []byte) ([]comment, error) {
	text := string(source)
	sh := shell{text: text, line: 1}
	if interpreter.MatchString(text) {
		sh.skipLine()
	}
	if err := sh.commands(0); err != nil {
		return nil, fmt.Errorf("line %d: %w", sh.line, err)
	}
	return sh.found, nil
}

func (sh *shell) peek(prefix string) bool {
	return strings.HasPrefix(sh.text[sh.at:], prefix)
}

func (sh *shell) skip(n int) {
	end := min(sh.at+n, len(sh.text))
	sh.line += strings.Count(sh.text[sh.at:end], "\n")
	sh.at = end
}

func (sh *shell) skipLine() {
	if n := strings.IndexByte(sh.text[sh.at:], '\n'); n >= 0 {
		sh.at += n
		return
	}
	sh.at = len(sh.text)
}

func (sh *shell) commands(end byte) error {
	cases, command := 0, true
	word := sh.at
	finish := func() {
		said := sh.text[word:sh.at]
		if said == "" {
			return
		}
		switch {
		case command && said == "case":
			cases++
		case command && said == "esac" && cases > 0:
			cases--
		}
		command = command && strings.Contains(wordsBeforeACommand, " "+said+" ")
	}
	for sh.at < len(sh.text) {
		c := sh.text[sh.at]
		switch c {
		case ' ', '\t', '\r':
			finish()
			sh.skip(1)
			word = sh.at
		case '\n', ';', '&', '|':
			finish()
			sh.skip(1)
			if c == '\n' {
				if err := sh.skipHeredocs(); err != nil {
					return err
				}
			}
			word, command = sh.at, true
		case ')':
			finish()
			if end == ')' && cases == 0 {
				sh.skip(1)
				return nil
			}
			sh.skip(1)
			word, command = sh.at, true
		case '(':
			finish()
			sh.skip(1)
			var err error
			if sh.peek("(") && sh.arithmetic() {
				sh.skip(1)
				err = sh.enclosed('(', ')', 2)
			} else {
				err = sh.commands(')')
			}
			if err != nil {
				return err
			}
			word, command = sh.at, true
		case '<', '>':
			finish()
			if sh.peek("<<") && !sh.peek("<<<") {
				if err := sh.heredoc(); err != nil {
					return err
				}
			} else {
				for sh.at < len(sh.text) && strings.IndexByte("<>&", sh.text[sh.at]) >= 0 {
					sh.skip(1)
				}
			}
			word = sh.at
		case '#':
			if sh.at != word {
				sh.skip(1)
				continue
			}
			start := sh.at
			sh.skipLine()
			if n := strings.IndexByte(sh.text[start:sh.at], '`'); end == '`' && n >= 0 {
				sh.at = start + n
			}
			sh.found = append(sh.found, comment{sh.line, strings.TrimSpace(sh.text[start:sh.at])})
			word = sh.at
		case '`':
			if end == '`' {
				finish()
				sh.skip(1)
				return nil
			}
			sh.skip(1)
			if err := sh.commands('`'); err != nil {
				return err
			}
		default:
			if err := sh.piece(); err != nil {
				return err
			}
		}
	}
	finish()
	if end != 0 {
		return fmt.Errorf("the file ends before a closing %c", end)
	}
	if len(sh.heredocs) > 0 {
		return errors.New("the file ends before a heredoc's text")
	}
	return nil
}

func (sh *shell) arithmetic() bool {
	depth := 0
	for i := sh.at; i < len(sh.text) && sh.text[i] != '\n'; i++ {
		switch sh.text[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i+1 < len(sh.text) && sh.text[i+1] == ')'
			}
		}
	}
	return false
}

func (sh *shell) piece() error {
	switch {
	case sh.peek(`\`):
		sh.skip(2)
	case sh.peek("'"):
		n := strings.IndexByte(sh.text[sh.at+1:], '\'')
		if n < 0 {
			return errors.New("a ' has no closing ' after it")
		}
		sh.skip(n + 2)
	case sh.peek(`"`):
		sh.skip(1)
		return sh.enclosed(0, '"', 1)
	case sh.peek("$'"):
		sh.skip(2)
		for sh.at < len(sh.text) && !sh.peek("'") {
			if sh.peek(`\`) {
				sh.skip(1)
			}
			sh.skip(1)
		}
		if sh.at == len(sh.text) {
			return errors.New("a $' has no closing ' after it")
		}
		sh.skip(1)
	case sh.peek("$(("):
		sh.skip(2)
		if sh.arithmetic() {
			sh.skip(1)
			return sh.enclosed('(', ')', 2)
		}
		return sh.commands(')')
	case sh.peek("$("):
		sh.skip(2)
		return sh.commands(')')
	case sh.peek("${"):
		sh.skip(2)
		return sh.enclosed('{', '}', 1)
	default:
		sh.skip(1)
	}
	return nil
}

func (sh *shell) enclosed(open, end byte, depth int) error {
	quoted := end == '"'
	for sh.at < len(sh.text) {
		c := sh.text[sh.at]
		switch {
		case c == end:
			sh.skip(1)
			if depth--; depth == 0 {
				return nil
			}
		case open != 0 && c == open:
			sh.skip(1)
			depth++
		case c == '`':
			sh.skip(1)
			if err := sh.commands('`'); err != nil {
				return err
			}
		case quoted && (c == '\'' || c == '$' && !sh.peek("$(") && !sh.peek("${")):
			sh.skip(1)
		default:
			if err := sh.piece(); err != nil {
				return err
			}
		}
	}
	return fmt.Errorf("the file ends before a closing %c", end)
}

func (sh *shell) heredoc() error {
	sh.skip(2)
	doc := heredoc{}
	if sh.peek("-") {
		doc.tabs = true
		sh.skip(1)
	}
	for sh.peek(" ") || sh.peek("\t") {
		sh.skip(1)
	}
	start := sh.at
	for sh.at < len(sh.text) && strings.IndexByte(" \t\n;&|<>()", sh.text[sh.at]) < 0 {
		if err := sh.piece(); err != nil {
			return err
		}
	}
	doc.end = strings.NewReplacer(`'`, "", `"`, "", `\`, "").Replace(sh.text[start:sh.at])
	if doc.end == "" {
		return errors.New("a heredoc names no closing word")
	}
	sh.heredocs = append(sh.heredocs, doc)
	return nil
}

func (sh *shell) skipHeredocs() error {
	for _, doc := range sh.heredocs {
		for {
			if sh.at == len(sh.text) {
				return fmt.Errorf("the file ends before the heredoc's closing %s", doc.end)
			}
			start := sh.at
			sh.skipLine()
			said := sh.text[start:sh.at]
			sh.skip(1)
			if doc.tabs {
				said = strings.TrimLeft(said, "\t")
			}
			if said == doc.end {
				break
			}
		}
	}
	sh.heredocs = nil
	return nil
}

func shellInside(text string, firstLine int) ([]comment, error) {
	found, err := readShell("", []byte(text))
	for i := range found {
		found[i].line += firstLine - 1
	}
	return found, err
}
