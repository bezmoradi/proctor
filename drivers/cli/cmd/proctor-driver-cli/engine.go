package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/bezmoradi/proctor/protocol"
)

const (
	apiVersion     = "1.44"
	apiPrefix      = "/v" + apiVersion
	apiHost        = "docker"
	apiDial        = 5 * time.Second
	apiTimeout     = 10 * time.Second
	apiMaxResponse = 8 << 20
	scriptLimit    = 1 << 20
)

var (
	errNoContainer = errors.New("no such container")
	errNoAnswer    = errors.New("Docker didn't answer in time")
)

func dockerCause(err error, otherwise string) string {
	if errors.Is(err, errNoAnswer) {
		return protocol.CauseTimeout
	}
	return otherwise
}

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
		Timeout:       apiTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (e *engine) call(ctx context.Context, method, p string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	path, query, _ := strings.Cut(p, "?")
	u := &url.URL{Scheme: "http", Host: apiHost, Path: apiPrefix + path, RawQuery: query}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := e.hc.Do(req)
	if err != nil {
		return e.transportError(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, apiMaxResponse+1))
	switch {
	case err != nil:
		return e.transportError(err)
	case len(data) > apiMaxResponse:
		return fmt.Errorf("%s %s answered more than %d bytes", method, p, apiMaxResponse)
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%w: %s", errNoContainer, dockerMessage(data))
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return fmt.Errorf("Docker answered %d: %s", resp.StatusCode, dockerMessage(data))
	case out == nil:
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s %s: the answer isn't what Docker's API %s sends: %v", method, p, apiVersion, err)
	}
	return nil
}

func (e *engine) transportError(err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled), errors.Is(err, os.ErrDeadlineExceeded):
		return errNoAnswer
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
	Name        string `json:"Name"`
	Source      string `json:"Source"`
	Destination string `json:"Destination"`
	RW          bool   `json:"RW"`
}

type request struct {
	Driver string `json:"Driver"`
}

type volume struct {
	Driver  string            `json:"Driver"`
	Options map[string]string `json:"Options"`
}

type inspected struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	Image string `json:"Image"`
	State struct {
		Running bool   `json:"Running"`
		Status  string `json:"Status"`
	} `json:"State"`
	Config struct {
		User       string   `json:"User"`
		WorkingDir string   `json:"WorkingDir"`
		Image      string   `json:"Image"`
		Env        []string `json:"Env"`
	} `json:"Config"`
	HostConfig struct {
		Privileged     bool     `json:"Privileged"`
		PidMode        string   `json:"PidMode"`
		IpcMode        string   `json:"IpcMode"`
		NetworkMode    string   `json:"NetworkMode"`
		UTSMode        string   `json:"UTSMode"`
		UsernsMode     string   `json:"UsernsMode"`
		CapAdd         []string `json:"CapAdd"`
		CapDrop        []string `json:"CapDrop"`
		SecurityOpt    []string `json:"SecurityOpt"`
		ReadonlyRootfs bool     `json:"ReadonlyRootfs"`
		Devices        []struct {
			PathOnHost string `json:"PathOnHost"`
		} `json:"Devices"`
		DeviceCgroupRules []string  `json:"DeviceCgroupRules"`
		DeviceRequests    []request `json:"DeviceRequests"`
		MaskedPaths       *[]string `json:"MaskedPaths"`
		ReadonlyPaths     *[]string `json:"ReadonlyPaths"`
		Mounts            []struct {
			Target        string `json:"Target"`
			VolumeOptions *struct {
				Subpath string `json:"Subpath"`
			} `json:"VolumeOptions"`
		} `json:"Mounts"`
	} `json:"HostConfig"`
	Mounts []mount `json:"Mounts"`
}

func (e *engine) inspect(ctx context.Context, name string) (inspected, error) {
	var out inspected
	err := e.call(ctx, http.MethodGet, "/containers/"+url.PathEscape(name)+"/json", nil, &out)
	return out, err
}

func (e *engine) volumes(ctx context.Context, mounts []mount) (map[string]volume, error) {
	found := map[string]volume{}
	for _, m := range mounts {
		if m.Type != "volume" {
			continue
		}
		var v volume
		if err := e.call(ctx, http.MethodGet, "/volumes/"+url.PathEscape(m.Name), nil, &v); err != nil {
			return nil, fmt.Errorf("volume %s, which it mounts at %s, can't be read: %w", m.Name, m.Destination, err)
		}
		found[m.Name] = v
	}
	return found, nil
}

type execConfig struct {
	AttachStdin  bool     `json:"AttachStdin"`
	AttachStdout bool     `json:"AttachStdout"`
	AttachStderr bool     `json:"AttachStderr"`
	Tty          bool     `json:"Tty"`
	ConsoleSize  *[2]int  `json:"ConsoleSize,omitempty"`
	Env          []string `json:"Env"`
	Cmd          []string `json:"Cmd"`
	WorkingDir   string   `json:"WorkingDir,omitempty"`
}

func (e *engine) create(ctx context.Context, container string, cmd []string, r run) (string, error) {
	env := r.env
	if env == nil {
		env = []string{}
	}
	var out struct {
		ID string `json:"Id"`
	}
	cfg := execConfig{AttachStdin: !r.givesNoInput(), AttachStdout: true, AttachStderr: true, Env: env, Cmd: cmd, WorkingDir: r.dir}
	if r.tty != nil {
		cfg.Tty, cfg.ConsoleSize = true, &[2]int{r.tty.rows, r.tty.cols}
	}
	if err := e.call(ctx, http.MethodPost, "/containers/"+url.PathEscape(container)+"/exec", cfg, &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", errors.New("Docker gave the exec no ID")
	}
	return out.ID, nil
}

type execState struct {
	Running  bool `json:"Running"`
	ExitCode *int `json:"ExitCode"`
}

func (e *engine) state(ctx context.Context, id string) (execState, error) {
	var out execState
	err := e.call(ctx, http.MethodGet, "/exec/"+url.PathEscape(id)+"/json", nil, &out)
	return out, err
}

type attached struct {
	conn net.Conn
	rd   *bufio.Reader
}

func (e *engine) resize(ctx context.Context, id string, cols, rows int) error {
	return e.call(ctx, http.MethodPost, fmt.Sprintf("/exec/%s/resize?h=%d&w=%d", url.PathEscape(id), rows, cols), nil, nil)
}

func (e *engine) attach(ctx context.Context, id string, tty bool, wait time.Duration) (*attached, error) {
	dialer := &net.Dialer{Timeout: apiDial}
	conn, err := dialer.DialContext(ctx, "unix", e.socket)
	if err != nil {
		return nil, e.transportError(err)
	}
	body := fmt.Sprintf(`{"Detach":false,"Tty":%t}`, tty)
	req := fmt.Sprintf("POST %s/exec/%s/start HTTP/1.1\r\nHost: %s\r\nContent-Type: application/json\r\nConnection: Upgrade\r\nUpgrade: tcp\r\nContent-Length: %d\r\n\r\n%s", apiPrefix, url.PathEscape(id), apiHost, len(body), body)
	_ = conn.SetDeadline(time.Now().Add(wait))
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	if _, err := io.WriteString(conn, req); err != nil {
		_ = conn.Close()
		return nil, e.transportError(err)
	}
	rd := bufio.NewReader(conn)
	resp, err := http.ReadResponse(rd, nil)
	if err != nil {
		_ = conn.Close()
		return nil, e.transportError(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols && resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = conn.Close()
		return nil, fmt.Errorf("Docker answered %d: %s", resp.StatusCode, dockerMessage(data))
	}
	if !stop() {
		_ = conn.Close()
		return nil, errNoAnswer
	}
	_ = conn.SetDeadline(time.Time{})
	return &attached{conn: conn, rd: rd}, nil
}

func (a *attached) demux(stdout, stderr io.Writer) error {
	for {
		if err := a.frame(stdout, stderr); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
	}
}

func (a *attached) frame(stdout, stderr io.Writer) error {
	var head [8]byte
	if _, err := io.ReadFull(a.rd, head[:]); err != nil {
		return err
	}
	w := io.Discard
	switch head[0] {
	case 1:
		w = stdout
	case 2:
		w = stderr
	}
	_, err := io.CopyN(w, a.rd, int64(binary.BigEndian.Uint32(head[4:])))
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

func (a *attached) CloseWrite() error {
	if uc, ok := a.conn.(*net.UnixConn); ok {
		return uc.CloseWrite()
	}
	return a.conn.Close()
}

type limited struct {
	buf bytes.Buffer
}

func (l *limited) Write(b []byte) (int, error) {
	if room := scriptLimit - l.buf.Len(); room > 0 {
		l.buf.Write(b[:min(len(b), room)])
	}
	return len(b), nil
}

func (e *engine) script(ctx context.Context, container string, cmd, env []string) ([]byte, []byte, int, error) {
	id, err := e.create(ctx, container, cmd, run{env: env})
	if err != nil {
		return nil, nil, 0, err
	}
	a, err := e.attach(ctx, id, false, apiTimeout)
	if err != nil {
		return nil, nil, 0, err
	}
	defer func() { _ = a.conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = a.conn.Close() })
	defer stop()
	_ = a.CloseWrite()
	var out, errOut limited
	if err := a.demux(&out, &errOut); err != nil && ctx.Err() == nil {
		return nil, nil, 0, err
	}
	if ctx.Err() != nil {
		return nil, nil, 0, errNoAnswer
	}
	for {
		st, err := e.state(ctx, id)
		if err != nil {
			return nil, nil, 0, err
		}
		if !st.Running && st.ExitCode != nil {
			return out.buf.Bytes(), errOut.buf.Bytes(), *st.ExitCode, nil
		}
		select {
		case <-ctx.Done():
			return nil, nil, 0, errNoAnswer
		case <-time.After(20 * time.Millisecond):
		}
	}
}
