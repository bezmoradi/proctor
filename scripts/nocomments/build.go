package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	runsAShell      = regexp.MustCompile(`(?i)^\s*(RUN|CMD|ENTRYPOINT|HEALTHCHECK)\s`)
	dockerfileInput = regexp.MustCompile(`<<-?["']?\w`)
)

type joined struct {
	line int
	text string
}

func joinContinued(source []byte, commentLinesInside bool) []joined {
	var all []joined
	open := false
	for i, line := range strings.Split(string(source), "\n") {
		if open && commentLinesInside && strings.HasPrefix(strings.TrimSpace(line), "#") {
			line = `\`
		}
		if open {
			all[len(all)-1].text += "\n" + line
		} else {
			all = append(all, joined{i + 1, line})
		}
		open = strings.HasSuffix(line, `\`)
	}
	return all
}

func readDockerfile(_ string, source []byte) ([]comment, error) {
	found, err := hashAtStart.read("", source)
	if err != nil {
		return nil, err
	}
	for _, instruction := range joinContinued(source, true) {
		if !runsAShell.MatchString(instruction.text) {
			continue
		}
		if dockerfileInput.MatchString(instruction.text) {
			return nil, fmt.Errorf("line %d: %w", instruction.line, errors.New("this check doesn't read a heredoc in a Dockerfile; put the script in a file"))
		}
		inside, err := shellInside(instruction.text, instruction.line)
		if err != nil {
			return nil, err
		}
		found = append(found, inside...)
	}
	return found, nil
}

func readMakefile(_ string, source []byte) ([]comment, error) {
	var found []comment
	for _, line := range joinContinued(source, false) {
		if strings.HasPrefix(line.text, "\t") {
			inside, err := shellInside(line.text, line.line)
			if err != nil {
				return nil, err
			}
			found = append(found, inside...)
			continue
		}
		said := strings.ReplaceAll(line.text, `\#`, "  ")
		if at := strings.IndexByte(said, '#'); at >= 0 {
			found = append(found, comment{line.line + strings.Count(said[:at], "\n"), firstLine(line.text[at:])})
		}
	}
	return found, nil
}
