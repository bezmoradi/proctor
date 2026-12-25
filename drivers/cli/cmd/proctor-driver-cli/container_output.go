package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"io"
	"strconv"
)

const (
	endMarkStart   = "\x1eproctor-end-"
	exitCodeDigits = 3
)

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
	for {
		at := bytes.Index(buf, m.mark)
		if at < 0 {
			at = len(buf) - startOf(m.mark, buf)
			m.held = bytes.Clone(buf[at:])
			return len(b), m.pass(buf[:at])
		}
		text := buf[at+len(m.mark):]
		digits := len(text) - len(bytes.TrimLeft(text, "0123456789"))
		if digits == len(text) && digits <= exitCodeDigits {
			m.held = bytes.Clone(buf[at:])
			return len(b), m.pass(buf[:at])
		}
		if code, err := strconv.Atoi(string(text[:digits])); err == nil && digits <= exitCodeDigits && text[digits] == '\n' {
			m.mark = nil
			err := m.pass(buf[:at])
			m.code <- code
			if err != nil {
				return 0, err
			}
			return len(b), m.pass(text[digits+1:])
		}
		if err := m.pass(buf[:at+len(m.mark)]); err != nil {
			return 0, err
		}
		buf = text
	}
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
