package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"strings"
)

const suppressionTestData = "proctor/environments/selfcheck/diffmut-cases/suppressions/"

type comment struct {
	line int
	text string
}

type reader func(name string, source []byte) ([]comment, error)

func main() {
	found, files, err := check()
	if err != nil {
		fmt.Fprintf(os.Stderr, "nocomments: %v\n", err)
		os.Exit(2)
	}
	for _, line := range found {
		fmt.Println(line)
	}
	if len(found) > 0 {
		fmt.Fprintf(os.Stderr, "nocomments: %d to fix, among %d files read; put what a comment says into a name, a type, a smaller function or a Markdown document, and fix what a suppression hides\n", len(found), files)
		os.Exit(1)
	}
	fmt.Printf("No comments: %d files read, none holds a comment.\n", files)
}

func check() ([]string, int, error) {
	top, err := git(".", "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, 0, err
	}
	root, err := os.OpenRoot(strings.TrimSuffix(string(top), "\n"))
	if err != nil {
		return nil, 0, err
	}
	defer root.Close()
	list, err := git(root.Name(), "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--deduplicate")
	if err != nil {
		return nil, 0, err
	}
	var found []string
	files := 0
	for name := range strings.SplitSeq(strings.TrimSuffix(string(list), "\x00"), "\x00") {
		if name == "" || strings.HasPrefix(name, suppressionTestData) {
			continue
		}
		info, err := root.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) || err == nil && info.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		source, err := root.ReadFile(name)
		if err != nil {
			return nil, 0, err
		}
		files++
		read := readerOf(name, source)
		if read == nil {
			found = append(found, name+":1: a file type this check doesn't know; teach scripts/nocomments to read it")
			continue
		}
		comments, err := read(name, source)
		if err != nil {
			found = append(found, fmt.Sprintf("%s: can't be read, so nothing shows it holds no comment: %v", name, err))
			continue
		}
		for _, c := range comments {
			found = append(found, fmt.Sprintf("%s:%d: %s", name, c.line, c.text))
		}
	}
	if files == 0 {
		return nil, 0, errors.New("git lists no files")
	}
	return found, files, nil
}

func git(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func readerOf(name string, source []byte) reader {
	base := path.Base(name)
	if read, ok := readersByName[base]; ok {
		return read
	}
	if read, ok := readersByEnding[strings.ToLower(path.Ext(base))]; ok {
		return read
	}
	first, _, _ := bytes.Cut(source, []byte("\n"))
	if string(first) == "#!/bin/sh" || string(first) == "#!/bin/bash" {
		return readShell
	}
	return nil
}
