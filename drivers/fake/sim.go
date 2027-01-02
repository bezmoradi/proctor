package fake

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/cabundle"
	"github.com/bezmoradi/proctor/protocol/duration"
	"github.com/bezmoradi/proctor/protocol/fakerec"
	"github.com/bezmoradi/proctor/protocol/simwait"
)

const (
	RoutesPath   = "/__proctor/routes"
	ReceivedPath = fakerec.ReceivedPath
	FaultsPath   = "/__proctor/faults"
	ScriptsPath  = "/__proctor/scripts"
	LoginsPath   = "/__proctor/logins"
	SeedsPath    = "/__proctor/seeds"
	MaxResponse  = 15 << 20
)

type simRoutes struct {
	Sim     *string            `json:"sim"`
	Mode    string             `json:"mode"`
	Version string             `json:"version"`
	SHA256  string             `json:"sha256"`
	Files   *map[string]string `json:"files"`
	Routes  []struct {
		ID     string `json:"id"`
		Method string `json:"method"`
		Path   string `json:"path"`
	} `json:"routes"`
	Servers []struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	} `json:"servers"`
	Methods    []string          `json:"methods"`
	Issuer     string            `json:"issuer"`
	Clients    []string          `json:"clients"`
	Users      []json.RawMessage `json:"users"`
	Listeners  map[string]string `json:"listeners"`
	Identities []string          `json:"identities"`
}

func (s simRoutes) routeIDs() []string {
	ids := make([]string, len(s.Routes))
	for i, r := range s.Routes {
		ids[i] = r.ID
	}
	return ids
}

func (s simRoutes) serverIDs() []string {
	ids := make([]string, len(s.Servers))
	for i, r := range s.Servers {
		ids[i] = r.ID
	}
	return ids
}

func (s simRoutes) userNames() []string {
	var out []string
	for _, raw := range s.Users {
		var name string
		if json.Unmarshal(raw, &name) == nil {
			out = append(out, name)
			continue
		}
		var u struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &u) == nil {
			out = append(out, u.Name)
		}
	}
	return out
}

func (d *Driver) simName() string {
	return SimName + " " + d.mode
}

func (d *Driver) routes(ctx context.Context) (simRoutes, error) {
	status, body, err := d.do(ctx, http.MethodGet, RoutesPath, nil)
	if err != nil {
		return simRoutes{}, err
	}
	if status == http.StatusBadRequest && bytes.Contains(body, []byte("HTTP request to an HTTPS server")) {
		return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered 400: the endpoint serves HTTPS, and the binding's endpoint is http://; write it as https:// and give the sim's CA (its --ca-out file) as ca_bundle", RoutesPath)
	}
	if status != http.StatusOK {
		e := protocol.Errorf(protocol.CauseUnreadableResponse, "GET %s answered %d; the endpoint must be %s", RoutesPath, status, d.simName())
		e.Data.Lasting = status == http.StatusNotFound
		return simRoutes{}, e
	}
	var rs simRoutes
	if err := json.Unmarshal(body, &rs); err != nil || rs.Sim == nil {
		return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s didn't answer with %s's description; the endpoint must be %s", RoutesPath, SimName, d.simName())
	}
	switch {
	case *rs.Sim != SimName:
		return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered as %q, and this fake reads %s; point the endpoint at %s", RoutesPath, *rs.Sim, d.simName(), d.simName())
	case rs.Mode == "otel":
		return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered as %s otel, the telemetry receiver, and driver mode is %s; read it with a driver declared as official: otel, or point the endpoint at a %s", RoutesPath, SimName, d.mode, d.simName())
	case rs.Mode != d.mode:
		return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered as %s %s, and driver mode is %s; point the endpoint at a %s, or set the driver's policy mode to %s", RoutesPath, SimName, orNone(rs.Mode), d.mode, d.simName(), orNone(rs.Mode))
	case d.mode == ModeMCP && rs.Servers == nil:
		return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered as %s without its servers; start the %s of this release", RoutesPath, d.simName(), SimName)
	case d.mode == ModeGRPC && rs.Methods == nil:
		return simRoutes{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "GET %s answered as %s without its methods; start the %s of this release", RoutesPath, d.simName(), SimName)
	}
	return rs, nil
}

func (d *Driver) do(ctx context.Context, method, path string, payload []byte) (int, []byte, error) {
	what := method + " " + strings.SplitN(path, "?", 2)[0]
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	if ctx.Err() != nil {
		return 0, nil, protocol.Errorf(protocol.CauseTimeout, "%s wasn't sent, since this call was already over", what)
	}
	var at simwait.Request
	req, err := http.NewRequestWithContext(at.Watch(ctx), method, d.controlOrigin()+path, rd)
	if err != nil {
		return 0, nil, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %v", what, err)
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return 0, nil, d.requestError(ctx, what, &at, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponse+1))
	if err != nil {
		return 0, nil, d.requestError(ctx, what, &at, err)
	}
	if len(body) > MaxResponse {
		return 0, nil, protocol.Errorf(protocol.CauseResponseTooLarge, "%s returned more than %d bytes", what, MaxResponse)
	}
	return resp.StatusCode, body, nil
}

func (d *Driver) controlOrigin() string {
	return d.base.Scheme + "://" + d.base.Host + strings.TrimSuffix(d.base.EscapedPath(), "/")
}

func (d *Driver) requestError(ctx context.Context, what string, at *simwait.Request, err error) *protocol.Error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return protocol.Errorf(protocol.CauseTimeout, "%s was cancelled: %s", what, at.Reached())
	}
	if ctx.Err() != nil || simwait.TimedOut(err) {
		sim := simwait.Simulator{Client: d.client, Origin: d.controlOrigin(), Path: RoutesPath}
		return protocol.Errorf(protocol.CauseTimeout, "%s timed out: %s", what, sim.Silence(at))
	}
	if ue, ok := errors.AsType[*url.Error](err); ok {
		err = ue.Err
	}
	var rh tls.RecordHeaderError
	advice := cabundle.Advice(err, "give the CA that signs the sim's certificate (its --ca-out file) as ca_bundle", "endpoint")
	switch {
	case strings.Contains(err.Error(), "server gave HTTP response to HTTPS client"):
		return protocol.Lastingf(protocol.CauseUnreachable, "%s failed: the endpoint answered plain HTTP, and the binding's endpoint is https://, so it isn't %s serving TLS; write it as http://, or start the sim with --tls-name or --cert", what, d.simName())
	case errors.As(err, &rh):
		return protocol.Lastingf(protocol.CauseUnreachable, "%s failed: the endpoint doesn't speak TLS (%v), so it isn't %s serving HTTPS; check the endpoint's port and scheme", what, err, d.simName())
	case advice != "":
		return protocol.Lastingf(protocol.CauseUnreachable, "%s failed: %v; %s", what, err, advice)
	case strings.Contains(err.Error(), "malformed HTTP"):
		return protocol.Lastingf(protocol.CauseUnreachable, "%s failed: the endpoint doesn't answer HTTP (%v), so it isn't %s; if it serves HTTPS, write the endpoint as https://", what, err, d.simName())
	}
	return protocol.Errorf(protocol.CauseUnreachable, "%s failed: %v", what, err)
}

type simError struct {
	Error   string         `json:"error"`
	Code    string         `json:"code"`
	Fault   map[string]any `json:"fault"`
	Script  map[string]any `json:"script"`
	Login   map[string]any `json:"login"`
	Seed    map[string]any `json:"seed"`
	Control map[string]any `json:"control"`
}

func (e simError) active() map[string]any {
	for _, m := range []map[string]any{e.Fault, e.Script, e.Login, e.Seed, e.Control} {
		if m != nil {
			return m
		}
	}
	return nil
}

func readSimError(body []byte) simError {
	var e simError
	_ = json.Unmarshal(body, &e)
	return e
}

type control struct {
	op      string
	path    string
	noun    string
	target  func(out map[string]any) string
	unknown []string
	advice  string
	unasked bool
	summary func(c controlResult) string
}

type controlResult struct {
	id        string
	target    string
	expiresAt string
	lastSeq   uint64
}

func (d *Driver) post(ctx context.Context, c control, req any, want string) (protocol.CallResult, error) {
	start := time.Now()
	payload, err := json.Marshal(req)
	if err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %v", c.op, err)
	}
	status, body, err := d.do(ctx, http.MethodPost, c.path, payload)
	if err != nil {
		return protocol.CallResult{}, err
	}
	se := readSimError(body)
	switch {
	case status == http.StatusConflict && se.active() != nil:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %s", RuleOverlap, d.overlap(c, want, se.active()))
	case status == http.StatusNotFound && slices.Contains(c.unknown, se.Code):
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: %s; %s", RuleUnknown, se.Error, c.advice)
	case status == http.StatusNotFound:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseUnreadableResponse, "POST %s answered 404; the endpoint must be %s", c.path, d.simName())
	case status == http.StatusBadRequest:
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "%s: the sim refused the %s: %s", RuleArgs, c.noun, se.Error)
	case status != http.StatusCreated:
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "POST %s answered %d: %s", c.path, status, se.Error)
	}
	var out map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "POST %s: the answer is not a %s from %s", c.path, c.noun, d.simName())
	}
	id, _ := out["id"].(string)
	last, lerr := fakerec.AfterValue(out["last_seq"])
	if id == "" || out["last_seq"] == nil || lerr != nil {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "POST %s: the answer is not a %s from %s", c.path, c.noun, d.simName())
	}
	res := controlResult{id: id, target: c.target(out), lastSeq: last}
	res.expiresAt, _ = out["expires_at"].(string)
	d.open[id] = opened{path: c.path, what: res.target, unasked: c.unasked, answers: c.op == OpRespond, since: last}
	excerpt := string(payload)
	if len(excerpt) > 4000 {
		excerpt = excerpt[:4000] + "..."
	}
	return protocol.CallResult{
		Fact:   map[string]any{"id": res.id, "target": res.target, "active": true, "expires_at": res.expiresAt, "last_seq": res.lastSeq},
		Handle: id,
		Evidence: protocol.Evidence{
			Summary:        c.summary(res),
			RequestExcerpt: "POST " + c.path + "\n" + excerpt,
			DurationMS:     time.Since(start).Milliseconds(),
		},
	}, nil
}

func (d *Driver) overlap(c control, want string, active map[string]any) string {
	noun := c.noun
	if c.path == FaultsPath {
		noun = "fault"
		if active["answers"] != nil {
			noun = "answers"
		}
	}
	id, _ := active["id"].(string)
	on := controlled(active)
	head := fmt.Sprintf("the %s on %s would overlap the active %s %s on %s", c.noun, want, noun, id, on)
	if o, known := d.open[id]; known && !o.left {
		fix := "set both in one step, let the earlier one be used up first (times, or answers without then: keep), or give each a scenario of its own"
		if c.path == ScriptsPath {
			fix = "set both in one step, or give each a scenario of its own"
		}
		return fmt.Sprintf("%s, which an earlier step of this scenario set and which lasts until the scenario ends or %v; %s", head, active["expires_at"], fix)
	}
	return fmt.Sprintf("%s, which expires at %v; this scenario didn't set it with this driver, so an earlier scenario or run left it behind or something else set it, and it blocks a new one until it expires or is deleted with DELETE %s/%s", head, active["expires_at"], c.path, id)
}

func controlled(active map[string]any) string {
	if target, ok := active["target"].(string); ok && target != "" {
		return target
	}
	for _, kind := range []string{"route", "server", "method", "client", "user"} {
		if name, ok := active[kind].(string); ok && name != "" {
			return kind + " " + name
		}
	}
	return "(unknown)"
}

func textOf(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func (d *Driver) deleteControl(ctx context.Context, o opened, id string) error {
	path := o.path
	status, body, err := d.do(ctx, http.MethodDelete, path+"/"+url.PathEscape(id), nil)
	if err != nil {
		return err
	}
	switch status {
	case http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		if strings.HasPrefix(readSimError(body).Code, "unknown_") {
			return nil
		}
	case http.StatusGone:
		if !o.unasked {
			return nil
		}
		return protocol.Lastingf(protocol.CauseInvalidRequest, "%s: what this scenario set on %s ended before the scenario did: it has no for, so it lasts %s, and %s; the sim went back to its usual answers from then on. Give it a for longer than the scenario takes, up to 1h", RuleExpired, o.what, duration.Format(DefaultFor), readSimError(body).Error)
	}
	return protocol.Errorf(protocol.CauseUnreadableResponse, "DELETE %s/%s answered %d: %s", path, id, status, readSimError(body).Error)
}
