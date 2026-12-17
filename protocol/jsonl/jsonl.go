package jsonl

import (
	"bytes"
	"fmt"
)

type Lines struct {
	Records []any
	Tail    string
	HasTail bool
}

type LineError struct {
	Line int
	Err  error
}

func (e *LineError) Error() string {
	return fmt.Sprintf("line %d: %v", e.Line, e.Err)
}

func (e *LineError) Unwrap() error { return e.Err }

var errEmptyLine = fmt.Errorf("the line is empty, and each line must hold one JSON value")

func Parse(b []byte, value func([]byte) (any, error)) (Lines, error) {
	out := Lines{Records: []any{}}
	body := b
	if end := bytes.LastIndexByte(b, '\n'); end < len(b)-1 {
		body = b[:end+1]
		out.Tail, out.HasTail = string(b[end+1:]), true
	}
	line := 0
	for len(body) > 0 {
		line++
		end := bytes.IndexByte(body, '\n')
		text := bytes.TrimSuffix(body[:end], []byte("\r"))
		body = body[end+1:]
		if len(bytes.TrimSpace(text)) == 0 {
			return Lines{}, &LineError{Line: line, Err: errEmptyLine}
		}
		v, err := value(text)
		if err != nil {
			return Lines{}, &LineError{Line: line, Err: err}
		}
		out.Records = append(out.Records, v)
	}
	return out, nil
}
