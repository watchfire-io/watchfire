package git

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Issue is the subset of a GitHub issue Watchfire imports into a task.
type Issue struct {
	Number    int
	Title     string
	URL       string
	State     string
	Body      string
	Labels    []string
	Assignees []string
	Comments  []IssueComment
}

// IssueComment is one comment on an issue.
type IssueComment struct {
	Author string
	Body   string
}

// ListIssuesOptions filters ListIssues. Repo is "owner/name".
type ListIssuesOptions struct {
	Repo     string
	Query    string   // free-text search terms and/or GitHub search qualifiers
	Labels   []string // every label must be present
	Assignee string   // login, or "@me"
	State    string   // "open" (default) | "closed" | "all"
	Limit    int      // default 30, max 100
	Hostname string   // GitHub Enterprise host; empty = github.com
}

type ghIssue struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	HTMLURL string `json:"html_url"`
	State   string `json:"state"`
	Body    string `json:"body"`
	Labels  []struct {
		Name string `json:"name"`
	} `json:"labels"`
	Assignees []struct {
		Login string `json:"login"`
	} `json:"assignees"`
	PullRequest *json.RawMessage `json:"pull_request"`
}

func (g ghIssue) toIssue() Issue {
	is := Issue{Number: g.Number, Title: g.Title, URL: g.HTMLURL, State: g.State, Body: g.Body}
	for _, l := range g.Labels {
		is.Labels = append(is.Labels, l.Name)
	}
	for _, a := range g.Assignees {
		is.Assignees = append(is.Assignees, a.Login)
	}
	return is
}

// BuildIssueQuery assembles the GitHub search query for ListIssues.
// Exported so the CLI can show the query it ran and tests can pin it.
func BuildIssueQuery(opts ListIssuesOptions) string {
	parts := []string{"repo:" + opts.Repo, "is:issue"}
	switch strings.ToLower(strings.TrimSpace(opts.State)) {
	case "", "open":
		parts = append(parts, "is:open")
	case "closed":
		parts = append(parts, "is:closed")
	}
	for _, l := range opts.Labels {
		if l = strings.TrimSpace(l); l != "" {
			parts = append(parts, `label:"`+strings.ReplaceAll(l, `"`, "")+`"`)
		}
	}
	if a := strings.TrimSpace(opts.Assignee); a != "" {
		parts = append(parts, "assignee:"+a)
	}
	if q := strings.TrimSpace(opts.Query); q != "" {
		parts = append(parts, q)
	}
	return strings.Join(parts, " ")
}

// ghAPI runs `gh api` and returns stdout.
func ghAPI(ctx context.Context, dir, hostname string, args ...string) ([]byte, error) {
	full := append([]string{"api"}, args...)
	if hostname != "" {
		full = append([]string{"--hostname", hostname}, full...)
	}
	cmd := commandContext(ctx, "gh", full...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("gh api failed: %v (stderr: %s)", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// ListIssues searches a repository's issues through the `gh` CLI (the same
// authentication the PR path uses). Pull requests are never returned.
func ListIssues(ctx context.Context, projectPath string, opts ListIssuesOptions) ([]Issue, error) {
	if !strings.Contains(opts.Repo, "/") {
		return nil, fmt.Errorf("repository %q must be owner/name", opts.Repo)
	}
	if err := verifyGHCLI(ctx, opts.Hostname); err != nil {
		return nil, err
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	out, err := ghAPI(ctx, projectPath, opts.Hostname, "-X", "GET", "search/issues",
		"-f", "q="+BuildIssueQuery(opts),
		"-f", "sort=updated",
		"-f", "order=desc",
		"-F", "per_page="+strconv.Itoa(limit))
	if err != nil {
		return nil, err
	}
	var resp struct {
		Items []ghIssue `json:"items"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, fmt.Errorf("parse issue search response: %w", err)
	}
	issues := make([]Issue, 0, len(resp.Items))
	for i := range resp.Items {
		it := &resp.Items[i]
		if it.PullRequest != nil {
			continue
		}
		issues = append(issues, it.toIssue())
	}
	return issues, nil
}

// GetIssue fetches one issue, optionally with its comments (first 50).
func GetIssue(ctx context.Context, projectPath, repo string, number int, withComments bool, hostname string) (*Issue, error) {
	if !strings.Contains(repo, "/") {
		return nil, fmt.Errorf("repository %q must be owner/name", repo)
	}
	if err := verifyGHCLI(ctx, hostname); err != nil {
		return nil, err
	}
	out, err := ghAPI(ctx, projectPath, hostname, fmt.Sprintf("repos/%s/issues/%d", repo, number))
	if err != nil {
		return nil, err
	}
	var g ghIssue
	if err := json.Unmarshal(out, &g); err != nil {
		return nil, fmt.Errorf("parse issue #%d: %w", number, err)
	}
	if g.Number == 0 {
		return nil, fmt.Errorf("issue #%d not found in %s", number, repo)
	}
	if g.PullRequest != nil {
		return nil, fmt.Errorf("#%d in %s is a pull request, not an issue", number, repo)
	}
	is := g.toIssue()
	if withComments {
		cOut, cErr := ghAPI(ctx, projectPath, hostname, "-X", "GET",
			fmt.Sprintf("repos/%s/issues/%d/comments", repo, number), "-F", "per_page=50")
		if cErr == nil {
			var raw []struct {
				Body string `json:"body"`
				User struct {
					Login string `json:"login"`
				} `json:"user"`
			}
			if json.Unmarshal(cOut, &raw) == nil {
				for _, c := range raw {
					is.Comments = append(is.Comments, IssueComment{Author: c.User.Login, Body: c.Body})
				}
			}
		}
	}
	return &is, nil
}

// IssueTaskPrompt renders an issue into the prompt of the task created for
// it: the issue body, a source line, and any comments that were fetched.
func IssueTaskPrompt(repo string, is *Issue) string {
	var b strings.Builder
	body := strings.TrimSpace(is.Body)
	if body == "" {
		body = "_(the issue has no description)_"
	}
	b.WriteString(body)
	fmt.Fprintf(&b, "\n\n---\nImported from GitHub issue %s#%d: %s", repo, is.Number, is.URL)
	if len(is.Labels) > 0 {
		fmt.Fprintf(&b, "\nLabels: %s", strings.Join(is.Labels, ", "))
	}
	if len(is.Comments) > 0 {
		b.WriteString("\n\n### Issue comments\n")
		for _, c := range is.Comments {
			text := strings.TrimSpace(c.Body)
			if text == "" {
				continue
			}
			fmt.Fprintf(&b, "\n**@%s:**\n%s\n", c.Author, text)
		}
	}
	return b.String()
}
