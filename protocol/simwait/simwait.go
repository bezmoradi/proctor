package simwait

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"sync/atomic"
	"time"
)

const (
	secondTry = 500 * time.Millisecond
	maxAnswer = 1 << 20
)

type Request struct {
	connected, sent, answered atomic.Bool
}

func (r *Request) Watch(ctx context.Context) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn:              func(httptrace.GotConnInfo) { r.connected.Store(true) },
		WroteRequest:         func(info httptrace.WroteRequestInfo) { r.sent.Store(info.Err == nil) },
		GotFirstResponseByte: func() { r.answered.Store(true) },
	})
}

func (r *Request) Reached() string {
	switch {
	case r.answered.Load():
		return "its answer had begun but not ended"
	case r.sent.Load():
		return "it had the request and had answered nothing"
	case r.connected.Load():
		return "it was connected and hadn't taken the whole request"
	}
	return "no connection to it was made"
}

type Simulator struct {
	Client       *http.Client
	Origin, Path string
}

func (s Simulator) Silence(r *Request) string {
	again := fmt.Sprintf("%s; a second request, GET %s on a new connection,", r.Reached(), s.Path)
	ctx, cancel := context.WithTimeout(context.Background(), secondTry)
	defer cancel()
	began := time.Now()
	err := s.ask(ctx)
	switch {
	case err == nil:
		return fmt.Sprintf("%s was answered in %dms, so only this request was slow", again, time.Since(began).Milliseconds())
	case TimedOut(err):
		return fmt.Sprintf("%s got no answer within %s either, so the whole simulator stood still, not only this request", again, secondTry)
	}
	if failed, ok := errors.AsType[*url.Error](err); ok {
		err = failed.Err
	}
	return fmt.Sprintf("%s failed: %v, so the simulator can't be reached any more", again, err)
}

func (s Simulator) ask(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.Origin+s.Path, nil)
	if err != nil {
		return err
	}
	req.Close = true
	resp, err := s.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, maxAnswer))
	return err
}

func TimedOut(err error) bool {
	timed, isNet := errors.AsType[net.Error](err)
	return errors.Is(err, context.DeadlineExceeded) || isNet && timed.Timeout()
}
