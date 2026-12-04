package simoidc

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
)

const KeyBits = 2048

type Signer struct {
	key *rsa.PrivateKey
	Kid string
}

func NewSigner() (*Signer, error) {
	key, err := rsa.GenerateKey(rand.Reader, KeyBits)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(key.N.Bytes())
	return &Signer{key: key, Kid: hex.EncodeToString(sum[:8])}, nil
}

var b64 = base64.RawURLEncoding

func compact(v any) ([]byte, error) {
	buf := &bytes.Buffer{}
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func (s *Signer) Sign(typ string, claims map[string]any) (string, error) {
	header, err := compact(map[string]any{"alg": "RS256", "kid": s.Kid, "typ": typ})
	if err != nil {
		return "", err
	}
	payload, err := compact(claims)
	if err != nil {
		return "", err
	}
	input := b64.EncodeToString(header) + "." + b64.EncodeToString(payload)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return input + "." + b64.EncodeToString(sig), nil
}

func (s *Signer) Verify(token string) (map[string]any, string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, "", errors.New("it is not a signed JWT")
	}
	hb, err := b64.DecodeString(parts[0])
	if err != nil {
		return nil, "", errors.New("its header is not base64url")
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
		Typ string `json:"typ"`
	}
	if err := json.Unmarshal(hb, &header); err != nil {
		return nil, "", errors.New("its header is not JSON")
	}
	if header.Alg != "RS256" || header.Kid != s.Kid {
		return nil, "", errors.New("the sim didn't sign it")
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil {
		return nil, "", errors.New("its signature is not base64url")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&s.key.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
		return nil, "", errors.New("its signature doesn't verify against the sim's key")
	}
	pb, err := b64.DecodeString(parts[1])
	if err != nil {
		return nil, "", errors.New("its payload is not base64url")
	}
	dec := json.NewDecoder(bytes.NewReader(pb))
	dec.UseNumber()
	var claims map[string]any
	if err := dec.Decode(&claims); err != nil {
		return nil, "", errors.New("its payload is not a JSON object")
	}
	return claims, header.Typ, nil
}

func (s *Signer) JWKS() map[string]any {
	e := big.NewInt(int64(s.key.E)).Bytes()
	return map[string]any{"keys": []any{map[string]any{
		"kty": "RSA",
		"use": "sig",
		"alg": "RS256",
		"kid": s.Kid,
		"n":   b64.EncodeToString(s.key.N.Bytes()),
		"e":   b64.EncodeToString(e),
	}}}
}

func HalfHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return b64.EncodeToString(sum[:len(sum)/2])
}

func S256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return b64.EncodeToString(sum[:])
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b64.EncodeToString(b)
}

func randomID(prefix string) string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func tokenKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
