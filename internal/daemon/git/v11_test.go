package git

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/watchfire-io/watchfire/internal/daemon/diff"
)

func stubDiff(t *testing.T) {
	t.Helper()
	prev := diffStatsFn
	diffStatsFn = func(string, string, int) (*diff.FileDiffSet, error) { return &diff.FileDiffSet{}, nil }
	t.Cleanup(func() { diffStatsFn = prev })
}

// A fork workflow: push to the user's fork, open the PR on the upstream
// repository with the head qualified by the fork owner.
func TestOpenPRForkWorkflow(t *testing.T) {
	logPath := withFakeGH(t, "")
	stubDiff(t)
	repo := newTempGitRepo(t, "https://github.com/elastic/kibana.git")
	mustGit(t, repo, "remote", "add", "fork", "https://github.com/me/kibana.git")
	mustGit(t, repo, "branch", "fix/9-crash")

	bare := t.TempDir()
	mustGit(t, bare, "init", "--bare")
	mustGit(t, repo, "config", "url."+bare+".pushInsteadOf", "https://github.com/me/kibana.git")

	res, err := OpenPR(context.Background(), OpenPROptions{
		ProjectPath: repo,
		ProjectID:   "p",
		TaskNumber:  9,
		TaskTitle:   "Crash on empty input",
		CompletedAt: time.Now(),
		Branch:      "fix/9-crash",
		PushRemote:  "fork",
		BaseRepo:    "elastic/kibana",
		BaseBranch:  "main",
		Title:       "Crash on empty input",
		ClosesIssue: "elastic/kibana#9",
	})
	if err != nil {
		t.Fatalf("OpenPR: %v", err)
	}
	if res.Branch != "fix/9-crash" {
		t.Errorf("Branch = %q", res.Branch)
	}
	// The branch went to the fork, not to origin.
	if out, _ := runGit(bare, "rev-parse", "--verify", "refs/heads/fix/9-crash"); out == "" {
		t.Errorf("branch was not pushed to the fork remote")
	}

	logBytes, _ := os.ReadFile(logPath) //nolint:gosec // test-controlled
	log := string(logBytes)
	for _, want := range []string{
		"repos/elastic/kibana/pulls",
		"head=me:fix/9-crash",
		"base=main",
		"title=Crash on empty input",
		"body=Closes elastic/kibana#9",
		"draft=false",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("gh call missing %q\n%s", want, log)
		}
	}
	if strings.Contains(log, "[task 0009]") {
		t.Errorf("managed PR title must not carry the [task N] prefix")
	}
}

func TestOpenPRRejectsMalformedBaseRepo(t *testing.T) {
	withFakeGH(t, "")
	stubDiff(t)
	repo := newTempGitRepo(t, "https://github.com/owner/repo.git")
	bare := t.TempDir()
	mustGit(t, bare, "init", "--bare")
	mustGit(t, repo, "config", "url."+bare+".pushInsteadOf", "https://github.com/owner/repo.git")
	mustGit(t, repo, "branch", "watchfire/0001")
	_, err := OpenPR(context.Background(), OpenPROptions{
		ProjectPath: repo, TaskNumber: 1, TaskTitle: "x", BaseRepo: "not-a-repo",
	})
	if err == nil || !strings.Contains(err.Error(), "owner/name") {
		t.Fatalf("err = %v", err)
	}
}

func TestBuildIssueQuery(t *testing.T) {
	cases := []struct {
		opts ListIssuesOptions
		want string
	}{
		{ListIssuesOptions{Repo: "a/b"}, "repo:a/b is:issue is:open"},
		{ListIssuesOptions{Repo: "a/b", State: "closed"}, "repo:a/b is:issue is:closed"},
		{ListIssuesOptions{Repo: "a/b", State: "all"}, "repo:a/b is:issue"},
		{
			ListIssuesOptions{Repo: "a/b", Labels: []string{"bug", "good first issue"}, Assignee: "@me", Query: "crash"},
			`repo:a/b is:issue is:open label:"bug" label:"good first issue" assignee:@me crash`,
		},
	}
	for _, c := range cases {
		if got := BuildIssueQuery(c.opts); got != c.want {
			t.Errorf("BuildIssueQuery(%+v)\n got %q\nwant %q", c.opts, got, c.want)
		}
	}
}

func TestListIssuesSkipsPullRequests(t *testing.T) {
	logPath := withFakeGH(t, "")
	issues, err := ListIssues(context.Background(), t.TempDir(), ListIssuesOptions{Repo: "owner/repo", Labels: []string{"bug"}, Limit: 500})
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(issues) != 2 || issues[0].Number != 12 || issues[1].Number != 15 {
		t.Fatalf("issues = %+v, want #12 and #15 (the PR filtered out)", issues)
	}
	if issues[0].Labels[0] != "bug" || issues[0].Assignees[0] != "me" {
		t.Errorf("labels/assignees not parsed: %+v", issues[0])
	}
	logBytes, _ := os.ReadFile(logPath) //nolint:gosec // test-controlled
	if !strings.Contains(string(logBytes), "per_page=100") {
		t.Errorf("limit not clamped to 100:\n%s", logBytes)
	}
}

func TestListIssuesNeedsGH(t *testing.T) {
	withFakeGH(t, "unauthenticated")
	if _, err := ListIssues(context.Background(), t.TempDir(), ListIssuesOptions{Repo: "owner/repo"}); err == nil {
		t.Fatal("expected an error when gh is not authenticated")
	}
	if _, err := ListIssues(context.Background(), t.TempDir(), ListIssuesOptions{Repo: "norepo"}); err == nil {
		t.Fatal("expected an error for a repo without an owner")
	}
}

func TestGetIssueWithComments(t *testing.T) {
	withFakeGH(t, "")
	is, err := GetIssue(context.Background(), t.TempDir(), "owner/repo", 12, true, "")
	if err != nil {
		t.Fatalf("GetIssue: %v", err)
	}
	if is.Number != 12 || is.Title != "Issue 12 title" || len(is.Comments) != 2 {
		t.Fatalf("issue = %+v", is)
	}
	prompt := IssueTaskPrompt("owner/repo", is)
	for _, want := range []string{"Body of issue 12.", "owner/repo#12", "https://github.com/owner/repo/issues/12", "Labels: bug", "**@alice:**", "Happens on Linux too."} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "@bot") {
		t.Errorf("empty comment was rendered:\n%s", prompt)
	}
}

func TestGetIssueRejectsPullRequestsAndMissing(t *testing.T) {
	withFakeGH(t, "")
	if _, err := GetIssue(context.Background(), t.TempDir(), "owner/repo", 13, false, ""); err == nil || !strings.Contains(err.Error(), "pull request") {
		t.Errorf("PR accepted as an issue: %v", err)
	}
	if _, err := GetIssue(context.Background(), t.TempDir(), "owner/repo", 404, false, ""); err == nil {
		t.Errorf("missing issue did not error")
	}
}

func runGit(dir string, args ...string) (string, error) {
	cmd := commandContext(context.Background(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}
