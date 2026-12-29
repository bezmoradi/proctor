package simprobe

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
	Key       = "sim_target"
	ProofName = "not_a_sim"
	Rule      = "SIM-02"
	Path      = "/__proctor/routes"
	Wait      = 5 * time.Second
	maxAnswer = 1 << 20
	SimName   = "proctor-sim"
)

func Allowed(policy any) (bool, error) {
	m, _ := policy.(map[string]any)
	v, has := m[Key]
	if !has {
		return false, nil
	}
	if v != true {
		return false, fmt.Errorf("policy: %s must be true, and only a driver whose target is itself a Proctor sim takes it; leave it out otherwise (%s)", Key, Rule)
	}
	return true, nil
}

func Origin(base *url.URL) string {
	scheme := base.Scheme
	switch scheme {
	case "ws":
		scheme = "http"
	case "wss":
		scheme = "https"
	}
	return scheme + "://" + base.Host
}

type Target struct {
	Origin    string
	Clients   []*http.Client
	Tried     string
	UserAgent string
	Allowed   bool
	Field     string
}

func Probe(ctx context.Context, t Target) protocol.Proof {
	what := "GET " + t.Origin + Path
	ctx, cancel := context.WithTimeout(ctx, Wait)
	defer cancel()
	var lastErr error
	for _, client := range t.Clients {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.Origin+Path, nil)
		if err != nil {
			return protocol.Proof{Name: ProofName, Status: protocol.ProofUnproven, Detail: fmt.Sprintf("%s: %v, so the driver can't tell whether a Proctor sim answers there", what, err)}
		}
		if t.UserAgent != "" {
			req.Header.Set("User-Agent", t.UserAgent)
		}
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		return judge(what, resp, t)
	}
	return protocol.Proof{Name: ProofName, Status: protocol.ProofUnproven, Detail: fmt.Sprintf("%s failed%s, so the driver can't tell whether a Proctor sim answers there: %v", what, t.Tried, lastErr)}
}

func judge(what string, resp *http.Response, t Target) protocol.Proof {
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	var answer struct {
		Sim       *string `json:"sim"`
		Mode      string  `json:"mode"`
		Forwarded bool    `json:"forwarded"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &answer) != nil || answer.Sim == nil || *answer.Sim != SimName {
		return protocol.Proof{Name: ProofName, Status: protocol.ProofProven, Detail: fmt.Sprintf("%s answered %d over %s, not as a Proctor sim", what, resp.StatusCode, resp.Proto)}
	}
	sim := strings.TrimSpace(*answer.Sim + " " + answer.Mode)
	switch {
	case answer.Forwarded:
		return protocol.Proof{Name: ProofName, Status: protocol.ProofUnproven, Detail: fmt.Sprintf("%s answered as %s through a proxy, which passed the request on with forwarding headers, so the target forwards /__proctor/ to a sim and the driver can't tell whether the target itself is one", what, sim)}
	case t.Allowed:
		return protocol.Proof{Name: ProofName, Status: protocol.ProofUnproven, Detail: fmt.Sprintf("%s answered as %s, a Proctor sim, which policy %s: true allows", what, sim, Key)}
	}
	return protocol.Proof{Name: ProofName, Status: protocol.ProofFailed, Detail: fmt.Sprintf("%s answered as %s, a Proctor sim, so the steps would check that sim instead of the application (%s); point %s at the application, or, when the program under test is itself a sim, as in Proctor's own checks, set %s: true in the driver's policy, which an authoritative run refuses", what, sim, Rule, t.Field, Key)}
}
