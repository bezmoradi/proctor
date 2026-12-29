package expr

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"hash"
	"maps"
	"regexp"
	"strings"

	"github.com/bezmoradi/proctor/protocol/refs"
)

const HMACPrefix = "hmac."

const maxHMACParts = 16

var hmacRE = regexp.MustCompile(`^hmac\.([a-z0-9]+)\((.*)\)(?::([a-z0-9]+))?$`)

var hmacHashes = map[string]func() hash.Hash{"sha256": sha256.New, "sha512": sha512.New}

type HMACPart struct {
	Literal string
	IsText  bool
	With    string
	Ref     string
}

type HMACRef struct {
	Hash     string
	Secret   string
	Parts    []HMACPart
	Encoding string
}

func IsHMAC(ref string) bool { return strings.HasPrefix(ref, HMACPrefix) }

const hmacForm = `write ${hmac.sha256(secret.<name>, <part>, ...)}, or hmac.sha512, with :base64 after it for base64 instead of hex; each part is a quoted text such as ".", with.<argument> for the text of one of this step's own arguments, such as with.body_text, or a reference such as time.now:epoch, run.id or a saved value`

func ParseHMAC(ref string) (HMACRef, error) {
	m := hmacRE.FindStringSubmatch(ref)
	if m == nil {
		return HMACRef{}, fmt.Errorf("${%s} isn't a signature reference: %s", ref, hmacForm)
	}
	h := HMACRef{Hash: m[1], Encoding: "hex"}
	if _, ok := hmacHashes[h.Hash]; !ok {
		return HMACRef{}, fmt.Errorf("${%s}: %q isn't a hash Proctor signs with; use sha256 or sha512", ref, h.Hash)
	}
	switch m[3] {
	case "", "hex":
	case "base64":
		h.Encoding = "base64"
	default:
		return HMACRef{}, fmt.Errorf("${%s}: %q isn't an encoding; use :hex, the default, or :base64", ref, m[3])
	}
	args, err := splitArgs(m[2])
	if err != nil {
		return HMACRef{}, fmt.Errorf("${%s}: %v", ref, err)
	}
	if len(args) < 2 {
		return HMACRef{}, fmt.Errorf("${%s} needs a key and at least one part to sign: %s", ref, hmacForm)
	}
	if len(args)-1 > maxHMACParts {
		return HMACRef{}, fmt.Errorf("${%s} signs %d parts; at most %d are allowed", ref, len(args)-1, maxHMACParts)
	}
	if !refs.ValidSecret(args[0].text) || args[0].quoted {
		return HMACRef{}, fmt.Errorf("${%s}: the key must be a declared secret, written secret.<name>, so that it never stands in a specification; %q isn't one", ref, args[0].text)
	}
	h.Secret = refs.SecretName(args[0].text)
	for _, a := range args[1:] {
		switch {
		case a.quoted:
			h.Parts = append(h.Parts, HMACPart{Literal: a.text, IsText: true})
		case strings.HasPrefix(a.text, "with."):
			p := strings.TrimPrefix(a.text, "with.")
			if _, err := ParseRelative(p); err != nil {
				return HMACRef{}, fmt.Errorf("${%s}: %s: %v", ref, a.text, err)
			}
			h.Parts = append(h.Parts, HMACPart{With: p})
		case refs.ValidSecret(a.text):
			return HMACRef{}, fmt.Errorf("${%s}: %s can only be the key, the first argument; a secret in the signed text would be the same as a second key", ref, a.text)
		case IsHMAC(a.text), refs.ValidFill(a.text), strings.HasPrefix(a.text, "row."), a.text == "":
			return HMACRef{}, fmt.Errorf("${%s}: %q can't be a part; %s", ref, a.text, hmacForm)
		default:
			h.Parts = append(h.Parts, HMACPart{Ref: a.text})
		}
	}
	return h, nil
}

type hmacArg struct {
	text   string
	quoted bool
}

func splitArgs(s string) ([]hmacArg, error) {
	var out []hmacArg
	for i := 0; ; {
		for i < len(s) && s[i] == ' ' {
			i++
		}
		var a hmacArg
		if i < len(s) && s[i] == '"' {
			end := strings.IndexByte(s[i+1:], '"')
			if end < 0 {
				return nil, fmt.Errorf("a quoted part has no closing \"")
			}
			a = hmacArg{text: s[i+1 : i+1+end], quoted: true}
			if a.text == "" {
				return nil, fmt.Errorf("a quoted part is empty; leave it out")
			}
			i += end + 2
			for i < len(s) && s[i] == ' ' {
				i++
			}
		} else {
			end := strings.IndexByte(s[i:], ',')
			if end < 0 {
				end = len(s) - i
			}
			a = hmacArg{text: strings.TrimRight(s[i:i+end], " ")}
			if strings.ContainsAny(a.text, "\" ") {
				return nil, fmt.Errorf("part %q holds a space or a quote; quote a text, such as \".\"", a.text)
			}
			i += end
		}
		out = append(out, a)
		if i >= len(s) {
			return out, nil
		}
		if s[i] != ',' {
			return nil, fmt.Errorf("parts are separated by commas; %q follows a part", s[i:])
		}
		i++
	}
}

func (h HMACRef) Sign(key string, message string) string {
	mac := hmac.New(hmacHashes[h.Hash], []byte(key))
	mac.Write([]byte(message))
	sum := mac.Sum(nil)
	if h.Encoding == "base64" {
		return base64.StdEncoding.EncodeToString(sum)
	}
	return hex.EncodeToString(sum)
}

func (v Vars) Signed(with any) (Vars, []string, error) {
	var names []string
	for _, n := range namesIn(with) {
		if IsHMAC(n) {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return v, nil, nil
	}
	out := make(Vars, len(v)+len(names))
	maps.Copy(out, v)
	var sigs []string
	for _, n := range names {
		h, err := ParseHMAC(n)
		if err != nil {
			return nil, nil, err
		}
		key, ok := v["secret."+h.Secret].(string)
		if !ok || key == "" {
			return nil, nil, fmt.Errorf("${%s}: secret %q has no value", n, h.Secret)
		}
		var msg strings.Builder
		for _, p := range h.Parts {
			switch {
			case p.IsText:
				msg.WriteString(p.Literal)
			case p.With != "":
				path, _ := ParseRelative(p.With)
				raw, found := path.Select(with)
				s, isText := raw.(string)
				if !found || !isText {
					return nil, nil, fmt.Errorf("${%s}: with.%s isn't text in this step's with", n, p.With)
				}
				t, err := v.Text(s, nil)
				if err != nil {
					return nil, nil, fmt.Errorf("${%s}: with.%s: %v", n, p.With, err)
				}
				msg.WriteString(t)
			default:
				val, ok := v.lookup(p.Ref)
				if !ok {
					return nil, nil, fmt.Errorf("${%s}: ${%s} has no saved value", n, p.Ref)
				}
				msg.WriteString(ToText(val))
			}
		}
		sig := h.Sign(key, msg.String())
		out[n] = sig
		sigs = append(sigs, sig)
	}
	return out, sigs, nil
}

func namesIn(v any) []string {
	seen := map[string]bool{}
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			names, _ := refs.Names(x)
			for _, n := range names {
				if !seen[n] {
					seen[n] = true
					out = append(out, n)
				}
			}
		case map[string]any:
			for k, e := range x {
				walk(k)
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(v)
	return out
}
