package rabbitmq

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/bezmoradi/proctor/protocol"
)

const proofName = "scoped_permissions (" + ruleProof + ")"

func (d *Driver) Prove(ctx context.Context) (protocol.ProveResult, error) {
	if d.conn == nil {
		return protocol.ProveResult{}, protocol.Errorf(protocol.CauseNotConfigured, "the rabbitmq driver has no connection")
	}
	detail := fmt.Sprintf("AMQP gives a client no way to read its own permissions, so the driver can't show what user %s may do in vhost %s. The driver itself %s, and declares, binds, deletes or purges no other queue or exchange. For RabbitMQ to refuse the rest, give the user only: %s", d.conn.user, d.conn.vhost, d.reach(), d.conn.grant)
	if len(d.pol.publishQ) > 0 {
		detail += fmt.Sprintf(". Write permission on amq.default lets the user publish to every queue of the vhost, not only %s, and RabbitMQ has no narrower grant for it", listText(d.pol.publishQ))
	}
	return protocol.ProveResult{Proofs: []protocol.Proof{{Name: proofName, Status: protocol.ProofUnproven, Detail: detail}}}, nil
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
