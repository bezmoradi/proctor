package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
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

func probeOrigin(base *url.URL) string {
	scheme := base.Scheme
	switch scheme {
	case "ws":
		scheme = "http"
	case "wss":
		scheme = "https"
	}
	return scheme + "://" + base.Host
}

func probeSim(ctx context.Context, client *http.Client, base *url.URL, userAgent string, allowed bool) protocol.Proof {
	origin := probeOrigin(base)
	what := "GET " + origin + simProbePath
	ctx, cancel := context.WithTimeout(ctx, simProbeWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+simProbePath, nil)
	if err != nil {
		return protocol.Proof{Name: notSimProof, Status: protocol.ProofUnproven, Detail: fmt.Sprintf("%s: %v, so the driver can't tell whether a Proctor sim answers there", what, err)}
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return protocol.Proof{Name: notSimProof, Status: protocol.ProofUnproven, Detail: fmt.Sprintf("%s failed, so the driver can't tell whether a Proctor sim answers there: %v", what, err)}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, simProbeMax))
	var answer struct {
		Sim       *string `json:"sim"`
		Forwarded bool    `json:"forwarded"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &answer) != nil || answer.Sim == nil || !strings.HasPrefix(*answer.Sim, simNamePrefix) {
		return protocol.Proof{Name: notSimProof, Status: protocol.ProofProven, Detail: fmt.Sprintf("%s answered %d, not as a Proctor sim", what, resp.StatusCode)}
	}
	sim := *answer.Sim
	switch {
	case answer.Forwarded:
		return protocol.Proof{Name: notSimProof, Status: protocol.ProofUnproven, Detail: fmt.Sprintf("%s answered as %s through a proxy, which passed the request on with forwarding headers, so the target forwards /__proctor/ to a sim and the driver can't tell whether the target itself is one", what, sim)}
	case allowed:
		return protocol.Proof{Name: notSimProof, Status: protocol.ProofUnproven, Detail: fmt.Sprintf("%s answered as %s, a Proctor sim, which policy %s: true allows", what, sim, simTargetKey)}
	}
	return protocol.Proof{Name: notSimProof, Status: protocol.ProofFailed, Detail: fmt.Sprintf("%s answered as %s, a Proctor sim, so the steps would check a fake instead of the application (%s); point base_url at the application, or, when the program under test is itself a sim, as in Proctor's own checks, set %s: true in the driver's policy, which an authoritative run refuses", what, sim, simTargetRule, simTargetKey)}
}
