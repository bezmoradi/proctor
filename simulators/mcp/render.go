package simmcp

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"strconv"
)

const fillChunk = 32 << 10

var (
	fillNonce   = func() string { b := make([]byte, 8); _, _ = rand.Read(b); return hex.EncodeToString(b) }()
	fillPattern = bytes.Repeat([]byte("0123456789"), fillChunk/10)
	fillTokenRE = regexp.MustCompile(`@@proctor-fill-` + fillNonce + `-([0-9]+)@@`)
)

type rendered struct {
	parts [][]byte
	fills []int64
}

func (r rendered) writeTo(w io.Writer) error {
	for i, p := range r.parts {
		if _, err := w.Write(p); err != nil {
			return err
		}
		if i < len(r.fills) {
			for left := r.fills[i]; left > 0; {
				n := min(left, int64(len(fillPattern)))
				if _, err := w.Write(fillPattern[:n]); err != nil {
					return err
				}
				left -= n
			}
		}
	}
	return nil
}

func fillToken(k int) string { return fmt.Sprintf("@@proctor-fill-%s-%d@@", fillNonce, k) }

func render(msg map[string]any, vars map[string]any) (rendered, error) {
	var fills []int64
	v := expand(msg, vars, &fills)
	enc, err := encode(v)
	if err != nil {
		return rendered{}, err
	}
	out := rendered{}
	rest := enc
	for _, loc := range fillTokenRE.FindAllSubmatchIndex(enc, -1) {
		k, err := strconv.Atoi(string(enc[loc[2]:loc[3]]))
		if err != nil || k >= len(fills) {
			return rendered{}, fmt.Errorf("the encoded message holds a fill marker the sim didn't make")
		}
		out.parts = append(out.parts, enc[len(enc)-len(rest):loc[0]])
		out.fills = append(out.fills, fills[k])
		rest = enc[loc[1]:]
	}
	if len(out.fills) != len(fills) {
		return rendered{}, fmt.Errorf("%d of %d fills went missing from the encoded message", len(fills)-len(out.fills), len(fills))
	}
	out.parts = append(out.parts, rest)
	return out, nil
}

func expand(v any, vars map[string]any, fills *[]int64) any {
	switch x := v.(type) {
	case string:
		if g := fillRE.FindStringSubmatch(x); g != nil {
			n, _ := strconv.ParseInt(g[1], 10, 64)
			*fills = append(*fills, n)
			return fillToken(len(*fills) - 1)
		}
		if g := copyRE.FindStringSubmatch(x); g != nil {
			return pick(vars[g[1]], g[2])
		}
		return x
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = expand(e, vars, fills)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = expand(e, vars, fills)
		}
		return out
	}
	return v
}
