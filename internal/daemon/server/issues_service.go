package server

import (
	"context"
	"fmt"
	"strings"

	"github.com/watchfire-io/watchfire/internal/config"
	gitpkg "github.com/watchfire-io/watchfire/internal/daemon/git"
	"github.com/watchfire-io/watchfire/internal/daemon/task"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

// Issue fetchers are package variables so tests can import issues without
// the `gh` CLI or network access.
var (
	listIssuesFn = gitpkg.ListIssues
	getIssueFn   = gitpkg.GetIssue
	remoteRepoFn = gitpkg.RemoteRepo
)

// issueRepo resolves the repository issues are read from: the explicit
// request value, else the project's PR base repo (the upstream in a fork
// workflow — that is where the issues live), else the push remote.
func issueRepo(ctx context.Context, projectPath string, proj *models.Project, requested, hostname string) (string, error) {
	if r := strings.TrimSpace(requested); r != "" {
		if !strings.Contains(r, "/") {
			return "", fmt.Errorf("repository %q must be owner/name", r)
		}
		return r, nil
	}
	if proj != nil && proj.PRBaseRepo != "" {
		return proj.PRBaseRepo, nil
	}
	remote := ""
	if proj != nil {
		remote = proj.PushRemote
	}
	owner, name, err := remoteRepoFn(ctx, projectPath, remote, hostname)
	if err != nil {
		which := remote
		if which == "" {
			which = "origin"
		}
		return "", fmt.Errorf("no GitHub repository found for this project: its %q remote is missing or does not point at GitHub. "+
			"Enter a repository as owner/name, or set one with `watchfire workflow --pr-base owner/name`", which)
	}
	return owner + "/" + name, nil
}

func enterpriseHostname() string {
	cfg, _ := config.LoadIntegrations()
	if cfg == nil {
		return ""
	}
	if cfg.Inbound.GitHost != models.GitHostGitHubEnterprise {
		return ""
	}
	host := strings.TrimSpace(cfg.Inbound.GitHostBaseURL)
	host = strings.TrimPrefix(strings.TrimPrefix(host, "https://"), "http://")
	return strings.TrimSuffix(host, "/")
}

// ListGitHubIssues lists a repository's issues, marking the ones that
// already have a task.
func (s *taskService) ListGitHubIssues(ctx context.Context, req *pb.ListGitHubIssuesRequest) (*pb.GitHubIssueList, error) {
	projectPath, err := getProjectPath(req.ProjectId)
	if err != nil {
		return nil, err
	}
	proj, _ := config.LoadProject(projectPath)
	hostname := enterpriseHostname()
	repo, err := issueRepo(ctx, projectPath, proj, req.Repo, hostname)
	if err != nil {
		return nil, err
	}
	issues, err := listIssuesFn(ctx, projectPath, gitpkg.ListIssuesOptions{
		Repo:     repo,
		Query:    req.Query,
		Labels:   req.Labels,
		Assignee: req.Assignee,
		State:    req.State,
		Limit:    int(req.Limit),
		Hostname: hostname,
	})
	if err != nil {
		return nil, err
	}
	out := &pb.GitHubIssueList{Repo: repo, Issues: make([]*pb.GitHubIssue, 0, len(issues))}
	for i := range issues {
		is := &issues[i]
		pi := &pb.GitHubIssue{
			Number:    int32(is.Number),
			Title:     is.Title,
			Url:       is.URL,
			State:     is.State,
			Labels:    is.Labels,
			Assignees: is.Assignees,
			Body:      is.Body,
		}
		if existing, _ := s.manager.FindBySource(projectPath, models.TaskSource{
			Kind: models.TaskSourceGitHubIssue, Repo: repo, Number: is.Number,
		}); existing != nil {
			pi.ImportedTaskNumber = int32(existing.TaskNumber)
		}
		out.Issues = append(out.Issues, pi)
	}
	return out, nil
}

// ImportGitHubIssues creates one task per issue number. Issues that already
// have a task are skipped and reported. Tasks land as drafts unless the
// caller asks for ready: issue text is written by other people, so a human
// (or the refine phase) should read it before an agent acts on it.
func (s *taskService) ImportGitHubIssues(ctx context.Context, req *pb.ImportGitHubIssuesRequest) (*pb.ImportGitHubIssuesResponse, error) {
	projectPath, err := getProjectPath(req.ProjectId)
	if err != nil {
		return nil, err
	}
	if len(req.Numbers) == 0 {
		return nil, fmt.Errorf("no issue numbers given")
	}
	status := req.Status
	if status == "" {
		status = string(models.TaskStatusDraft)
	}
	if status != string(models.TaskStatusDraft) && status != string(models.TaskStatusReady) {
		return nil, fmt.Errorf("invalid status: %s", status)
	}
	if stepErr := models.ValidateFinishAction(req.Finish, true); stepErr != nil {
		return nil, stepErr
	}
	proj, _ := config.LoadProject(projectPath)
	hostname := enterpriseHostname()
	repo, err := issueRepo(ctx, projectPath, proj, req.Repo, hostname)
	if err != nil {
		return nil, err
	}

	resp := &pb.ImportGitHubIssuesResponse{Repo: repo}
	seen := map[int32]bool{}
	for _, n := range req.Numbers {
		if n <= 0 || seen[n] {
			continue
		}
		seen[n] = true
		src := models.TaskSource{Kind: models.TaskSourceGitHubIssue, Repo: repo, Number: int(n)}
		if existing, _ := s.manager.FindBySource(projectPath, src); existing != nil {
			resp.Skipped = append(resp.Skipped, n)
			continue
		}
		is, getErr := getIssueFn(ctx, projectPath, repo, int(n), req.IncludeComments, hostname)
		if getErr != nil {
			return resp, fmt.Errorf("issue #%d: %w (imported %d before the failure)", n, getErr, len(resp.Tasks))
		}
		src.URL = is.URL
		title := strings.TrimSpace(is.Title)
		if title == "" {
			title = fmt.Sprintf("Issue #%d", n)
		}
		t, createErr := s.manager.CreateTask(projectPath, task.CreateOptions{
			Title:              title,
			Prompt:             gitpkg.IssueTaskPrompt(repo, is),
			AcceptanceCriteria: fmt.Sprintf("Resolves %s#%d (%s).", repo, is.Number, is.URL),
			Status:             status,
			Finish:             req.Finish,
			Source:             &src,
		})
		if createErr != nil {
			return resp, fmt.Errorf("issue #%d: %w (imported %d before the failure)", n, createErr, len(resp.Tasks))
		}
		resp.Tasks = append(resp.Tasks, modelToProtoTask(t, req.ProjectId))
	}
	stampResolvedFinish(projectPath, resp.Tasks...)
	return resp, nil
}
