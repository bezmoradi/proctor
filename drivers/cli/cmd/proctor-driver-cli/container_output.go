package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"io"
	"strconv"
)

const endMarkStart = "\x1eproctor-end-"

func newEndMark() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return endMarkStart + hex.EncodeToString(b) + " ", nil
}

type markedOutput struct {
	out  io.Writer
	mark []byte
	held []byte
	code chan<- int
}

func (m *markedOutput) Write(b []byte) (int, error) {
	if m.mark == nil {
		return m.out.Write(b)
	}
	buf := append(m.held, b...)
	m.held = nil
	at := bytes.Index(buf, m.mark)
	if at < 0 {
		at = len(buf) - startOf(m.mark, buf)
		m.held = bytes.Clone(buf[at:])
		return len(b), m.pass(buf[:at])
	}
	if err := m.pass(buf[:at]); err != nil {
		return 0, err
	}
	text, rest, whole := bytes.Cut(buf[at+len(m.mark):], []byte{'\n'})
	if !whole {
		m.held = bytes.Clone(buf[at:])
		return len(b), nil
	}
	m.mark = nil
	if code, err := strconv.Atoi(string(text)); err == nil {
		m.code <- code
	}
	return len(b), m.pass(rest)
}

func (m *markedOutput) pass(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	_, err := m.out.Write(b)
	return err
}

func (m *markedOutput) flush() {
	_ = m.pass(m.held)
	m.held = nil
}

func startOf(mark, b []byte) int {
	for n := min(len(mark)-1, len(b)); n > 0; n-- {
		if bytes.HasSuffix(b, mark[:n]) {
			return n
		}
	}
	return 0
}
