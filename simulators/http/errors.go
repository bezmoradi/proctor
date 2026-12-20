package simhttp

import (
	"fmt"
	"slices"
	"strings"
)

type providerError struct {
	kind    string
	status  int
	errType string
	message string
	code    string
}

const requestIDTemplate = "req_sim_{{seq}}"

var providerErrors = map[string]providerError{
	"anthropic.overloaded":                      {kind: KindAnthropic, status: 529, errType: "overloaded_error", message: "Overloaded"},
	"anthropic.not_found":                       {kind: KindAnthropic, status: 404, errType: "not_found_error", message: "The requested resource could not be found."},
	"anthropic.prefill_not_supported":           {kind: KindAnthropic, status: 400, errType: "invalid_request_error", message: "This model does not support assistant message prefill. The conversation must end with a user message."},
	"anthropic.extended_thinking_not_supported": {kind: KindAnthropic, status: 400, errType: "invalid_request_error", message: `"thinking.type.enabled" is not supported for this model. Use "thinking.type.adaptive" and "output_config.effort" to control thinking behavior.`},
	"anthropic.enforced_spend_limit_reached":    {kind: KindAnthropic, status: 429, errType: "rate_limit_error", message: "You have reached your API usage limits: your organization has crossed its monthly API usage threshold, set based on your organization's API tier. You will regain access on 2026-09-01 at 00:00 UTC.", code: "enforced_spend_limit_reached"},
}

func providerErrorNames() string {
	names := make([]string, 0, len(providerErrors))
	for name := range providerErrors {
		names = append(names, name)
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}

func (r *Route) useProviderError(name string, base *Route) error {
	e, ok := providerErrors[name]
	if !ok {
		return fmt.Errorf("%q is no error of the catalog: %s", name, providerErrorNames())
	}
	for _, part := range [][2]string{{"match", base.matchKind()}, {"validate", base.validate}} {
		if part[1] != "" && part[1] != e.kind {
			return fmt.Errorf("%s is an error of the %s API, and the route's %s is %s", name, e.kind, part[0], part[1])
		}
	}
	body := map[string]any{"type": e.errType, "message": e.message}
	if e.code != "" {
		body["details"] = map[string]any{"error_code": e.code}
	}
	r.status, r.errorKind = e.status, e.kind
	r.json, r.hasJSON = map[string]any{"type": "error", "error": body, "request_id": requestIDTemplate}, true
	r.header = append(r.header, [2]string{"request-id", requestIDTemplate})
	return nil
}
