package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/github"
	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/protdiff"
)

type approvalOptions struct {
	repo, config, label string
	owners              []string
	nearest             bool
}

type approvalResult struct {
	ApprovedHead     *string  `json:"approved_head"`
	How              string   `json:"how,omitempty"`
	By               []string `json:"by,omitempty"`
	At               string   `json:"at,omitempty"`
	ProtectedChanges int      `json:"protected_changes"`
	SuppressionFiles int      `json:"suppression_files"`
	Reason           string   `json:"reason,omitempty"`
}

const (
	approvedByReview = "review"
	approvedByLabel  = "label"
	approvedByGroup  = "merge_group"
)

func newCIApprovalCmd(stdout, stderr io.Writer) *cobra.Command {
	var o approvalOptions
	cmd := &cobra.Command{
		Use:   "approval",
		Short: "Print whether a code owner approved this job's pull request head, as JSON",
		Long: `Reads the job's event as run --github-event does, counts the protected changes between the base
and the checked-out commit from Git objects, as proctor diff does, and the files a cli command's
program or fixed args name that it changes, protected or not, as run's INT-23 check does, and
the files outside the protected paths that gain a lint or type-check suppression, as run's
INT-26 check does, and asks GitHub's API, with GITHUB_TOKEN, whether the pull request head is
approved:

  - by review: every changed protected file, or, when there is none, every changed file a cli
    command names, and every file that gains a suppression, has an approval of the head itself,
    the reviewer's latest review, by a user its rule in the base commit's CODEOWNERS names, a
    named or suppressing file no rule gives an owner counting as owned by proctor.yaml's owners,
    since proctor.yaml declares the command and the protected files; a file a team owns counts
    when the base branch's rules require code-owner review, at least one approval and dismissal
    of stale approvals, and GitHub's review decision for the head is APPROVED, since a job's
    token can't list a team's members;
  - by label, with --label NAME: the label is on the pull request, and the last time it was
    added was by an allowed actor (--owner LOGIN, or else a user CODEOWNERS names for every file
    review would count), after the head was pushed: after this workflow's first run for the head
    since the pull request was opened and since its last force push.

A merge group is approved, since only pull requests that met the branch's rules join one, and a
tested commit that changes neither a protected file nor one a cli command names, and adds no
suppression, needs no approval. It prints one JSON object: approved_head, the commit for run
--approved-head, or null with reason; how (review, label or merge_group), by, at,
protected_changes and suppression_files. The token needs contents: read and pull-requests: read,
and actions: read with --label. GITHUB_API_URL and GITHUB_GRAPHQL_URL name the API.

Exit codes: 0 decided, approved or not; 2 GitHub's API failed; 3 a bad flag, such as a -c that
isn't a clean path, or without -c a nearest proctor.yaml that differs in the base or tested
commit (MODE-01), a bad event or variable (MODE-07), or a tested proctor.yaml of
another release series (INT-22); 4 the checkout doesn't match the event (INT-09), the clone
lacks a commit (INT-08), or the tested commit's proctor.yaml can't be read, under the rule
validate gives, or its cli policy can't (INT-23). See docs/guides/ci-github.md.`,
		Example: `  approved=$(proctor ci approval --label review-override --owner octocat |
    jq -r '.approved_head // empty')`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			o.nearest = !cmd.Flags().Changed("config")
			return exitWith(ciApproval(cmd.Context(), o, stdout, stderr))
		},
	}
	f := cmd.Flags()
	f.StringVarP(&o.repo, "repo", "r", ".", "repository folder")
	addConfigFlag(f, &o.config, ", whose protected files, and files its cli commands name, count")
	f.StringVar(&o.label, "label", "", "a label that approves the head when an allowed actor added it after the head's last push, such as review-override")
	f.StringArrayVar(&o.owners, "owner", nil, "a GitHub login allowed to approve with --label; repeat for more; without it, a user CODEOWNERS names for every file review would count")
	return cmd
}

func ciApproval(ctx context.Context, o approvalOptions, stdout, stderr io.Writer) int {
	fail := func(code int, format string, args ...any) int {
		fmt.Fprintf(stderr, "proctor ci approval: %s\n", safe(fmt.Sprintf(format, args...)))
		return code
	}
	for _, l := range o.owners {
		if !loginPattern.MatchString(strings.TrimPrefix(l, "@")) {
			return fail(exitInvalid, "--owner %q isn't a GitHub login", l)
		}
	}
	if len(o.owners) > 0 && o.label == "" {
		return fail(exitInvalid, "--owner names who may add --label, so give --label too")
	}
	if msg := integrity.ConfigPathProblem(o.config); msg != "" {
		return fail(exitInvalid, "MODE-01: %s", msg)
	}
	ev, err := readGitHubEvent()
	if err != nil {
		return fail(eventExit(err), "%s", err.Error())
	}
	if !ev.isPR && !ev.isGroup {
		return fail(exitInvalid, "MODE-07: a %s event has no pull request to approve; run it on pull_request, pull_request_review or merge_group", ev.name)
	}
	repo, err := gitrepo.Open(ctx, o.repo)
	if err != nil {
		return fail(openCode(err), "%s", openRefusal(err))
	}
	defer closeRepo(repo, "proctor ci approval", stderr)
	head, err := repo.ResolveCommit("HEAD")
	if err != nil {
		return fail(exitIntegrity, "%s: the checkout: %s; run it in a Git checkout of the commit the event is about", commitRule(err), err.Error())
	}
	base, prHead, err := ev.commits(repo, head, checkedOut)
	if err != nil {
		return fail(eventExit(err), "%s", err.Error())
	}
	if o.nearest {
		if msg := nearestDiffers(repo, o.repo, o.config, namedCommit{"the base commit", base}, namedCommit{"the tested commit", head}); msg != "" {
			return fail(exitInvalid, "%s", msg)
		}
	}
	ch, err := protdiff.Compute(repo, base, head, o.config)
	if refused, ok := errors.AsType[*protdiff.RequiresError](err); ok {
		return fail(exitInvalid, "%s", refused.Error())
	}
	if missing, ok := errors.AsType[*protdiff.MissingConfigError](err); ok {
		return fail(exitIntegrity, "INT-01: %s", missing.Error())
	}
	if err != nil {
		return fail(exitIntegrity, "INT-08: %v; check that this clone has both commits, and fetch them if not", err)
	}
	suppressed := suppressionFiles(ch)
	res := &approvalResult{ProtectedChanges: ch.Count(), SuppressionFiles: len(suppressed)}
	var named []string
	if !ev.isGroup {
		named, err = cliNamedChanges(repo, base, head, o.config)
		var unread *policyUnreadable
		switch {
		case errors.As(err, &unread):
			return fail(exitIntegrity, "INT-23: %v, so the files its commands name can't be compared with the base; fix the cli driver's policy in proctor.yaml so validate accepts it", err)
		case err != nil:
			return fail(exitIntegrity, "%v", err)
		}
	}
	switch {
	case ev.isGroup:
		res.ApprovedHead, res.How = &head, approvedByGroup
		res.Reason = "a merge group holds only pull requests that met the branch's rules"
	case ch.Count() == 0 && len(named) == 0 && len(suppressed) == 0:
		res.Reason = "the tested commit makes no protected change, changes no file a cli command's program or arguments name, and adds no lint or type-check suppression in application code, so nothing needs approval"
	default:
		codeowners, _, err := baseCodeowners(repo, base)
		if err != nil {
			return fail(exitIntegrity, "INT-08: %v", err)
		}
		api := &github.API{Client: github.Client(15 * time.Second), URL: os.Getenv("GITHUB_API_URL"), GraphQL: os.Getenv("GITHUB_GRAPHQL_URL"), Repo: os.Getenv("GITHUB_REPOSITORY"), Token: os.Getenv("GITHUB_TOKEN")}
		if api.URL == "" {
			api.URL = "https://api.github.com"
		}
		if api.GraphQL == "" {
			api.GraphQL = strings.TrimRight(api.URL, "/") + "/graphql"
		}
		if api.Token == "" || api.Repo == "" {
			return fail(exitInvalid, "MODE-07: GITHUB_TOKEN and GITHUB_REPOSITORY must be set: the job's token, with contents: read and pull-requests: read, asks GitHub for the reviews; pass the job's token as GITHUB_TOKEN, and leave GITHUB_REPOSITORY as GitHub sets it")
		}
		if err := github.CheckRepository(api.Repo); err != nil {
			return fail(exitInvalid, "MODE-07: GITHUB_REPOSITORY %v; leave it as GitHub sets it", err)
		}
		if ev.number <= 0 {
			return fail(exitInvalid, "MODE-07: the %s event file has no pull_request.number; leave GITHUB_EVENT_PATH as GitHub sets it", ev.name)
		}
		paths, declared := approvalPaths(ch, named, suppressed)
		if err := decideApproval(ctx, api, ev, prHead, codeowners, paths, declared, o, res); err != nil {
			return fail(exitError, "INT-23: asking GitHub: %v; %s", err, apiFailFix(err, api))
		}
	}
	data, err := json.Marshal(res)
	if err != nil {
		return fail(exitError, "%v", err)
	}
	if _, err := fmt.Fprintln(stdout, string(data)); err != nil {
		return fail(exitError, "writing the decision: %v", err)
	}
	return exitOK
}

func apiFailFix(err error, api *github.API) string {
	if se, ok := errors.AsType[*github.StatusError](err); ok {
		switch se.Code {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
			return "check that the job's token has contents: read, pull-requests: read and, with --label, actions: read, and run again"
		}
		return "GitHub's API failed; run the job again"
	}
	if _, ok := errors.AsType[*github.TransportError](err); ok {
		return fmt.Sprintf("check that the job can reach GitHub's API at GITHUB_API_URL (%s) and GITHUB_GRAPHQL_URL (%s), and run again", api.URL, api.GraphQL)
	}
	return fmt.Sprintf("check that GITHUB_API_URL (%s) and GITHUB_GRAPHQL_URL (%s) name GitHub's API, and run again", api.URL, api.GraphQL)
}

func baseCodeowners(repo *gitrepo.Repo, base string) (*github.Codeowners, string, error) {
	tree, err := repo.Tree(base)
	if err != nil {
		return nil, "", fmt.Errorf("reading the base commit's CODEOWNERS: %v; check that this clone has the base commit, and fetch it if not", err)
	}
	owners, file, err := codeownersAt(repo, tree)
	if err != nil {
		return nil, "", fmt.Errorf("at the base commit: %v", err)
	}
	return owners, file, nil
}

func codeownersAt(src protdiff.Source, tree map[string]gitrepo.Entry) (*github.Codeowners, string, error) {
	for _, p := range integrity.CodeownersPaths {
		e, ok := tree[p]
		if !ok || !e.Regular() {
			continue
		}
		data, err := src.Blob(e.OID)
		if err != nil {
			return nil, p, fmt.Errorf("reading %s: %v", p, err)
		}
		owners, err := github.ParseCodeowners(data)
		if err != nil {
			return nil, p, fmt.Errorf("%s: %v", p, err)
		}
		return owners, p, nil
	}
	return &github.Codeowners{}, "", nil
}

func suppressionFiles(ch *protdiff.Result) []string {
	var paths []string
	for _, s := range ch.Suppressions() {
		paths = append(paths, s.Path)
	}
	sort.Strings(paths)
	return slices.Compact(paths)
}

func approvalPaths(ch *protdiff.Result, named, suppressed []string) (paths []string, declared map[string]bool) {
	declared = map[string]bool{}
	if ch.Count() == 0 {
		paths = append(paths, named...)
		for _, p := range named {
			declared[p] = true
		}
	}
	for _, f := range ch.Files {
		paths = append(paths, f.Path)
		if f.From != "" {
			paths = append(paths, f.From)
		}
	}
	paths = append(paths, suppressed...)
	for _, p := range suppressed {
		declared[p] = true
	}
	sort.Strings(paths)
	return slices.Compact(paths), declared
}

func cliNamedChanges(repo *gitrepo.Repo, base, head, configPath string) ([]string, error) {
	src, err := integrity.NewCommitSource(repo, head)
	if err != nil {
		return nil, fmt.Errorf("INT-08: reading the tested commit: %v; check that this clone has it, and fetch it if not", err)
	}
	rep := integrity.LoadConfig(src, configPath)
	if rep.Config == nil {
		rule, why := "INT-15", "it doesn't decode; fix it so validate accepts it"
		if len(rep.Findings) > 0 {
			rule, why = rep.Findings[0].Rule, rep.Findings[0].Message
		}
		return nil, fmt.Errorf("%s: the tested commit's %s can't be read, so the files its cli commands name can't be compared with the base: %s", rule, configPath, why)
	}
	drivers := cliDrivers(rep.Config)
	if len(drivers) == 0 {
		return nil, nil
	}
	files, err := cliFilesChanged(repo, base, head, rep.Config, drivers)
	var unread *policyUnreadable
	switch {
	case errors.As(err, &unread):
		return nil, err
	case err != nil:
		return nil, fmt.Errorf("INT-08: comparing the files the cli commands name with the base: %v; check that this clone has both commits, and fetch them if not", err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.path)
	}
	return paths, nil
}

func ownerSets(codeowners *github.Codeowners, paths []string, declared map[string]bool, config string) (users map[string][]string, teams map[string]bool) {
	users, teams = map[string][]string{}, map[string]bool{}
	for _, p := range paths {
		owners := codeowners.Owners(p)
		if len(owners) == 0 && declared[p] {
			owners = codeowners.Owners(config)
		}
		for _, o := range owners {
			login := strings.ToLower(strings.TrimPrefix(o, "@"))
			switch {
			case !strings.HasPrefix(o, "@"):
			case strings.Contains(login, "/"):
				teams[p] = true
			default:
				users[p] = append(users[p], login)
			}
		}
	}
	return users, teams
}

func decideApproval(ctx context.Context, api *github.API, ev *ghEvent, prHead string, codeowners *github.Codeowners, paths []string, declared map[string]bool, o approvalOptions, res *approvalResult) error {
	users, teams := ownerSets(codeowners, paths, declared, o.config)
	reviews, err := api.Reviews(ctx, ev.number)
	if err != nil {
		return err
	}
	latest := map[string]github.Review{}
	for _, r := range reviews {
		login := strings.ToLower(r.User.Login)
		switch r.State {
		case "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			if prev, ok := latest[login]; !ok || !r.SubmittedAt.Before(prev.SubmittedAt) {
				latest[login] = r
			}
		}
	}
	approvers := map[string]github.Review{}
	stale := 0
	for login, r := range latest {
		switch {
		case r.State != "APPROVED":
		case r.CommitID != prHead:
			stale++
		default:
			approvers[login] = r
		}
	}
	decision, teamNote, asked := "", "", false
	var missing []string
	var by []string
	var at time.Time
	for _, p := range paths {
		ok := false
		for _, u := range users[p] {
			if r, approved := approvers[u]; approved {
				ok = true
				if !slices.Contains(by, u) {
					by = append(by, u)
				}
				if r.SubmittedAt.After(at) {
					at = r.SubmittedAt
				}
			}
		}
		if !ok && teams[p] && len(approvers) > 0 {
			if !asked {
				asked = true
				enforced := false
				if ev.baseRef != "" {
					rules, err := api.BranchRules(ctx, ev.baseRef)
					if err != nil {
						return err
					}
					enforced = github.CodeOwnerReviewEnforced(rules)
				}
				if !enforced {
					decision = "not enforced"
					teamNote = fmt.Sprintf("a file a team owns counts only when GitHub's rules for the base branch %q require code-owner review, at least one approval and dismissal of stale approvals, since only then does GitHub's review decision show that a code owner approved this head, and its rules don't", ev.baseRef)
				} else {
					d, h, err := api.ReviewDecision(ctx, ev.number)
					if err != nil {
						return err
					}
					decision = d
					if h != prHead {
						decision = "for another head"
					}
				}
			}
			ok = decision == "APPROVED"
		}
		if !ok {
			missing = append(missing, p)
		}
	}
	if len(missing) == 0 {
		head := prHead
		sort.Strings(by)
		if len(by) == 0 {
			for login, r := range approvers {
				by = append(by, login)
				if r.SubmittedAt.After(at) {
					at = r.SubmittedAt
				}
			}
			sort.Strings(by)
		}
		res.ApprovedHead, res.How, res.By, res.At = &head, approvedByReview, by, at.UTC().Format(time.RFC3339)
		return nil
	}
	reason := fmt.Sprintf("no code owner approved head %s for %s", prHead, strings.Join(firstN(missing, 10), ", "))
	var unowned []string
	for _, p := range missing {
		if len(users[p]) == 0 && !teams[p] {
			unowned = append(unowned, p)
		}
	}
	if len(unowned) > 0 {
		reason += fmt.Sprintf("; no rule in the base commit's CODEOWNERS names a GitHub user or team for %s (an email address isn't counted), so no review approves it, and only --label with --owner can", strings.Join(firstN(unowned, 10), ", "))
	}
	if teamNote != "" {
		reason += "; " + teamNote
	}
	if stale > 0 {
		reason += fmt.Sprintf("; %s approved an earlier head only, which doesn't count after a push", plural.Count(stale, "reviewer"))
	}
	if o.label == "" {
		res.Reason = reason
		return nil
	}
	why, err := labelApproval(ctx, api, ev, prHead, users, paths, o, res)
	if err != nil {
		return err
	}
	if res.ApprovedHead == nil {
		res.Reason = reason + "; " + why
	}
	return nil
}

func labelApproval(ctx context.Context, api *github.API, ev *ghEvent, prHead string, users map[string][]string, paths []string, o approvalOptions, res *approvalResult) (string, error) {
	labels, err := api.Labels(ctx, ev.number)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(labels, func(l github.Label) bool { return l.Name == o.label }) {
		return fmt.Sprintf("the pull request doesn't have the label %s", o.label), nil
	}
	events, err := api.IssueEvents(ctx, ev.number)
	if err != nil {
		return "", err
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].CreatedAt.Before(events[j].CreatedAt) })
	var added *github.IssueEvent
	var forced time.Time
	for i := range events {
		e := &events[i]
		switch {
		case e.Event == "head_ref_force_pushed":
			forced = e.CreatedAt
		case e.Label == nil || e.Label.Name != o.label:
		case e.Event == "labeled":
			added = e
		case e.Event == "unlabeled":
			added = nil
		}
	}
	if added == nil {
		return fmt.Sprintf("GitHub's events don't show who added the label %s", o.label), nil
	}
	actor := strings.ToLower(added.Actor.Login)
	if !labelActorAllowed(actor, users, paths, o.owners) {
		allowed := "a user CODEOWNERS names for every file review would count"
		if len(o.owners) > 0 {
			allowed = strings.Join(o.owners, ", ")
		}
		return fmt.Sprintf("%s added the label %s, and only %s may", added.Actor.Login, o.label, allowed), nil
	}
	runs, err := api.Runs(ctx, prHead)
	if err != nil {
		return "", err
	}
	if ev.opened.IsZero() {
		return "the event file doesn't say when the pull request was opened (pull_request.created_at), so a run of head " + prHead + " from before it can't be told apart; leave GITHUB_EVENT_PATH as GitHub sets it", nil
	}
	since := ev.opened
	if forced.After(since) {
		since = forced
	}
	workflow := os.Getenv("GITHUB_WORKFLOW")
	var pushed time.Time
	for _, r := range runs {
		if r.HeadSHA != prHead || (r.Event != "pull_request" && r.Event != "pull_request_review") || (workflow != "" && r.Name != workflow) ||
			(ev.headRef != "" && r.HeadBranch != ev.headRef) || (ev.headRepo != "" && !strings.EqualFold(r.HeadRepository.FullName, ev.headRepo)) ||
			r.CreatedAt.Before(since) {
			continue
		}
		if pushed.IsZero() || r.CreatedAt.Before(pushed) {
			pushed = r.CreatedAt
		}
	}
	if pushed.IsZero() {
		return fmt.Sprintf("GitHub lists no run of this workflow for head %s since %s, when the pull request was opened or last force-pushed, so when the head was last pushed isn't known", prHead, since.UTC().Format(time.RFC3339)), nil
	}
	if !added.CreatedAt.After(pushed) {
		when := "before"
		if added.CreatedAt.Equal(pushed) {
			when = "in the same second as"
		}
		return fmt.Sprintf("%s added the label %s at %s, %s this workflow's first run for head %s after its latest push, at %s, so it may predate the push; add it again", added.Actor.Login, o.label, added.CreatedAt.UTC().Format(time.RFC3339), when, prHead, pushed.UTC().Format(time.RFC3339)), nil
	}
	head := prHead
	res.ApprovedHead, res.How, res.By, res.At = &head, approvedByLabel, []string{added.Actor.Login}, added.CreatedAt.UTC().Format(time.RFC3339)
	return "", nil
}

func labelActorAllowed(actor string, users map[string][]string, paths []string, owners []string) bool {
	if len(owners) > 0 {
		return slices.ContainsFunc(owners, func(o string) bool { return strings.EqualFold(strings.TrimPrefix(o, "@"), actor) })
	}
	for _, p := range paths {
		if !slices.Contains(users[p], actor) {
			return false
		}
	}
	return len(paths) > 0
}

var loginPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
