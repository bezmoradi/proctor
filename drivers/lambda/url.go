package lambda

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/onejson"
)

const (
	urlDomain     = ".lambda-url.localhost"
	contentType   = "content-type"
	authorization = "authorization"
	cookieHeader  = "cookie"
)

type invokeArgs struct {
	Function string `json:"function"`
	Event    any    `json:"event"`
}

type urlArgs struct {
	Function string            `json:"function"`
	Method   string            `json:"method"`
	Path     string            `json:"path"`
	Query    map[string]string `json:"query"`
	Headers  map[string]string `json:"headers"`
	Body     json.RawMessage   `json:"body"`
	BodyText *string           `json:"body_text"`
}

func observes(method string) bool {
	return method == "" || method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

func destructive(method string) bool {
	return method == http.MethodPut || method == http.MethodPatch || method == http.MethodDelete
}

func sendsBody(method string) bool {
	return method != "" && method != http.MethodGet && method != http.MethodHead
}

func checkPath(p string) error {
	switch {
	case !strings.HasPrefix(p, "/"):
		return fmt.Errorf("path %q must start with /", p)
	case strings.HasPrefix(p, "//"):
		return fmt.Errorf("path %q can't start with //", p)
	case strings.ContainsAny(p, "?#\\ "):
		return fmt.Errorf("path %q can't hold ?, #, \\ or a space; give query parameters in query", p)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("path %q holds a control character", p)
		}
	}
	for seg := range strings.SplitSeq(p[1:], "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("path %q has a . or .. segment, which a Function URL never passes on", p)
		}
	}
	return nil
}

func domainOf(alias string) string {
	return strings.ReplaceAll(alias, "_", "-") + urlDomain
}

func (d *Driver) urlEvent(a urlArgs, cred *protocol.Credential) (map[string]any, error) {
	if err := checkPath(a.Path); err != nil {
		return nil, protocol.Errorf(protocol.CauseInvalidRequest, "%s: %v", ArgRule, err)
	}
	domain := domainOf(a.Function)
	agent := "proctor-driver-lambda/" + Version
	headers := map[string]any{
		"host":              domain,
		"user-agent":        agent,
		"x-forwarded-proto": "https",
		"x-forwarded-port":  "443",
		"x-forwarded-for":   "127.0.0.1",
	}
	for k, v := range a.Headers {
		headers[strings.ToLower(k)] = v
	}
	var cookies []any
	if c, ok := headers[cookieHeader].(string); ok {
		for part := range strings.SplitSeq(c, ";") {
			if part = strings.TrimSpace(part); part != "" {
				cookies = append(cookies, part)
			}
		}
		delete(headers, cookieHeader)
	}
	if cred != nil {
		if _, set := headers[authorization]; set {
			return nil, protocol.Errorf(protocol.CauseInvalidRequest, "%s: identity %q: headers also sets authorization; drop one of them", ArgRule, cred.Identity)
		}
		switch {
		case cred.Value == "":
			return nil, protocol.Errorf(protocol.CauseInvalidRequest, "identity %q: the credential is empty", cred.Identity)
		case strings.ContainsAny(cred.Value, "\r\n\x00"):
			return nil, protocol.Errorf(protocol.CauseInvalidRequest, "identity %q: the credential contains a line break or control character", cred.Identity)
		case cred.Scheme == protocol.SchemeBearer:
			headers[authorization] = "Bearer " + cred.Value
		case cred.Scheme == protocol.SchemeHeader:
			headers[authorization] = cred.Value
		default:
			return nil, protocol.Errorf(protocol.CauseInvalidRequest, "identity %q: unknown credential scheme %q", cred.Identity, cred.Scheme)
		}
	}
	q := url.Values{}
	params := map[string]any{}
	for _, k := range slices.Sorted(maps.Keys(a.Query)) {
		q.Add(k, a.Query[k])
		params[k] = a.Query[k]
	}
	id := requestID()
	at := d.now().UTC()
	ev := map[string]any{
		"version":         "2.0",
		"routeKey":        "$default",
		"rawPath":         a.Path,
		"rawQueryString":  q.Encode(),
		"headers":         headers,
		"isBase64Encoded": false,
		"requestContext": map[string]any{
			"accountId":    "anonymous",
			"apiId":        strings.TrimSuffix(domain, urlDomain),
			"domainName":   domain,
			"domainPrefix": strings.TrimSuffix(domain, urlDomain),
			"http": map[string]any{
				"method":    a.Method,
				"path":      a.Path,
				"protocol":  "HTTP/1.1",
				"sourceIp":  "127.0.0.1",
				"userAgent": headers["user-agent"],
			},
			"requestId": id,
			"routeKey":  "$default",
			"stage":     "$default",
			"time":      at.Format("02/Jan/2006:15:04:05 -0700"),
			"timeEpoch": at.UnixMilli(),
		},
	}
	if len(params) > 0 {
		ev["queryStringParameters"] = params
	}
	if len(cookies) > 0 {
		ev["cookies"] = cookies
	}
	switch {
	case len(a.Body) > 0:
		ev["body"] = string(a.Body)
		if _, set := headers[contentType]; !set {
			headers[contentType] = "application/json"
		}
	case a.BodyText != nil:
		ev["body"] = *a.BodyText
	}
	return ev, nil
}

func urlResponse(inv invocation, method string) (map[string]any, error) {
	fact := map[string]any{"headers": map[string]any{}}
	if inv.err != nil {
		fact["status"] = http.StatusBadGateway
		fact["error"] = inv.err
		return fact, nil
	}
	obj, isObject := inv.value.(map[string]any)
	_, explicit := obj["statusCode"]
	if !inv.json || !isObject || !explicit {
		fact["status"] = http.StatusOK
		if !inv.json {
			fact["headers"] = map[string]any{contentType: "text/plain"}
			if method != http.MethodHead {
				fact["body_text"] = string(inv.raw)
			}
			return fact, nil
		}
		fact["headers"] = map[string]any{contentType: "application/json"}
		if method != http.MethodHead {
			fact["body"] = inv.value
		}
		return fact, nil
	}
	code, isNumber := obj["statusCode"].(json.Number)
	status, err := code.Int64()
	if !isNumber || err != nil || status < 100 || status > 599 {
		return nil, protocol.Errorf(protocol.CauseUnsupportedResult, "the function answered statusCode %s, which isn't an HTTP status from 100 to 599", show(obj["statusCode"]))
	}
	fact["status"] = status
	headers := map[string]any{}
	if raw, has := obj["headers"]; has && raw != nil {
		h, ok := raw.(map[string]any)
		if !ok {
			return nil, protocol.Errorf(protocol.CauseUnsupportedResult, "the function answered headers %s, which isn't an object of header names and values", show(raw))
		}
		for _, k := range slices.Sorted(maps.Keys(h)) {
			v := h[k]
			var text string
			switch x := v.(type) {
			case string:
				text = x
			case json.Number:
				text = x.String()
			case bool:
				text = fmt.Sprint(x)
			default:
				return nil, protocol.Errorf(protocol.CauseUnsupportedResult, "the function answered header %s as %s, which isn't text", k, show(v))
			}
			name := strings.ToLower(k)
			if prev, dup := headers[name].(string); dup {
				text = prev + ", " + text
			}
			headers[name] = text
		}
	}
	fact["headers"] = headers
	if raw, has := obj["cookies"]; has && raw != nil {
		list, ok := raw.([]any)
		if !ok {
			return nil, protocol.Errorf(protocol.CauseUnsupportedResult, "the function answered cookies %s, which isn't a list of texts", show(raw))
		}
		for _, c := range list {
			if _, isText := c.(string); !isText {
				return nil, protocol.Errorf(protocol.CauseUnsupportedResult, "the function answered cookie %s, which isn't text", show(c))
			}
		}
		fact["cookies"] = list
	}
	if method == http.MethodHead {
		return fact, nil
	}
	var body string
	switch b := obj["body"].(type) {
	case nil:
	case string:
		body = b
	default:
		return nil, protocol.Errorf(protocol.CauseUnsupportedResult, "the function answered a body of %s; a Function URL response's body is text, so write JSON as a string, such as JSON.stringify(...)", show(b))
	}
	if b64, _ := obj["isBase64Encoded"].(bool); b64 {
		dec, err := base64.StdEncoding.DecodeString(body)
		if err != nil {
			return nil, protocol.Errorf(protocol.CauseUnsupportedResult, "the function's body is marked isBase64Encoded but isn't base64: %v", err)
		}
		body = string(dec)
	}
	if body == "" {
		return fact, nil
	}
	v, reason, _ := onejson.DecodeStrict([]byte(body))
	ct, _ := headers[contentType].(string)
	switch {
	case reason == "":
		fact["body"] = v
	case strings.Contains(strings.ToLower(ct), "json"):
		fact["body_text"] = body
		fact["body_invalid"] = reason
	default:
		fact["body_text"] = body
	}
	return fact, nil
}

func requestID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}
