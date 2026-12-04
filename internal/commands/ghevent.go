package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"proctor/internal/gitrepo"
	"proctor/internal/protdiff"
)

const maxEventBytes = 64 << 20

var fullSHA = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

var eventNames = "pull_request, pull_request_review, merge_group and push"

type ghEvent struct {
	name    string
	sha     string
	prHead  string
	base    string
	after   string
	labels  []string
	isPR    bool
	isGroup bool
}

type eventError struct {
	rule string
	msg  string
}

func (e *eventError) Error() string { return e.rule + ": " + e.msg }

func eventFail(rule, format string, args ...any) error {
	return &eventError{rule: rule, msg: fmt.Sprintf(format, args...)}
}

func eventExit(err error) int {
	var ee *eventError
	if errors.As(err, &ee) && ee.rule == "INT-09" {
		return exitIntegrity
	}
	return exitInvalid
}

func readRegularFile(p string, limit int64) ([]byte, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is a %s, not a regular file", p, describeMode(fi.Mode()))
	}
	if fi.Size() > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", p, limit)
	}
	f, err := os.OpenFile(p, os.O_RDONLY|noFollow|nonBlock, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !os.SameFile(fi, st) || !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s changed while being opened", p)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", p, limit)
	}
	return data, nil
}

func decodeOne(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(v); err != nil {
		return err
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("it holds more than one JSON value")
	}
	return nil
}

func readGitHubEvent() (*ghEvent, error) {
	name, path, sha := os.Getenv("GITHUB_EVENT_NAME"), os.Getenv("GITHUB_EVENT_PATH"), os.Getenv("GITHUB_SHA")
	if name == "" || path == "" || sha == "" {
		return nil, eventFail("MODE-07", "GITHUB_EVENT_NAME, GITHUB_EVENT_PATH and GITHUB_SHA must be set: this reads the event of the GitHub Actions job it runs in")
	}
	if !fullSHA.MatchString(sha) {
		return nil, eventFail("MODE-07", "GITHUB_SHA %q isn't a full commit ID; leave GITHUB_SHA as GitHub sets it", sha)
	}
	ev := &ghEvent{name: name, sha: sha}
	switch name {
	case "pull_request", "pull_request_review":
		ev.isPR = true
	case "merge_group":
		ev.isGroup = true
	case "push":
	default:
		return nil, eventFail("MODE-07", "the %s event doesn't say which base to compare with; Proctor reads %s, so run the workflow on one of those", name, eventNames)
	}
	data, err := readRegularFile(path, maxEventBytes)
	if err != nil {
		return nil, eventFail("MODE-07", "the event file (GITHUB_EVENT_PATH): %v; leave GITHUB_EVENT_PATH as GitHub sets it", err)
	}
	var doc struct {
		Before      *string `json:"before"`
		After       *string `json:"after"`
		PullRequest *struct {
			Head *struct {
				SHA *string `json:"sha"`
			} `json:"head"`
			Labels []struct {
				Name *string `json:"name"`
			} `json:"labels"`
		} `json:"pull_request"`
		MergeGroup *struct {
			BaseSHA *string `json:"base_sha"`
			HeadSHA *string `json:"head_sha"`
		} `json:"merge_group"`
	}
	if err := decodeOne(data, &doc); err != nil {
		return nil, eventFail("MODE-07", "the event file (GITHUB_EVENT_PATH) isn't one JSON object: %v; leave GITHUB_EVENT_PATH as GitHub sets it", err)
	}
	field := func(v *string, what string) (string, error) {
		if v == nil || *v == "" {
			return "", eventFail("MODE-07", "the %s event file has no %s; leave GITHUB_EVENT_PATH as GitHub sets it", name, what)
		}
		if !fullSHA.MatchString(*v) {
			return "", eventFail("MODE-07", "the %s event's %s %q isn't a full commit ID; leave GITHUB_EVENT_PATH as GitHub sets it", name, what, *v)
		}
		return *v, nil
	}
	switch {
	case ev.isPR:
		if doc.PullRequest == nil || doc.PullRequest.Head == nil {
			return nil, eventFail("MODE-07", "the %s event file has no pull_request.head; leave GITHUB_EVENT_PATH as GitHub sets it", name)
		}
		if ev.prHead, err = field(doc.PullRequest.Head.SHA, "pull_request.head.sha"); err != nil {
			return nil, err
		}
		for _, l := range doc.PullRequest.Labels {
			if l.Name == nil {
				return nil, eventFail("MODE-07", "the %s event file has a pull_request.labels entry without a name; leave GITHUB_EVENT_PATH as GitHub sets it", name)
			}
			ev.labels = append(ev.labels, *l.Name)
		}
	case ev.isGroup:
		if doc.MergeGroup == nil {
			return nil, eventFail("MODE-07", "the merge_group event file has no merge_group; leave GITHUB_EVENT_PATH as GitHub sets it")
		}
		if ev.base, err = field(doc.MergeGroup.BaseSHA, "merge_group.base_sha"); err != nil {
			return nil, err
		}
		if ev.after, err = field(doc.MergeGroup.HeadSHA, "merge_group.head_sha"); err != nil {
			return nil, err
		}
	default:
		if doc.Before != nil && strings.Trim(*doc.Before, "0") == "" && *doc.Before != "" {
			return nil, eventFail("MODE-07", "the push created the branch (its before is all zeros), so it has no base to compare with; run on pull requests or merge groups, or on pushes to a branch that exists")
		}
		if ev.base, err = field(doc.Before, "before"); err != nil {
			return nil, err
		}
		if ev.after, err = field(doc.After, "after"); err != nil {
			return nil, err
		}
	}
	if ev.after != "" && ev.after != sha {
		return nil, eventFail("MODE-07", "the %s event names commit %s, but GITHUB_SHA is %s; leave GITHUB_SHA and GITHUB_EVENT_PATH as GitHub sets them", name, ev.after, sha)
	}
	return ev, nil
}

func (ev *ghEvent) changeKind() (string, error) {
	var found []string
	for _, l := range ev.labels {
		if strings.HasPrefix(strings.ToLower(l), protdiff.KindLabelPrefix) {
			found = append(found, l)
		}
	}
	switch len(found) {
	case 0:
		return "", nil
	case 1:
		kind := strings.TrimPrefix(strings.ToLower(found[0]), protdiff.KindLabelPrefix)
		for _, k := range protdiff.Kinds {
			if k == kind {
				return kind, nil
			}
		}
		return "", eventFail("CHG-03", "the pull request's label %q names no change kind; use %s", found[0], kindLabels())
	}
	return "", eventFail("CHG-03", "the pull request has %d proctor: labels (%s); keep one of %s", len(found), strings.Join(quoteAll(found), ", "), kindLabels())
}

func kindLabels() string {
	var out []string
	for _, k := range protdiff.Kinds {
		out = append(out, protdiff.KindLabelPrefix+k)
	}
	return strings.Join(out, ", ")
}

func quoteAll(list []string) []string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = fmt.Sprintf("%q", s)
	}
	return out
}

func (ev *ghEvent) commits(repo *gitrepo.Repo, head string) (base, prHead string, err error) {
	if head != ev.sha {
		return "", "", eventFail("INT-09", "the commit checked out is %s, but GITHUB_SHA, the commit the %s event is about, is %s; check out GITHUB_SHA, as actions/checkout does by default", head, ev.name, ev.sha)
	}
	if ev.isPR {
		prHead, err = repo.ResolveCommit(ev.prHead)
		if err != nil {
			return "", "", eventFail("INT-09", "pull request head: %v", err)
		}
		base, err = protdiff.BaseForTestMerge(repo, head, prHead)
		if err != nil {
			return "", "", eventFail("INT-09", "%v", err)
		}
		return base, prHead, nil
	}
	what, why := "the push's before", "a force push, or a clone without their common history: check out with fetch-depth: 0"
	if ev.isGroup {
		what, why = "the merge group's base_sha", "a clone without their common history: check out with fetch-depth: 0"
	}
	base, err = repo.ResolveCommit(ev.base)
	if err != nil {
		return "", "", eventFail("INT-09", "%s: %v", what, err)
	}
	if base == head {
		return "", "", eventFail("INT-09", "%s is the tested commit %s itself, so there is nothing to compare; run on an event whose base differs from the commit it tests", what, head)
	}
	bases, err := repo.MergeBases(base, head)
	if err != nil {
		return "", "", eventFail("INT-09", "%v", err)
	}
	if len(bases) != 1 || bases[0] != base {
		return "", "", eventFail("INT-09", "%s, %s, isn't an ancestor of the tested commit %s (%s)", what, base, head, why)
	}
	return base, "", nil
}

func newCICmd(stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ci",
		Short: "Read what a GitHub Actions job is about from its event",
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SetOut(stderr)
			_ = cmd.Help()
			return exitCode(exitInvalid)
		},
	}
	var repoDir string
	base := &cobra.Command{
		Use:   "base",
		Short: "Print the base commit of this GitHub Actions job's pull request, merge group or push, checked against the checkout",
		Long: `Reads GITHUB_EVENT_NAME, GITHUB_EVENT_PATH and GITHUB_SHA and prints the base commit to compare
the checked-out commit with: for pull_request and pull_request_review, the first parent of GitHub's
test merge, after checking that its second parent is the pull request head; for merge_group,
merge_group.base_sha; for push, before. A merge group's or push's base must be an ancestor of the
checked-out commit, and a push that created the branch has none. Any other event exits 3.

Run it before any code from the pull request runs on the job's host, which could rewrite the
event file. See docs/guides/ci-github.md.`,
		Example: `  echo "base=$(proctor ci base)" >> "$GITHUB_OUTPUT"`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return exitWith(ciBase(repoDir, stdout, stderr))
		},
	}
	base.Flags().StringVarP(&repoDir, "repo", "r", ".", "repository directory")
	cmd.AddCommand(base)
	return cmd
}

func ciBase(repoDir string, stdout, stderr io.Writer) int {
	ev, err := readGitHubEvent()
	if err != nil {
		fmt.Fprintf(stderr, "proctor ci base: %s\n", safe(err.Error()))
		return eventExit(err)
	}
	repo, err := gitrepo.Open(repoDir)
	if err != nil {
		fmt.Fprintf(stderr, "proctor: %s\n", safe(err.Error()))
		return exitInvalid
	}
	head, err := repo.ResolveCommit("HEAD")
	if err != nil {
		fmt.Fprintf(stderr, "proctor ci base: INT-09: the checkout: %s; run it in a Git checkout of the commit the event is about\n", safe(err.Error()))
		return exitIntegrity
	}
	base, _, err := ev.commits(repo, head)
	if err != nil {
		fmt.Fprintf(stderr, "proctor ci base: %s\n", safe(err.Error()))
		return eventExit(err)
	}
	fmt.Fprintln(stdout, base)
	return exitOK
}
