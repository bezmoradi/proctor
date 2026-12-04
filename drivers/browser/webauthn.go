package browser

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/webauthn"
	"github.com/chromedp/chromedp"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/refs"
)

const maxUserHandle = 64

var transports = []string{"internal", "usb", "nfc", "ble", "hybrid"}

type authenticatorArgs struct {
	Transport        string `json:"transport"`
	ResidentKey      *bool  `json:"resident_key"`
	UserVerification *bool  `json:"user_verification"`
	UserVerified     *bool  `json:"user_verified"`
	Presence         *bool  `json:"presence"`
	Credential       *struct {
		RPID       string `json:"rp_id"`
		UserHandle string `json:"user_handle"`
	} `json:"credential"`
}

var addCredential = cdp.Command[map[string]any, cdp.Empty]{Method: webauthn.CommandAddCredential}

var getCredentials = cdp.Command[map[string]any, struct {
	Credentials []rawCredential `json:"credentials"`
}]{Method: webauthn.CommandGetCredentials}

type rawCredential struct {
	CredentialID         string  `json:"credentialId"`
	IsResidentCredential bool    `json:"isResidentCredential"`
	RPID                 string  `json:"rpId"`
	UserHandle           string  `json:"userHandle"`
	SignCount            float64 `json:"signCount"`
	UserName             string  `json:"userName"`
	UserDisplayName      string  `json:"userDisplayName"`
}

func on(b *bool) bool { return b == nil || *b }

func checkRPID(s string) error {
	if s == "" || len(s) > 253 || hasControl(s) || strings.ContainsAny(s, "/:?#@[] ") || strings.ToLower(s) != s {
		return fmt.Errorf("credential rp_id %q must be a host name in lower case, such as localhost or example.com, without a scheme or port", s)
	}
	return nil
}

func checkUserHandle(s string) error {
	switch {
	case s == "":
		return errors.New("credential user_handle is empty; give the user's id in the application, 1 to 64 bytes")
	case len(s) > maxUserHandle:
		return fmt.Errorf("credential user_handle is %d bytes; WebAuthn allows at most %d", len(s), maxUserHandle)
	}
	return nil
}

func authenticatorProblems(args map[string]any) []string {
	var out []string
	cred, has := args["credential"].(map[string]any)
	if !has {
		return nil
	}
	if rk, ok := args["resident_key"].(bool); ok && !rk {
		out = append(out, "a preloaded credential is discoverable, so it needs resident_key: true")
	}
	if s, ok := cred["rp_id"].(string); ok && !refs.Has(s) {
		if err := checkRPID(s); err != nil {
			out = append(out, err.Error())
		}
	}
	if s, ok := cred["user_handle"].(string); ok && !refs.Has(s) {
		if err := checkUserHandle(s); err != nil {
			out = append(out, err.Error())
		}
	}
	return out
}

func (d *Driver) authenticator(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	t, err := d.lookup(p.Handle)
	if err != nil {
		return protocol.CallResult{}, err
	}
	a := authenticatorArgs{Transport: "internal"}
	if p.Args != nil {
		if err := protocol.Decode(p.Args, &a); err != nil {
			return protocol.CallResult{}, invalid(OpAuthenticator, err)
		}
	}
	if !contains(transports, a.Transport) {
		return protocol.CallResult{}, invalid(OpAuthenticator, fmt.Errorf("transport %q must be one of %s", a.Transport, strings.Join(transports, ", ")))
	}
	rpID := d.base.Hostname()
	if c := a.Credential; c != nil {
		if c.RPID != "" {
			rpID = c.RPID
		}
		for _, err := range []error{checkRPID(rpID), checkUserHandle(c.UserHandle)} {
			if err != nil {
				return protocol.CallResult{}, invalid(OpAuthenticator, err)
			}
		}
		if !on(a.ResidentKey) {
			return protocol.CallResult{}, invalid(OpAuthenticator, errors.New("a preloaded credential is discoverable, so it needs resident_key: true"))
		}
	}
	what := fmt.Sprintf("authenticator on %s", p.Handle)
	t.mu.Lock()
	has := t.auth != ""
	t.mu.Unlock()
	if has {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: the handle has a virtual authenticator already; open another handle for another one", what)
	}
	start := time.Now()
	cctx, cancel := within(ctx, t.ctx)
	defer cancel()
	if _, err := chromedp.Call(cctx, webauthn.Enable, webauthn.EnableParams{}); err != nil {
		return protocol.CallResult{}, failed(cctx, what, err)
	}
	opts := &webauthn.VirtualAuthenticatorOptions{
		Protocol:                    webauthn.AuthenticatorProtocolCtap2,
		Transport:                   webauthn.AuthenticatorTransport(a.Transport),
		HasResidentKey:              on(a.ResidentKey),
		HasUserVerification:         on(a.UserVerification),
		IsUserVerified:              on(a.UserVerified),
		AutomaticPresenceSimulation: on(a.Presence),
	}
	res, err := chromedp.Call(cctx, webauthn.AddVirtualAuthenticator, webauthn.AddVirtualAuthenticatorParams{Options: opts})
	if err != nil {
		return protocol.CallResult{}, failed(cctx, what, err)
	}
	fact := map[string]any{
		"transport":         a.Transport,
		"resident_key":      opts.HasResidentKey,
		"user_verification": opts.HasUserVerification,
		"user_verified":     opts.IsUserVerified,
		"presence":          opts.AutomaticPresenceSimulation,
	}
	summary := fmt.Sprintf("%s: a virtual %s authenticator (resident keys %t, user verification %t, verifies %t, presence %t)", what, a.Transport, opts.HasResidentKey, opts.HasUserVerification, opts.IsUserVerified, opts.AutomaticPresenceSimulation)
	if c := a.Credential; c != nil {
		id, err := preload(cctx, res.AuthenticatorID, rpID, c.UserHandle)
		if err != nil {
			_, _ = chromedp.Call(cctx, webauthn.RemoveVirtualAuthenticator, webauthn.RemoveVirtualAuthenticatorParams(res))
			return protocol.CallResult{}, failed(cctx, what+": adding the credential", err)
		}
		fact["credential_id"] = id
		summary += fmt.Sprintf(", holding a credential for %s", rpID)
	}
	t.mu.Lock()
	t.auth = res.AuthenticatorID
	t.mu.Unlock()
	return protocol.CallResult{
		Fact: fact,
		Evidence: protocol.Evidence{
			Summary:         summary,
			RequestExcerpt:  fmt.Sprintf("add a virtual %s authenticator", a.Transport),
			ResponseExcerpt: excerpt(t.state(cctx).lines()),
			DurationMS:      time.Since(start).Milliseconds(),
		},
	}, nil
}

func preload(ctx context.Context, id webauthn.AuthenticatorID, rpID, userHandle string) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", err
	}
	_, err = chromedp.Call(ctx, addCredential, map[string]any{
		"authenticatorId": string(id),
		"credential": map[string]any{
			"credentialId":         base64.StdEncoding.EncodeToString(raw),
			"isResidentCredential": true,
			"rpId":                 rpID,
			"privateKey":           base64.StdEncoding.EncodeToString(der),
			"userHandle":           base64.StdEncoding.EncodeToString([]byte(userHandle)),
			"signCount":            0,
		},
	})
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func (d *Driver) credentials(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	t, err := d.lookup(p.Handle)
	if err != nil {
		return protocol.CallResult{}, err
	}
	what := fmt.Sprintf("credentials on %s", p.Handle)
	t.mu.Lock()
	id := t.auth
	t.mu.Unlock()
	if id == "" {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseInvalidRequest, "%s: the handle has no virtual authenticator; add one with %s.%s", what, Name, OpAuthenticator)
	}
	start := time.Now()
	cctx, cancel := within(ctx, t.ctx)
	defer cancel()
	res, err := chromedp.Call(cctx, getCredentials, map[string]any{"authenticatorId": string(id)})
	if err != nil {
		return protocol.CallResult{}, failed(cctx, what, err)
	}
	list := make([]any, 0, len(res.Credentials))
	var sb strings.Builder
	for _, c := range res.Credentials {
		credID, err1 := base64.StdEncoding.DecodeString(c.CredentialID)
		handle, err2 := base64.StdEncoding.DecodeString(c.UserHandle)
		if err1 != nil || err2 != nil {
			return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "%s: the browser gave a credential that isn't base64", what)
		}
		e := map[string]any{
			"credential_id": base64.RawURLEncoding.EncodeToString(credID),
			"rp_id":         c.RPID,
			"resident":      c.IsResidentCredential,
			"sign_count":    int64(c.SignCount),
			"user_handle":   base64.RawURLEncoding.EncodeToString(handle),
		}
		if len(handle) > 0 && utf8.Valid(handle) && !hasControl(string(handle)) {
			e["user_handle_text"] = t.scrub(string(handle))
		}
		if c.UserName != "" {
			e["user_name"] = t.scrub(c.UserName)
		}
		if c.UserDisplayName != "" {
			e["user_display_name"] = t.scrub(c.UserDisplayName)
		}
		list = append(list, e)
		fmt.Fprintf(&sb, "%s for %s, resident %t, sign count %d\n", e["credential_id"], c.RPID, c.IsResidentCredential, int64(c.SignCount))
	}
	return protocol.CallResult{
		Fact: map[string]any{"count": len(list), "credentials": list},
		Evidence: protocol.Evidence{
			Summary:         fmt.Sprintf("%s: %d credentials", what, len(list)),
			ResponseExcerpt: excerpt(sb.String()),
			DurationMS:      time.Since(start).Milliseconds(),
		},
	}, nil
}

func contains(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}
