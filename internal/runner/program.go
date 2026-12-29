package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/bezmoradi/proctor/protocol"
	"proctor/internal/model"
)

type Program struct {
	cfg     *model.Config
	name    string
	opt     Options
	limit   time.Duration
	sess    *session
	refused error
}

func NewProgram(cfg *model.Config, name string, opt Options) (*Program, error) {
	limit, err := cfg.TimeLimits.MaxCallLimit()
	if err != nil {
		return nil, err
	}
	opt.StartTimeout, opt.fixedStart = DefaultStartTimeout, true
	return &Program{cfg: cfg, name: name, opt: opt, limit: limit}, nil
}

func (p *Program) Call(ctx context.Context, op string, args any) (json.RawMessage, error) {
	if err := p.start(ctx); err != nil {
		return nil, err
	}
	client := p.sess.hosts[p.name].client
	cctx, cancel := context.WithTimeout(ctx, p.limit+callMargin)
	defer cancel()
	var answer struct {
		Fact     json.RawMessage   `json:"fact"`
		Evidence protocol.Evidence `json:"evidence"`
	}
	params := protocol.CallParams{Op: op, Args: args, DeadlineMS: p.limit.Milliseconds()}
	err := client.Call(cctx, protocol.MethodCall, params, &answer)
	if err == nil {
		return answer.Fact, nil
	}
	said := asProtocolError(p.sess.withStderr(client, err)).Message
	if brokenClient(err) {
		p.Close()
	}
	return nil, fmt.Errorf("driver %s: %s failed: %s", p.name, op, said)
}

func (p *Program) start(ctx context.Context) error {
	if p.sess != nil || p.refused != nil {
		return p.refused
	}
	sess, err := openOne(ctx, p.cfg, p.name, p.opt)
	if err != nil {
		if ctx.Err() == nil {
			p.refused = err
		}
		return err
	}
	p.sess = sess
	return nil
}

func (p *Program) Close() {
	p.refused = nil
	if p.sess != nil {
		p.sess.close()
		p.sess = nil
	}
}

func openOne(ctx context.Context, cfg *model.Config, name string, opt Options) (*session, error) {
	others := map[string]string{}
	for n := range cfg.Drivers {
		if n != name {
			others[n] = "another driver"
		}
	}
	one := WithoutDrivers(cfg, others)
	opt.Withheld = nil
	opt, err := opt.withDefaults(one)
	if err != nil {
		return nil, asSetup(err)
	}
	sess, err := openSession(ctx, one, nil, opt, &scrubber{})
	if err != nil {
		return nil, err
	}
	if sess.hosts[name] == nil {
		sess.close()
		return nil, fmt.Errorf("driver %s didn't start", name)
	}
	return sess, nil
}
