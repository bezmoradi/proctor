package main

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

//go:embed python.py
var pythonReader string

var (
	hashAfterSpace = syntax{hash: true, hashNeedsSpace: true, quotes: []string{`"`, `'`}, quotesOpenAValue: true}
	hashAtStart    = syntax{hash: true, hashOnlyAtStart: true}

	readersByName = map[string]reader{
		"CODEOWNERS": hashAfterSpace.read,
		"Dockerfile": readDockerfile,
		"LICENSE":    readText,
		"Makefile":   readMakefile,
		"go.sum":     readText,
		"go.work":    readGoMod,
		"go.mod":     readGoMod,
	}

	readersByEnding = map[string]reader{
		".acl":           hashAtStart.read,
		".conf":          hashAfterSpace.read,
		".cql":           syntax{line: []string{"--", "//"}, blocks: cBlocks, quotes: []string{`'`, `"`}}.read,
		".css":           syntax{blocks: cBlocks, quotes: []string{`"`, `'`}, backslash: true}.read,
		".dockerfile":    readDockerfile,
		".dockerignore":  hashAtStart.read,
		".env":           hashAfterSpace.read,
		".gitattributes": hashAtStart.read,
		".gitignore":     hashAtStart.read,
		".go":            readGo,
		".js":            syntax{line: []string{"//"}, blocks: cBlocks, quotes: []string{`"`, `'`, "`"}, backslash: true, regexps: true}.read,
		".json":          cLike.read,
		".jsonc":         cLike.read,
		".log":           readText,
		".markdown":      readText,
		".md":            readText,
		".mod":           readGoMod,
		".pa":            hashAtStart.read,
		".proto":         cLike.read,
		".py":            readPython,
		".sh":            readShell,
		".sql":           syntax{line: []string{"--", "#"}, blocks: cBlocks, quotes: []string{`'`, `"`}}.read,
		".sum":           readText,
		".tmpl":          syntax{blocks: []block{{"<!--", "-->"}, {"{{/*", "*/}}"}, {"{{- /*", "*/ -}}"}}}.read,
		".toml":          syntax{hash: true, quotes: []string{`"""`, `'''`, `"`, `'`}, backslash: true}.read,
		".txt":           readText,
		".wav":           readSound,
		".yaml":          readYAML,
		".yml":           readYAML,
	}

	cBlocks = []block{{"/*", "*/"}}
	cLike   = syntax{line: []string{"//"}, blocks: cBlocks, quotes: []string{`"`, `'`}, backslash: true}
)

func readText(string, []byte) ([]comment, error) {
	return nil, nil
}

func readSound(_ string, source []byte) ([]comment, error) {
	if !bytes.HasPrefix(source, []byte("RIFF")) {
		return nil, errors.New("it isn't a RIFF sound file")
	}
	return nil, nil
}

func readGo(name string, source []byte) ([]comment, error) {
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, name, source, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var preambles []*ast.CommentGroup
	for _, decl := range file.Decls {
		if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.IMPORT {
			for _, spec := range gen.Specs {
				if imported := spec.(*ast.ImportSpec); imported.Path.Value == `"C"` {
					preambles = append(preambles, gen.Doc, imported.Doc)
				}
			}
		}
	}
	var found []comment
	for _, group := range file.Comments {
		if slices.Contains(preambles, group) {
			continue
		}
		for _, c := range group.List {
			at := files.PositionFor(c.Pos(), false)
			directive := strings.HasPrefix(c.Text, "//go:build ") || strings.HasPrefix(c.Text, "//go:embed ")
			if !directive || at.Column != 1 {
				found = append(found, comment{at.Line, firstLine(c.Text)})
			}
		}
	}
	return found, nil
}

func readGoMod(name string, source []byte) ([]comment, error) {
	found, err := syntax{line: []string{"//"}, quotes: []string{`"`, "`"}}.read(name, source)
	return slices.DeleteFunc(found, func(c comment) bool { return c.text == "// indirect" }), err
}

func readPython(_ string, source []byte) ([]comment, error) {
	cmd := exec.Command("python3", "-I", "-c", pythonReader)
	cmd.Stdin = bytes.NewReader(source)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		reason := strings.Split(strings.TrimSpace(stderr.String()), "\n")
		return nil, fmt.Errorf("python3: %w: %s", err, reason[len(reason)-1])
	}
	lines := strings.Split(string(source), "\n")
	var found []comment
	for field := range strings.FieldsSeq(string(out)) {
		n, err := strconv.Atoi(field)
		if err != nil || n < 1 || n > len(lines) {
			return nil, fmt.Errorf("python3 answered %q, which isn't a line of the file", field)
		}
		found = append(found, comment{n, strings.TrimSpace(lines[n-1])})
	}
	return found, nil
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return strings.TrimSpace(line)
}
