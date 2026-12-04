package totp

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"hash"
	"net/url"
	"strconv"
	"strings"
)

const (
	AlgSHA1   = "SHA1"
	AlgSHA256 = "SHA256"
	AlgSHA512 = "SHA512"

	DefaultDigits = 6
	MinDigits     = 6
	MaxDigits     = 8
	DefaultPeriod = 30
	MaxPeriod     = 3600
	MinKeyBits    = 80
)

var Algorithms = []string{AlgSHA1, AlgSHA256, AlgSHA512}

type secret struct {
	key       []byte
	algorithm string
	digits    int
	period    int64
}

func (s secret) keyID() string {
	return fmt.Sprintf("%x", sha256.Sum256(s.key))
}

func (s secret) id() string {
	return fmt.Sprintf("%s/%d", s.keyID(), s.period)
}

func (s secret) describe() string {
	return fmt.Sprintf("%s, %d digits, %ds period", s.algorithm, s.digits, s.period)
}

func (s secret) code(step int64) string {
	var newHash func() hash.Hash
	switch s.algorithm {
	case AlgSHA256:
		newHash = sha256.New
	case AlgSHA512:
		newHash = sha512.New
	default:
		newHash = sha1.New
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(newHash, s.key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	n := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	mod := uint32(1)
	for range s.digits {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", s.digits, n%mod)
}

func decodeKey(what, text string) ([]byte, error) {
	s := strings.ToUpper(strings.ReplaceAll(text, " ", ""))
	s = strings.TrimRight(s, "=")
	if s == "" {
		return nil, fmt.Errorf("%s is empty; give the shared secret in base32, as an authenticator app takes it", what)
	}
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("%s isn't base32 (RFC 4648: the letters A to Z and the digits 2 to 7, in either case, with spaces and = padding ignored)", what)
	}
	if bits := len(key) * 8; bits < MinKeyBits {
		return nil, fmt.Errorf("%s holds %d bits; a TOTP shared secret holds at least %d (16 base32 characters), so this is likely not the secret", what, bits, MinKeyBits)
	}
	return key, nil
}

func fromSeed(seed, algorithm string, digits, period int) (secret, error) {
	key, err := decodeKey("seed", seed)
	if err != nil {
		return secret{}, err
	}
	s := secret{key: key, algorithm: AlgSHA1, digits: DefaultDigits, period: DefaultPeriod}
	if algorithm != "" {
		s.algorithm = algorithm
	}
	if digits != 0 {
		s.digits = digits
	}
	if period != 0 {
		s.period = int64(period)
	}
	return s, checkSettings(s, "")
}

func checkSettings(s secret, uri string) error {
	name := func(k string) string {
		if uri != "" {
			return uri + "'s " + k + " parameter"
		}
		return k
	}
	switch {
	case !contains(Algorithms, s.algorithm):
		return fmt.Errorf("%s is %q, which the totp driver doesn't compute; use SHA1, SHA256 or SHA512", name("algorithm"), s.algorithm)
	case s.digits < MinDigits || s.digits > MaxDigits:
		return fmt.Errorf("%s is %d; a code has %d to %d digits", name("digits"), s.digits, MinDigits, MaxDigits)
	case s.period < 1 || s.period > MaxPeriod:
		return fmt.Errorf("%s is %d; a period is a whole number of seconds from 1 to %d", name("period"), s.period, MaxPeriod)
	}
	return nil
}

func fromURI(what, text string) (secret, error) {
	scheme, rest, found := strings.Cut(text, "://")
	if !found || !strings.EqualFold(scheme, "otpauth") {
		return secret{}, fmt.Errorf("%s isn't an otpauth:// URI, such as otpauth://totp/Example:alice?secret=<base32>&issuer=Example", what)
	}
	kind, _, _ := strings.Cut(rest, "/")
	kind, _, _ = strings.Cut(kind, "?")
	switch strings.ToLower(kind) {
	case "totp":
	case "hotp":
		return secret{}, fmt.Errorf("%s is an otpauth://hotp/ URI, whose codes count requests, not time; the totp driver computes only time-based codes (otpauth://totp/)", what)
	default:
		return secret{}, fmt.Errorf("%s's type, after otpauth://, isn't totp; the totp driver computes only time-based codes (otpauth://totp/)", what)
	}
	u, err := url.Parse(text)
	if err != nil {
		return secret{}, fmt.Errorf("%s isn't a valid URI (its text isn't repeated here, since it holds the secret)", what)
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return secret{}, fmt.Errorf("%s's query isn't valid (its text isn't repeated here, since it holds the secret)", what)
	}
	for k, v := range q {
		if len(v) > 1 {
			return secret{}, fmt.Errorf("%s gives %s %d times; give each parameter once", what, k, len(v))
		}
	}
	if _, ok := q["secret"]; !ok {
		return secret{}, fmt.Errorf("%s has no secret parameter; an otpauth://totp/ URI carries the shared secret as secret=<base32>", what)
	}
	key, err := decodeKey(what+"'s secret parameter", q.Get("secret"))
	if err != nil {
		return secret{}, err
	}
	s := secret{key: key, algorithm: AlgSHA1, digits: DefaultDigits, period: DefaultPeriod}
	if _, ok := q["algorithm"]; ok {
		s.algorithm = strings.ToUpper(q.Get("algorithm"))
	}
	for _, p := range []struct {
		name string
		into func(int)
	}{
		{"digits", func(n int) { s.digits = n }},
		{"period", func(n int) { s.period = int64(n) }},
	} {
		if _, ok := q[p.name]; !ok {
			continue
		}
		n, err := strconv.Atoi(q.Get(p.name))
		if err != nil {
			return secret{}, fmt.Errorf("%s's %s parameter %q isn't a whole number", what, p.name, q.Get(p.name))
		}
		p.into(n)
	}
	if err := checkSettings(s, what); err != nil {
		return secret{}, err
	}
	return s, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
