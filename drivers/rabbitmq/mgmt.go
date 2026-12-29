package rabbitmq

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/plural"
	"github.com/bezmoradi/proctor/protocol/urlport"
)

const maxMgmtBody = 4 << 20

type management struct {
	raw      string
	base     string
	host     string
	user     string
	password string
	tls      *tls.Config
}

func parseManagement(raw string) (*management, string) {
	if raw == "" {
		return nil, "is empty"
	}
	if strings.ContainsFunc(raw, unicode.IsSpace) || strings.ContainsFunc(raw, unicode.IsControl) {
		return nil, "holds a space or a control character"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, "isn't a valid URL; percent-encode a reserved character, such as @, : or /, in the user name or password"
	}
	switch {
	case u.Scheme != "http" && u.Scheme != "https":
		return nil, "must start with http:// or https://"
	case u.Opaque != "" || u.Host == "" || u.Hostname() == "":
		return nil, "must name a host, as http://<user>:<password>@<host>:15672"
	case urlport.Check(u) != nil:
		return nil, "has an invalid " + urlport.Check(u).Error()
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return nil, "can't hold query parameters or a fragment"
	case u.User == nil || u.User.Username() == "":
		return nil, "must name a user, as http://<user>:<password>@<host>:15672, a user with RabbitMQ's monitoring tag"
	}
	pw, hasPW := u.User.Password()
	if !hasPW || pw == "" {
		return nil, "must hold the user's password"
	}
	m := &management{raw: raw, host: u.Host, user: u.User.Username(), password: pw}
	if u.Scheme == "https" {
		m.tls = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: u.Hostname()}
	}
	u.User = nil
	m.base = strings.TrimSuffix(u.String(), "/")
	return m, ""
}

func (m *management) where() string {
	scheme := "http"
	if m.tls != nil {
		scheme = "https"
	}
	return scheme + "://" + m.host
}

type mgmtError struct {
	status int
	reason string
}

func (e *mgmtError) Error() string {
	return fmt.Sprintf("the management API answered %d %s", e.status, e.reason)
}

func (m *management) get(ctx context.Context, path, user, password string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.base+path, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(user, password)
	req.Header.Set("Accept", "application/json")
	tr := &http.Transport{
		Proxy:               nil,
		DialContext:         (&net.Dialer{Timeout: DialTimeout}).DialContext,
		TLSHandshakeTimeout: DialTimeout,
		DisableKeepAlives:   true,
	}
	if m.tls != nil {
		tr.TLSClientConfig = m.tls.Clone()
	}
	cl := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cl.Do(req)
	if err != nil {
		if ue, ok := errors.AsType[*url.Error](err); ok {
			return ue.Err
		}
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMgmtBody+1))
	if err != nil {
		return err
	}
	if len(body) > maxMgmtBody {
		return fmt.Errorf("the management API's answer is larger than %d bytes", maxMgmtBody)
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal(body, &e)
		reason := e.Reason
		if reason == "" {
			reason = http.StatusText(resp.StatusCode)
		}
		return &mgmtError{status: resp.StatusCode, reason: reason}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("the management API's answer isn't the JSON it documents: %v", err)
	}
	return nil
}

func (b *binding) mgmtClassify(ctx context.Context, err error, what string) *protocol.Error {
	var me *mgmtError
	var ne net.Error
	var verify *tls.CertificateVerificationError
	switch {
	case errors.As(err, &me):
		reason := cut(b.scrub(me.reason), 200)
		if me.status == http.StatusUnauthorized {
			return protocol.Lastingf(protocol.CauseUnreachable, "%s: the management API at %s refused the user name and password in management_url_env (401 %s)", what, b.mgmt.where(), reason)
		}
		return protocol.Errorf(protocol.CauseQueryError, "%s: the management API answered %d %s", what, me.status, reason)
	case errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil || (errors.As(err, &ne) && ne.Timeout()):
		return protocol.Errorf(protocol.CauseTimeout, "%s: the management API at %s didn't answer in time", what, b.mgmt.where())
	case errors.As(err, &verify):
		return protocol.Lastingf(protocol.CauseUnreachable, "%s: the management API's TLS certificate isn't trusted (set ca_bundle to the CA that signed it)", what)
	}
	return protocol.Errorf(protocol.CauseUnreachable, "%s: the management API at %s: %s", what, b.mgmt.where(), b.scrub(err.Error()))
}

func (b *binding) queuePath(q string) string {
	return "/api/queues/" + url.PathEscape(b.vhost) + "/" + url.PathEscape(q)
}

func (b *binding) totalsPath(q string) string {
	return b.queuePath(q) + "?disable_stats=true&enable_queue_totals=true"
}

type queueInfo struct {
	Name          string `json:"name"`
	Type          string `json:"type"`
	State         string `json:"state"`
	Consumers     *int64 `json:"consumers"`
	Messages      *int64 `json:"messages"`
	MessagesReady *int64 `json:"messages_ready"`
	MessagesUnack *int64 `json:"messages_unacknowledged"`
}

func (b *binding) noManagement(what string) *protocol.Error {
	return protocol.Lastingf(protocol.CauseNotConfigured, "%s: the binding has no management_url_env, the variable that holds the management API's URL with a monitoring user, such as http://<user>:<password>@127.0.0.1:15672 (%s)", what, ruleBinding)
}

func (d *Driver) readyQueues(ctx context.Context) (protocol.ReadyResult, bool) {
	if len(d.pol.observeQ) == 0 {
		return protocol.ReadyResult{}, false
	}
	if d.conn.mgmt == nil {
		e := d.conn.noManagement("the policy's " + keyObserveQ)
		return protocol.ReadyResult{Detail: e.Message, Lasting: true}, true
	}
	var missing []string
	for _, q := range d.pol.observeQ {
		var info queueInfo
		err := d.conn.mgmt.get(ctx, d.conn.totalsPath(q), d.conn.mgmt.user, d.conn.mgmt.password, &info)
		var me *mgmtError
		if errors.As(err, &me) && me.status == http.StatusNotFound {
			missing = append(missing, q)
			continue
		}
		if err != nil {
			e := d.conn.mgmtClassify(ctx, err, "reading queue "+q)
			return protocol.ReadyResult{Detail: e.Message, Lasting: e.Data.Lasting}, true
		}
	}
	if len(missing) > 0 {
		return protocol.ReadyResult{Detail: fmt.Sprintf("the management API at %s doesn't show %s %s in vhost %s yet; the driver waits for the application or the environment to declare %s. If %s exists, user %s can't see the vhost: give it the monitoring tag and access with no permissions, rabbitmqctl set_permissions -p %s %s '^$' '^$' '^$'", d.conn.mgmt.where(), plural.Word(len(missing), "queue", "queues"), strings.Join(missing, ", "), d.conn.vhost, plural.Word(len(missing), "it", "them"), plural.Word(len(missing), "it", "one"), d.conn.mgmt.user, shellQuote(d.conn.vhost), shellQuote(d.conn.mgmt.user))}, true
	}
	return protocol.ReadyResult{}, false
}

func (d *Driver) queue(ctx context.Context, p protocol.CallParams, start time.Time) (protocol.CallResult, error) {
	var a struct {
		Queue string `json:"queue"`
	}
	if err := protocol.Decode(p.Args, &a); err != nil {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "queue: %v", err)
	}
	if !slices.Contains(d.pol.observeQ, a.Queue) {
		return protocol.CallResult{}, protocol.Lastingf(protocol.CauseInvalidRequest, "queue %q isn't in the policy's %s (%s), so nothing is read (%s)", a.Queue, keyObserveQ, listText(d.pol.observeQ), rulePolicy)
	}
	what := "read queue " + a.Queue + " in vhost " + d.conn.vhost
	if d.conn.mgmt == nil {
		return protocol.CallResult{}, d.conn.noManagement(what)
	}
	var info, stats queueInfo
	for _, read := range []struct {
		path string
		into *queueInfo
	}{{d.conn.totalsPath(a.Queue), &info}, {d.conn.queuePath(a.Queue), &stats}} {
		if err := d.conn.mgmt.get(ctx, read.path, d.conn.mgmt.user, d.conn.mgmt.password, read.into); err != nil {
			var me *mgmtError
			if errors.As(err, &me) && me.status == http.StatusNotFound {
				return protocol.CallResult{}, protocol.Errorf(protocol.CauseQueryError, "%s: the management API at %s answered 404: the queue doesn't exist, or user %s has no access to the vhost", what, d.conn.mgmt.where(), d.conn.mgmt.user)
			}
			return protocol.CallResult{}, d.conn.mgmtClassify(ctx, err, what)
		}
	}
	info.Consumers = stats.Consumers
	fact := map[string]any{"queue": a.Queue}
	var parts []string
	if info.Type != "" {
		fact["type"] = info.Type
	}
	if info.State != "" {
		fact["state"] = info.State
		parts = append(parts, info.State)
	}
	for _, n := range []struct {
		key string
		v   *int64
	}{{"messages", info.Messages}, {"messages_ready", info.MessagesReady}, {"messages_unacknowledged", info.MessagesUnack}, {"consumers", info.Consumers}} {
		if n.v != nil && *n.v >= 0 {
			fact[n.key] = *n.v
			parts = append(parts, fmt.Sprintf("%s %d", n.key, *n.v))
		}
	}
	if info.Messages == nil {
		parts = append(parts, "no current message counts (the management API gave no queue totals)")
	}
	if info.Consumers == nil {
		parts = append(parts, "no consumer count yet (RabbitMQ hasn't published the queue's statistics)")
	}
	return protocol.CallResult{Fact: fact, Evidence: protocol.Evidence{
		Summary:        fmt.Sprintf("%s through the management API at %s -> %s", what, d.conn.mgmt.where(), strings.Join(parts, ", ")),
		RequestExcerpt: "GET " + d.conn.totalsPath(a.Queue) + "\nGET " + d.conn.queuePath(a.Queue),
		DurationMS:     time.Since(start).Milliseconds(),
	}}, nil
}

type whoami struct {
	Name string `json:"name"`
	Tags any    `json:"tags"`
}

func (w whoami) tags() []string {
	switch t := w.Tags.(type) {
	case string:
		if t == "" {
			return nil
		}
		return strings.Split(t, ",")
	case []any:
		var out []string
		for _, x := range t {
			if s, ok := x.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
