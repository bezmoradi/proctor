package runner

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/refs"
	"proctor/internal/expr"
	"proctor/internal/model"
)

func secretArgProblems(do string, with any, allowed []string, repository bool, said []model.Problem) []model.Problem {
	var out []model.Problem
	reported := map[string]bool{}
	driverSaid := func(at, name string) bool {
		full := "$.with" + strings.TrimPrefix(at, "$")
		for _, p := range said {
			covers := p.Path == "" || p.Path == "$.with" || full == p.Path || strings.HasPrefix(full, p.Path+".") || strings.HasPrefix(full, p.Path+"[")
			if covers && strings.Contains(p.Message, "${"+name+"}") {
				return true
			}
		}
		return false
	}
	refuse := func(at, name, why string) {
		if reported[at+"\x00"+name] || driverSaid(at, name) {
			return
		}
		reported[at+"\x00"+name] = true
		out = append(out, model.Problem{Rule: "AUTH-07", Path: "with" + strings.TrimPrefix(at, "$"), Message: fmt.Sprintf("${%s} can't be sent here: %s", name, why)})
	}
	where := func() string {
		if len(allowed) == 0 {
			if repository {
				return fmt.Sprintf("%s takes a secret in no argument; its driver marks the arguments that take one in secret_args, or reads a secret from the binding's drivers.<name>.<key>_env", do)
			}
			return fmt.Sprintf("%s takes a secret in no argument; a declared secret may stand in a browser.fill's value, a desktop.type's or desktop.set_clipboard's text, a grpc.call's metadata, message or messages, an http.request's or http.burst's headers or body or an http.open's headers, a kafka.produce's value or headers, a lambda.invoke's event, a lambda.url's headers or body, an mcp.call_tool's arguments, an mcp.connect's headers, an mcp.request's params, a rabbitmq.publish's body or properties.headers, a totp.code's seed or uri, or a ws.connect's headers or a ws.send's json or text", do)
		}
		shown := make([]string, len(allowed))
		for i, a := range allowed {
			shown[i] = "with" + strings.TrimPrefix(a, "$")
		}
		return fmt.Sprintf("%s takes a secret only in %s, so move it there", do, strings.Join(shown, ", "))
	}
	covered := func(at string) bool {
		for _, a := range allowed {
			if at == a || strings.HasPrefix(at, a+".") || strings.HasPrefix(at, a+"[") {
				return true
			}
		}
		return false
	}
	text := func(at, s string, key bool) {
		names, _ := refs.Names(s)
		for _, n := range names {
			switch {
			case !refs.ValidSecret(n):
			case key:
				refuse(at, n, "a key of with can't hold a secret, since keys are shown as written; put it in a value")
			case !covered(at):
				refuse(at, n, where())
			}
		}
	}
	var walk func(at string, v any)
	walk = func(at string, v any) {
		switch x := v.(type) {
		case string:
			text(at, x, false)
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(x)) {
				child := expr.Child(at, k)
				text(child, k, true)
				walk(child, x[k])
			}
		case []any:
			for i, e := range x {
				walk(fmt.Sprintf("%s[%d]", at, i), e)
			}
		}
	}
	walk("$", with)
	return out
}
