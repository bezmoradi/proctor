package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	pageSize = 100
	maxPages = 50
)

var repoName = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)

type API struct {
	Client  *http.Client
	URL     string
	GraphQL string
	Repo    string
	Token   string
}

type Review struct {
	User        struct{ Login string } `json:"user"`
	State       string                 `json:"state"`
	CommitID    string                 `json:"commit_id"`
	SubmittedAt time.Time              `json:"submitted_at"`
}

type IssueEvent struct {
	Event     string                 `json:"event"`
	Actor     struct{ Login string } `json:"actor"`
	Label     *struct{ Name string } `json:"label"`
	CreatedAt time.Time              `json:"created_at"`
}

type Label struct {
	Name string `json:"name"`
}

type WorkflowRun struct {
	Name           string `json:"name"`
	Event          string `json:"event"`
	HeadSHA        string `json:"head_sha"`
	HeadBranch     string `json:"head_branch"`
	HeadRepository struct {
		FullName string `json:"full_name"`
	} `json:"head_repository"`
	CreatedAt time.Time `json:"created_at"`
}

func CheckRepository(repo string) error {
	if !repoName.MatchString(repo) {
		return fmt.Errorf("%q isn't owner/name", repo)
	}
	return nil
}

func (a *API) check() error {
	if err := CheckRepository(a.Repo); err != nil {
		return fmt.Errorf("GITHUB_REPOSITORY %w", err)
	}
	switch {
	case a.Token == "":
		return errors.New("GITHUB_TOKEN isn't set")
	}
	return nil
}

func (a *API) base() string { return strings.TrimRight(a.URL, "/") + "/repos/" + a.Repo }

func pages[T any](ctx context.Context, a *API, path string, query url.Values, list func(raw json.RawMessage) ([]T, error)) ([]T, error) {
	if err := a.check(); err != nil {
		return nil, err
	}
	var out []T
	for page := 1; page <= maxPages; page++ {
		q := url.Values{}
		maps.Copy(q, query)
		q.Set("per_page", strconv.Itoa(pageSize))
		q.Set("page", strconv.Itoa(page))
		var raw json.RawMessage
		if err := getJSON(ctx, a.Client, a.base()+path+"?"+q.Encode(), "Bearer "+a.Token, &raw); err != nil {
			return nil, fmt.Errorf("GET %s: %w", path, err)
		}
		items, err := list(raw)
		if err != nil {
			return nil, fmt.Errorf("GET %s: %w", path, err)
		}
		out = append(out, items...)
		if len(items) < pageSize {
			return out, nil
		}
	}
	return nil, fmt.Errorf("GET %s: more than %d pages", path, maxPages)
}

func plain[T any](raw json.RawMessage) ([]T, error) {
	var items []T
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("the answer isn't a list: %v", err)
	}
	return items, nil
}

func (a *API) Reviews(ctx context.Context, number int) ([]Review, error) {
	return pages(ctx, a, "/pulls/"+strconv.Itoa(number)+"/reviews", nil, plain[Review])
}

func (a *API) IssueEvents(ctx context.Context, number int) ([]IssueEvent, error) {
	return pages(ctx, a, "/issues/"+strconv.Itoa(number)+"/events", nil, plain[IssueEvent])
}

func (a *API) Labels(ctx context.Context, number int) ([]Label, error) {
	return pages(ctx, a, "/issues/"+strconv.Itoa(number)+"/labels", nil, plain[Label])
}

type BranchRule struct {
	Type       string `json:"type"`
	Parameters struct {
		RequiredApprovingReviewCount int  `json:"required_approving_review_count"`
		DismissStaleReviewsOnPush    bool `json:"dismiss_stale_reviews_on_push"`
		RequireCodeOwnerReview       bool `json:"require_code_owner_review"`
	} `json:"parameters"`
}

func (a *API) BranchRules(ctx context.Context, branch string) ([]BranchRule, error) {
	segs := strings.Split(branch, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return pages(ctx, a, "/rules/branches/"+strings.Join(segs, "/"), nil, plain[BranchRule])
}

func CodeOwnerReviewEnforced(rules []BranchRule) bool {
	for _, r := range rules {
		p := r.Parameters
		if r.Type == "pull_request" && p.RequireCodeOwnerReview && p.RequiredApprovingReviewCount >= 1 && p.DismissStaleReviewsOnPush {
			return true
		}
	}
	return false
}

func (a *API) Runs(ctx context.Context, headSHA string) ([]WorkflowRun, error) {
	return pages(ctx, a, "/actions/runs", url.Values{"head_sha": {headSHA}}, func(raw json.RawMessage) ([]WorkflowRun, error) {
		var doc struct {
			Runs *[]WorkflowRun `json:"workflow_runs"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil || doc.Runs == nil {
			return nil, errors.New("the answer has no workflow_runs list")
		}
		return *doc.Runs, nil
	})
}

func (a *API) ReviewDecision(ctx context.Context, number int) (decision, head string, err error) {
	if err := a.check(); err != nil {
		return "", "", err
	}
	owner, name, _ := strings.Cut(a.Repo, "/")
	body, err := json.Marshal(map[string]any{
		"query":     "query($owner: String!, $name: String!, $number: Int!) { repository(owner: $owner, name: $name) { pullRequest(number: $number) { reviewDecision headRefOid } } }",
		"variables": map[string]any{"owner": owner, "name": name, "number": number},
	})
	if err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.GraphQL, bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "proctor")
	req.Header.Set("Authorization", "Bearer "+a.Token)
	resp, err := a.Client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("GraphQL: %w", &TransportError{Msg: scrubURL(err.Error())})
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	switch {
	case err != nil:
		return "", "", fmt.Errorf("GraphQL: %v", err)
	case len(data) > maxBody:
		return "", "", errors.New("GraphQL: response larger than 1 MiB")
	case resp.StatusCode != http.StatusOK:
		return "", "", fmt.Errorf("GraphQL: %w", &StatusError{Code: resp.StatusCode})
	}
	var doc struct {
		Data *struct {
			Repository *struct {
				PullRequest *struct {
					ReviewDecision *string `json:"reviewDecision"`
					HeadRefOid     string  `json:"headRefOid"`
				} `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return "", "", fmt.Errorf("GraphQL: the answer isn't JSON: %v", err)
	}
	if doc.Data == nil || doc.Data.Repository == nil || doc.Data.Repository.PullRequest == nil {
		return "", "", errors.New("GraphQL: the answer has no pull request")
	}
	pr := doc.Data.Repository.PullRequest
	if pr.ReviewDecision != nil {
		decision = *pr.ReviewDecision
	}
	return decision, pr.HeadRefOid, nil
}

func Owners(codeowners []byte, p string) []string {
	return ownersOf(ownerRules(codeowners), p)
}
