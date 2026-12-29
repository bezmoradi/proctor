package rabbitmq

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/bezmoradi/proctor/protocol"
)

const (
	proofName     = "scoped_permissions"
	proofMonitor  = "monitoring_user"
	proveTimeout  = 8 * time.Second
	probeWait     = 2 * time.Second
	permConfigure = "configure"
	permWrite     = "write"
	permRead      = "read"
)

var broadTags = []string{"administrator", "policymaker"}

type probe struct {
	perm string
	name string
	run  func(context.Context, *amqp.Channel) error
}

type probeOutcome struct {
	refused, allowed, unknown []string
}

func randomName(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func publishProbe(exchange, key string) func(context.Context, *amqp.Channel) error {
	return func(ctx context.Context, ch *amqp.Channel) error {
		closes := ch.NotifyClose(make(chan *amqp.Error, 1))
		if err := ch.Confirm(false); err != nil {
			return err
		}
		conf, err := ch.PublishWithDeferredConfirmWithContext(ctx, exchange, key, false, false, amqp.Publishing{Body: []byte("proctor permission probe")})
		if err != nil {
			return err
		}
		select {
		case e, ok := <-closes:
			if ok && e != nil {
				return e
			}
			return amqp.ErrClosed
		case <-conf.Done():
		case <-ctx.Done():
			return ctx.Err()
		}
		if conf.Acked() {
			return nil
		}
		select {
		case e, ok := <-closes:
			if ok && e != nil {
				return e
			}
		case <-time.After(probeWait):
		}
		return errors.New("the broker nacked the probe")
	}
}

func getProbe(name string) func(context.Context, *amqp.Channel) error {
	return func(ctx context.Context, ch *amqp.Channel) error {
		_, _, err := ch.Get(name, false)
		return err
	}
}

func probesFor(pol policy) []probe {
	exchange := randomName("proctor-probe-")
	queue := randomName("proctor-probe-")
	own := randomName("amq.gen-proctor-probe-")
	key := randomName("proctor-probe-")
	out := []probe{{permConfigure, exchange, func(ctx context.Context, ch *amqp.Channel) error {
		return ch.ExchangeDelete(exchange, false, false)
	}}}
	if len(pol.bindX) == 0 {
		out = append(out, probe{permConfigure, own, func(ctx context.Context, ch *amqp.Channel) error {
			_, err := ch.QueueDelete(own, false, false, false)
			return err
		}})
	}
	out = append(out, probe{permWrite, exchange, publishProbe(exchange, key)})
	if !slices.Contains(pol.publishX, "amq.direct") {
		out = append(out, probe{permWrite, "amq.direct", publishProbe("amq.direct", key)})
	}
	if len(pol.publishQ) == 0 {
		out = append(out, probe{permWrite, DefaultName, publishProbe("", key)})
	}
	out = append(out, probe{permRead, queue, getProbe(queue)})
	for _, n := range []string{"amq.direct", TraceExchange} {
		if !slices.Contains(pol.bindX, n) {
			out = append(out, probe{permRead, n, getProbe(n)})
		}
	}
	if len(pol.bindX) == 0 {
		out = append(out, probe{permRead, own, getProbe(own)})
	}
	return out
}

func runProbes(ctx context.Context, c *amqp.Connection, probes []probe, scrub func(string) string) probeOutcome {
	var o probeOutcome
	for _, p := range probes {
		what := p.perm + " on " + p.name
		ch, err := c.Channel()
		if err != nil {
			o.unknown = append(o.unknown, what+" (opening a channel: "+scrub(err.Error())+")")
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, probeWait)
		err = await(pctx, ch, func() error { return p.run(pctx, ch) })
		cancel()
		closeQuietly(ch)
		switch code(err) {
		case amqp.AccessRefused:
			o.refused = append(o.refused, what)
		case 0, amqp.NotFound:
			o.allowed = append(o.allowed, what)
		default:
			o.unknown = append(o.unknown, what+" ("+scrub(err.Error())+")")
		}
	}
	return o
}

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	if d.conn == nil {
		return protocol.ProveResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the rabbitmq driver has no connection")
	}
	ctx, cancel := context.WithTimeout(ctx, proveTimeout)
	defer cancel()
	proofs := []protocol.Proof{d.proveScoped(ctx)}
	if d.conn.mgmt != nil {
		proofs = append(proofs, d.proveMonitor(ctx))
	}
	return protocol.ProveResult{Proofs: proofs}, nil
}

func (d *Driver) proveScoped(ctx context.Context) protocol.Proof {
	residual := fmt.Sprintf("AMQP gives a client no way to list its permissions, so a grant on a name the probes don't try isn't ruled out. The driver itself %s, and declares, binds, deletes or purges no other queue or exchange. Give user %s only: %s", d.reach(), d.conn.user, d.conn.grant)
	if len(d.pol.publishQ) > 0 {
		residual += fmt.Sprintf(". Write permission on amq.default lets the user publish to every queue of the vhost, not only %s, and RabbitMQ has no narrower grant for it", listText(d.pol.publishQ))
	}
	proof := func(status, detail string) protocol.Proof {
		return protocol.Proof{Name: proofName, Status: status, Detail: detail + ". " + residual + " (" + ruleProof + ")"}
	}
	c, err := d.connection(ctx)
	if err != nil {
		e := d.conn.classify(ctx, err, "connecting to "+d.conn.where())
		return proof(protocol.ProofUnproven, "the driver couldn't probe user "+d.conn.user+"'s permissions: "+e.Message)
	}
	o := runProbes(ctx, c, probesFor(d.pol), d.conn.scrub)
	var mgmtNote string
	var mgmtBad bool
	if d.conn.mgmt != nil {
		mgmtNote, mgmtBad = d.amqpUserTags(ctx)
	}
	switch {
	case len(o.allowed) > 0:
		return proof(protocol.ProofFailed, fmt.Sprintf("user %s in vhost %s holds more than the policy needs: RabbitMQ allowed %s, outside the policy (the probes are chosen so that one RabbitMQ allows creates, changes and delivers nothing)%s", d.conn.user, d.conn.vhost, strings.Join(o.allowed, ", "), mgmtNote))
	case mgmtBad:
		return proof(protocol.ProofFailed, fmt.Sprintf("RabbitMQ refused user %s %s%s", d.conn.user, strings.Join(o.refused, ", "), mgmtNote))
	case len(o.unknown) > 0:
		return proof(protocol.ProofUnproven, fmt.Sprintf("RabbitMQ refused user %s %s, but these probes didn't answer: %s%s", d.conn.user, listText(o.refused), strings.Join(o.unknown, ", "), mgmtNote))
	}
	return proof(protocol.ProofProven, fmt.Sprintf("RabbitMQ refused user %s in vhost %s %s, all outside the policy, so the user holds no wildcard grant%s", d.conn.user, d.conn.vhost, strings.Join(o.refused, ", "), mgmtNote))
}

func (d *Driver) amqpUserTags(ctx context.Context) (string, bool) {
	if d.conn.tls != nil && d.conn.mgmt.tls == nil {
		return fmt.Sprintf("; the driver didn't ask the management API at %s about user %s's tags, since the AMQP URI uses TLS and the management API URL doesn't, and it sends no password over plain HTTP that the URI keeps under TLS", d.conn.mgmt.where(), d.conn.user), false
	}
	var w whoami
	err := d.conn.mgmt.get(ctx, "/api/whoami", d.conn.user, d.conn.password, &w)
	var me *mgmtError
	switch {
	case errors.As(err, &me) && me.status == http.StatusUnauthorized:
		return fmt.Sprintf("; the management API at %s refuses user %s, so it can't change the broker over HTTP", d.conn.mgmt.where(), d.conn.user), false
	case err != nil:
		return fmt.Sprintf("; the management API at %s couldn't be asked about user %s's tags (%s)", d.conn.mgmt.where(), d.conn.user, d.conn.mgmtClassify(ctx, err, "whoami").Message), false
	}
	tags := w.tags()
	for _, t := range tags {
		if slices.Contains(broadTags, t) {
			return fmt.Sprintf("; but user %s signs in to the management API at %s with tags %s, and the %s tag lets it change the broker over HTTP: remove it with rabbitmqctl set_user_tags %s", d.conn.user, d.conn.mgmt.where(), strings.Join(tags, ", "), t, shellQuote(d.conn.user)), true
		}
	}
	return fmt.Sprintf("; user %s signs in to the management API at %s with tags %s, none of which lets it change definitions or policies", d.conn.user, d.conn.mgmt.where(), listText(tags)), false
}

func (d *Driver) proveMonitor(ctx context.Context) protocol.Proof {
	m := d.conn.mgmt
	proof := func(status, detail string) protocol.Proof {
		return protocol.Proof{Name: proofMonitor, Status: status, Detail: detail + " (" + ruleProof + ")"}
	}
	need := fmt.Sprintf("give it only the monitoring tag and access to the vhost with no permissions: rabbitmqctl set_user_tags %s monitoring; rabbitmqctl set_permissions -p %s %s '^$' '^$' '^$'", shellQuote(m.user), shellQuote(d.conn.vhost), shellQuote(m.user))
	var w whoami
	if err := m.get(ctx, "/api/whoami", m.user, m.password, &w); err != nil {
		return proof(protocol.ProofUnproven, fmt.Sprintf("the driver couldn't ask the management API at %s about user %s: %s; %s", m.where(), m.user, d.conn.mgmtClassify(ctx, err, "whoami").Message, need))
	}
	tags := w.tags()
	for _, t := range tags {
		if slices.Contains(broadTags, t) {
			return proof(protocol.ProofFailed, fmt.Sprintf("user %s, which rabbitmq.queue reads the management API at %s as, has tags %s, and the %s tag lets it change the broker over HTTP; %s", m.user, m.where(), strings.Join(tags, ", "), t, need))
		}
	}
	if !slices.Contains(tags, "monitoring") {
		return proof(protocol.ProofFailed, fmt.Sprintf("user %s, which rabbitmq.queue reads the management API at %s as, has tags %s, not monitoring; %s", m.user, m.where(), listText(tags), need))
	}
	uri, err := amqp.ParseURI(d.conn.url)
	if err != nil {
		return proof(protocol.ProofUnproven, "the AMQP URI can't be read again: "+d.conn.scrub(err.Error()))
	}
	uri.Username, uri.Password = m.user, m.password
	cfg := amqp.Config{Locale: "en_US", Dial: amqp.DefaultDial(DialTimeout), Properties: amqp.Table{"connection_name": "proctor-driver-rabbitmq-probe"}}
	if d.conn.tls != nil {
		cfg.TLSClientConfig = d.conn.tls.Clone()
	}
	c, err := amqp.DialConfig(uri.String(), cfg)
	switch {
	case errors.Is(err, amqp.ErrVhost):
		return proof(protocol.ProofProven, fmt.Sprintf("user %s has tags %s and no access to vhost %s, so it can't change it, nor see its queues, which the ready check reports", m.user, strings.Join(tags, ", "), d.conn.vhost))
	case err != nil:
		e := d.conn.classify(ctx, err, "signing in as user "+m.user+" to "+d.conn.where())
		return proof(protocol.ProofUnproven, fmt.Sprintf("user %s has tags %s, but the driver couldn't probe its permissions in vhost %s: %s; %s", m.user, strings.Join(tags, ", "), d.conn.vhost, e.Message, need))
	}
	defer func() { _ = c.CloseDeadline(time.Now().Add(shutWait)) }()
	o := runProbes(ctx, c, probesFor(policy{}), d.conn.scrub)
	switch {
	case len(o.allowed) > 0:
		return proof(protocol.ProofFailed, fmt.Sprintf("user %s, which rabbitmq.queue reads the management API at %s as, may do more than read: RabbitMQ allowed it %s in vhost %s (the probes are chosen so that one RabbitMQ allows creates, changes and delivers nothing); %s", m.user, m.where(), strings.Join(o.allowed, ", "), d.conn.vhost, need))
	case len(o.unknown) > 0:
		return proof(protocol.ProofUnproven, fmt.Sprintf("user %s has tags %s; RabbitMQ refused it %s in vhost %s, but these probes didn't answer: %s; %s", m.user, strings.Join(tags, ", "), listText(o.refused), d.conn.vhost, strings.Join(o.unknown, ", "), need))
	}
	return proof(protocol.ProofProven, fmt.Sprintf("user %s has tags %s, none of which lets it change the broker over HTTP, and RabbitMQ refused it %s in vhost %s, so it holds no wildcard grant there", m.user, strings.Join(tags, ", "), strings.Join(o.refused, ", "), d.conn.vhost))
}

func (d *Driver) grantCommand() string {
	user, vhost := "<user>", "<vhost>"
	if d.conn != nil {
		user, vhost = shellQuote(d.conn.user), shellQuote(d.conn.vhost)
	}
	return "rabbitmqctl set_permissions -p " + vhost + " " + user + " " + d.permissions()
}

func (d *Driver) permissions() string {
	const own = `amq\.gen-.*`
	var configure, write, read []string
	if len(d.pol.bindX) > 0 {
		configure = append(configure, own)
		write = append(write, own)
		read = append(read, own)
		for _, n := range d.pol.bindX {
			read = append(read, regexp.QuoteMeta(n))
		}
	}
	for _, n := range d.pol.publishX {
		write = append(write, regexp.QuoteMeta(n))
	}
	if len(d.pol.publishQ) > 0 {
		write = append(write, regexp.QuoteMeta(DefaultName))
	}
	join := func(list []string) string {
		if len(list) == 0 {
			return "'^$'"
		}
		return "'^(" + strings.Join(list, "|") + ")$'"
	}
	return join(configure) + " " + join(write) + " " + join(read)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
