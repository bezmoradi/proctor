package main

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

var (
	blockScalar      = regexp.MustCompile(`^[|>][0-9+-]*[ \t]*(#.*)?$`)
	actionExpression = regexp.MustCompile(`\$\{\{.*?\}\}`)
)

type yamlScan struct {
	quote  byte
	flow   int
	parent int
	block  bool
}

func readYAML(name string, source []byte) ([]comment, error) {
	scan := yamlScan{parent: -1}
	var found []comment
	opened := 0
	for i, line := range strings.Split(string(source), "\n") {
		line = strings.TrimSuffix(line, "\r")
		wasQuoted := scan.quote != 0
		if at := scan.line(line); at >= 0 {
			found = append(found, comment{i + 1, strings.TrimSpace(line[at:])})
		}
		if scan.quote != 0 && !wasQuoted {
			opened = i + 1
		}
	}
	if scan.quote != 0 {
		return nil, fmt.Errorf("line %d: a %c has no closing %c after it", opened, scan.quote, scan.quote)
	}
	if !isWorkflow(name) {
		return found, nil
	}
	inside, err := workflowScripts(source)
	return append(found, inside...), err
}

func (s *yamlScan) line(line string) int {
	indent := len(line) - len(strings.TrimLeft(line, " "))
	if s.block {
		if strings.TrimSpace(line) == "" || indent > s.parent {
			return -1
		}
		s.block = false
	}
	if s.quote == 0 && (strings.HasPrefix(line, "---") || strings.HasPrefix(line, "...")) && (len(line) == 3 || line[3] == ' ') {
		s.parent, s.flow = -1, 0
		return s.tokens(line, 3)
	}
	return s.tokens(line, indent)
}

func (s *yamlScan) tokens(line string, i int) int {
	fresh, start := true, i
	for i < len(line) {
		c := line[i]
		if s.quote != 0 {
			switch {
			case c == '\\' && s.quote == '"':
				i++
			case c == '\'' && s.quote == '\'' && strings.HasPrefix(line[i:], "''"):
				i++
			case c == s.quote:
				s.quote = 0
			}
			i++
			continue
		}
		spaced := i == 0 || line[i-1] == ' ' || line[i-1] == '\t'
		ends := i+1 >= len(line) || line[i+1] == ' ' || line[i+1] == '\t'
		switch {
		case c == ' ' || c == '\t':
		case c == '#' && spaced:
			return i
		case fresh && (c == '"' || c == '\''):
			s.quote, start, fresh = c, i, false
		case fresh && s.flow == 0 && (c == '-' || c == '?') && ends:
			s.parent = i
		case fresh && s.flow == 0 && blockScalar.MatchString(line[i:]):
			s.block = true
			if at := strings.IndexByte(line[i:], '#'); at >= 0 {
				return i + at
			}
			return -1
		case fresh && (c == '&' || c == '!'):
			for i+1 < len(line) && line[i+1] != ' ' {
				i++
			}
		case fresh && (c == '[' || c == '{'):
			s.flow++
		case s.flow > 0 && (c == '[' || c == '{'):
			s.flow++
			fresh = true
		case s.flow > 0 && (c == ']' || c == '}'):
			s.flow--
			fresh = false
		case s.flow > 0 && c == ',':
			fresh = true
		case c == ':' && (ends || s.flow > 0 && i > 0 && (line[i-1] == '"' || line[i-1] == '\'')):
			if s.flow == 0 {
				s.parent = start
			}
			fresh = true
		case fresh:
			start, fresh = i, false
		}
		i++
	}
	return -1
}

func isWorkflow(name string) bool {
	base := path.Base(name)
	return strings.HasSuffix(path.Dir(name), ".github/workflows") || base == "action.yml" || base == "action.yaml"
}

func workflowScripts(source []byte) ([]comment, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(source, &document); err != nil {
		return nil, err
	}
	return scriptsUnder(&document)
}

func scriptsUnder(node *yaml.Node) ([]comment, error) {
	var found []comment
	for i, child := range node.Content {
		inside, err := scriptsUnder(child)
		if err != nil {
			return nil, err
		}
		found = append(found, inside...)
		if node.Kind != yaml.MappingNode || i%2 == 0 || node.Content[i-1].Value != "run" || child.Kind != yaml.ScalarNode {
			continue
		}
		first := child.Line
		if child.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			first++
		}
		inside, err = shellInside(actionExpression.ReplaceAllString(child.Value, "expression"), first)
		if err != nil {
			return nil, fmt.Errorf("the run at line %d: %w", child.Line, err)
		}
		found = append(found, inside...)
	}
	return found, nil
}
