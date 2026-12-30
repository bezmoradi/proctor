package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/bezmoradi/proctor/protocol/duration"
)

const (
	apiVersion     = "1.44"
	apiPrefix      = "/v" + apiVersion
	apiHost        = "docker"
	apiDial        = 5 * time.Second
	apiTimeout     = 10 * time.Second
	apiMaxResponse = 8 << 20
)

var (
	errMissing    = errors.New("not found")
	errSlowDocker = fmt.Errorf("Docker didn't answer within %s", duration.Format(apiTimeout))
)

type engine struct {
	socket string
	hc     *http.Client
}

func newEngine(socket string) *engine {
	dialer := &net.Dialer{Timeout: apiDial}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", socket)
		},
		MaxIdleConns:           4,
		IdleConnTimeout:        30 * time.Second,
		ResponseHeaderTimeout:  apiTimeout,
		MaxResponseHeaderBytes: 64 << 10,
		DisableCompression:     true,
	}
	return &engine{socket: socket, hc: &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (e *engine) send(ctx context.Context, method, p string, query url.Values) (*http.Response, error) {
	if method != http.MethodGet && method != http.MethodHead {
		return nil, fmt.Errorf("the fs driver sends only GET and HEAD, not %s", method)
	}
	u := &url.URL{Scheme: "http", Host: apiHost, Path: apiPrefix + p, RawQuery: query.Encode()}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := e.hc.Do(req)
	if err != nil {
		return nil, e.transportError(ctx, err)
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		resp.Body.Close()
		return nil, errMissing
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		return nil, fmt.Errorf("Docker answered %d: %s", resp.StatusCode, dockerMessage(data))
	}
	return resp, nil
}

func (e *engine) transportError(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return context.Cause(ctx)
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM):
		return fmt.Errorf("this user can't open the binding's container.socket %s; on Linux add it to the docker group", e.socket)
	case errors.Is(err, syscall.ENOENT):
		return fmt.Errorf("the binding's container.socket %s doesn't exist; is Docker running?", e.socket)
	case errors.Is(err, syscall.ECONNREFUSED):
		return fmt.Errorf("the binding's container.socket %s refused the connection; is Docker running?", e.socket)
	case errors.Is(err, syscall.ENOTSOCK):
		return fmt.Errorf("the binding's container.socket %s isn't a Unix socket", e.socket)
	}
	return fmt.Errorf("reaching Docker through %s failed: %v", e.socket, err)
}

func dockerMessage(body []byte) string {
	var m struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &m); err != nil || m.Message == "" {
		return "(no message)"
	}
	s := strings.Join(strings.Fields(m.Message), " ")
	if len(s) > 512 {
		s = strings.ToValidUTF8(s[:512], "") + "..."
	}
	return s
}

type mount struct {
	Type        string `json:"Type"`
	Source      string `json:"Source"`
	Destination string `json:"Destination"`
	RW          bool   `json:"RW"`
}

type inspected struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	State struct {
		Running bool   `json:"Running"`
		Status  string `json:"Status"`
	} `json:"State"`
	Config struct {
		Image string `json:"Image"`
	} `json:"Config"`
	Mounts []mount `json:"Mounts"`
}

func (e *engine) inspect(ctx context.Context, name string) (inspected, error) {
	var out inspected
	ctx, cancel := context.WithTimeoutCause(ctx, apiTimeout, errSlowDocker)
	defer cancel()
	resp, err := e.send(ctx, http.MethodGet, "/containers/"+url.PathEscape(name)+"/json", nil)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, apiMaxResponse))
	if err != nil {
		return out, e.transportError(ctx, err)
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return out, fmt.Errorf("the answer isn't what Docker's API %s sends: %v", apiVersion, err)
	}
	return out, nil
}

type pathStat struct {
	Name       string      `json:"name"`
	Size       int64       `json:"size"`
	Mode       fs.FileMode `json:"mode"`
	LinkTarget string      `json:"linkTarget"`
}

func (e *engine) stat(ctx context.Context, id, p string) (pathStat, error) {
	var out pathStat
	ctx, cancel := context.WithTimeoutCause(ctx, apiTimeout, errSlowDocker)
	defer cancel()
	resp, err := e.send(ctx, http.MethodHead, "/containers/"+url.PathEscape(id)+"/archive", url.Values{"path": {p}})
	if err != nil {
		return out, err
	}
	resp.Body.Close()
	raw := resp.Header.Get("X-Docker-Container-Path-Stat")
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return out, fmt.Errorf("Docker's stat of %s isn't base64: %v", p, err)
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return out, fmt.Errorf("Docker's stat of %s isn't what its API %s sends: %v", p, apiVersion, err)
	}
	return out, nil
}

func (e *engine) archive(ctx context.Context, id, p string) (io.ReadCloser, error) {
	resp, err := e.send(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/archive", url.Values{"path": {p}})
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}
