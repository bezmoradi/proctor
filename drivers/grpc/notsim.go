package grpc

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/bezmoradi/proctor/protocol"
)

const (
	simTargetKey  = "sim_target"
	notSimProof   = "not_a_sim"
	simTargetRule = "SIM-02"
	simProbePath  = "/__proctor/routes"
	simProbeWait  = 5 * time.Second
	simProbeMax   = 1 << 20
	simNamePrefix = "proctor-sim-"
)

func parseSimTarget(raw any) (bool, error) {
	m, _ := raw.(map[string]any)
	v, has := m[simTargetKey]
	if !has {
		return false, nil
	}
	if v != true {
		return false, fmt.Errorf("policy: %s must be true, and only a driver whose target is itself a Proctor sim takes it; leave it out otherwise (%s)", simTargetKey, simTargetRule)
	}
	return true, nil
}

func (d *Driver) probeClients() []*http.Client {
	var tlsConf *tls.Config
	if d.tlsConf != nil {
		tlsConf = d.tlsConf.Clone()
	}
	first := http.DefaultTransport.(*http.Transport).Clone()
	first.Proxy = nil
	first.DisableCompression = true
	first.TLSClientConfig = tlsConf
	clients := []*http.Client{{Transport: first, CheckRedirect: noRedirect}}
	if !d.tls {
		h2c := http.DefaultTransport.(*http.Transport).Clone()
		h2c.Proxy = nil
		h2c.DisableCompression = true
		h2c.Protocols = new(http.Protocols)
		h2c.Protocols.SetUnencryptedHTTP2(true)
		clients = append(clients, &http.Client{Transport: h2c, CheckRedirect: noRedirect})
	}
	return clients
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func (d *Driver) probeSim(ctx context.Context) protocol.Proof {
	scheme := "http"
	if d.tls {
		scheme = "https"
	}
	origin := scheme + "://" + d.target
	what := "GET " + origin + simProbePath
	ctx, cancel := context.WithTimeout(ctx, simProbeWait)
	defer cancel()
	var lastErr error
	for _, client := range d.probeClients() {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+simProbePath, nil)
		if err != nil {
			return protocol.Proof{Name: notSimProof, Status: protocol.ProofUnproven, Detail: fmt.Sprintf("%s: %v, so the driver can't tell whether a Proctor sim answers there", what, err)}
		}
		req.Header.Set("User-Agent", d.agent)
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		return judgeProbe(what, resp, d.policy.SimTarget)
	}
	return protocol.Proof{Name: notSimProof, Status: protocol.ProofUnproven, Detail: fmt.Sprintf("%s failed over HTTP/1.1 and HTTP/2, so the driver can't tell whether a Proctor sim answers there: %v", what, lastErr)}
}

func judgeProbe(what string, resp *http.Response, allowed bool) protocol.Proof {
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, simProbeMax))
	var answer struct {
		Sim       *string `json:"sim"`
		Forwarded bool    `json:"forwarded"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &answer) != nil || answer.Sim == nil || !strings.HasPrefix(*answer.Sim, simNamePrefix) {
		return protocol.Proof{Name: notSimProof, Status: protocol.ProofProven, Detail: fmt.Sprintf("%s answered %d over %s, not as a Proctor sim", what, resp.StatusCode, resp.Proto)}
	}
	sim := *answer.Sim
	switch {
	case answer.Forwarded:
		return protocol.Proof{Name: notSimProof, Status: protocol.ProofUnproven, Detail: fmt.Sprintf("%s answered as %s through a proxy, which passed the request on with forwarding headers, so the target forwards /__proctor/ to a sim and the driver can't tell whether the target itself is one", what, sim)}
	case allowed:
		return protocol.Proof{Name: notSimProof, Status: protocol.ProofUnproven, Detail: fmt.Sprintf("%s answered as %s, a Proctor sim, which policy %s: true allows", what, sim, simTargetKey)}
	}
	return protocol.Proof{Name: notSimProof, Status: protocol.ProofFailed, Detail: fmt.Sprintf("%s answered as %s, a Proctor sim, so the steps would check a fake instead of the application (%s); point target at the application, or, when the program under test is itself a sim, set %s: true in the driver's policy, which an authoritative run refuses", what, sim, simTargetRule, simTargetKey)}
}
