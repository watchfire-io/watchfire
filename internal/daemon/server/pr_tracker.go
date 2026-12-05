package server

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent"
	gitpkg "github.com/watchfire-io/watchfire/internal/daemon/git"
	"github.com/watchfire-io/watchfire/internal/daemon/notify"
	"github.com/watchfire-io/watchfire/internal/daemon/task"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

// Pull request tracking (v11). Once a finish action has opened a PR, the
// daemon keeps the task's view of it current — state, checks, review — by
// polling through the gh CLI, the same login that opened it. Polling needs
// no webhook and no admin rights on the repository, so it works on
// repositories the user does not own. It never writes to GitHub.

var (
	// prPollInterval is how often open PRs are re-read.
	prPollInterval = 3 * time.Minute
	// prPollStartDelay keeps the first poll off the daemon's startup path.
	prPollStartDelay = 30 * time.Second

	// Swapped by tests so tracking can be exercised without gh or network.
	getPRStatusFn       = gitpkg.GetPRStatus
	getPRReviewNotesFn  = gitpkg.GetPRReviewComments
	fetchBranchFn       = fetchBranchFromRemote
	prUnavailableWarned sync.Map // projectID → struct{}: gh missing, logged once
)

// prTracker runs the periodic refresh.
type prTracker struct {
	agents *agent.Manager
	bus    *notify.Bus
	stop   chan struct{}
	once   sync.Once
}

func newPRTracker(agents *agent.Manager, bus *notify.Bus) *prTracker {
	return &prTracker{agents: agents, bus: bus, stop: make(chan struct{})}
}

func (p *prTracker) Start() {
	go func() {
		timer := time.NewTimer(prPollStartDelay)
		defer timer.Stop()
		for {
			select {
			case <-p.stop:
				return
			case <-timer.C:
				p.refreshAll()
				timer.Reset(prPollInterval)
			}
		}
	}()
}

func (p *prTracker) Stop() { p.once.Do(func() { close(p.stop) }) }

func (p *prTracker) refreshAll() {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return
	}
	for _, entry := range index.Projects {
		select {
		case <-p.stop:
			return
		default:
		}
		if _, err := refreshProjectPRs(context.Background(), entry.ProjectID, entry.Path, p.agents, p.bus); err != nil {
			if _, warned := prUnavailableWarned.LoadOrStore(entry.ProjectID, struct{}{}); !warned {
				config.ProjectLogf(entry.ProjectID, "[pr] Pull request tracking paused: %v", err)
			}
		} else {
			prUnavailableWarned.Delete(entry.ProjectID)
		}
	}
}

// refreshProjectPRs re-reads every open pull request of a project and
// returns all tasks that have a PR (open or not), current as of this call.
// A project with no open PR costs one directory scan and no gh call. The
// first gh failure aborts the project's refresh and is returned: one
// missing login should not produce a failure per task.
func refreshProjectPRs(ctx context.Context, projectID, projectPath string, agents *agent.Manager, bus *notify.Bus) ([]*models.Task, error) {
	tasks, err := config.LoadActiveTasks(projectPath)
	if err != nil {
		return nil, err
	}
	var withPR []*models.Task //nolint:prealloc // most tasks have no pull request
	var firstErr error
	for _, t := range tasks {
		if t.PRURL == "" {
			continue
		}
		withPR = append(withPR, t)
		if !t.HasOpenPR() || firstErr != nil {
			continue
		}
		ref, ok := gitpkg.ParsePRURL(t.PRURL)
		if !ok {
			continue
		}
		callCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		st, stErr := getPRStatusFn(callCtx, projectPath, ref)
		cancel()
		if stErr != nil {
			firstErr = fmt.Errorf("task #%04d (%s): %w", t.TaskNumber, t.PRURL, stErr)
			continue
		}
		applyPRStatus(projectID, projectPath, t, st, tasks, agents, bus)
	}
	return withPR, firstErr
}

// applyPRStatus records a fresh PR snapshot on the task, and reacts to the
// transitions a person cares about: a notification when checks start
// failing or a reviewer asks for changes, and — when the PR merges or is
// closed — removal of the local branch that was kept for follow-ups.
func applyPRStatus(projectID, projectPath string, t *models.Task, st *gitpkg.PRStatus, all []*models.Task, agents *agent.Manager, bus *notify.Bus) {
	// Re-load right before writing: an agent or another RPC may have
	// touched the file while gh was being called.
	fresh, err := config.LoadTask(projectPath, t.TaskNumber)
	if err != nil || fresh == nil {
		return
	}
	prev := *fresh
	now := time.Now().UTC()
	fresh.PRState, fresh.PRChecks, fresh.PRReview = st.State, st.Checks, st.Review
	fresh.PRCheckedAt = &now
	if fresh.PRState != prev.PRState || fresh.PRChecks != prev.PRChecks || fresh.PRReview != prev.PRReview {
		fresh.UpdatedAt = now
	}
	if err := config.SaveTask(projectPath, fresh); err != nil {
		config.ProjectLogf(projectID, "[pr] Failed to save PR status for task #%04d: %v", t.TaskNumber, err)
		return
	}
	*t = *fresh

	proj, _ := config.LoadProject(projectPath)
	name := ""
	if proj != nil {
		name = proj.Name
	}
	switch {
	case st.State == gitpkg.PRStateMerged && prev.PRState != gitpkg.PRStateMerged:
		config.ProjectLogf(projectID, "[pr] Task #%04d: pull request merged", t.TaskNumber)
		cleanupFinishedPRBranch(projectID, projectPath, fresh, all, agents)
		emitPRNotice(bus, proj, projectID, fresh, notify.KindRunComplete, models.NotificationRunComplete,
			fmt.Sprintf("%s — PR merged for task #%04d", name, fresh.TaskNumber), fresh.PRURL)
	case st.State == gitpkg.PRStateClosed && prev.PRState != gitpkg.PRStateClosed:
		// Closed without merging: the branch may still be wanted, keep it.
		config.ProjectLogf(projectID, "[pr] Task #%04d: pull request closed without merging — local branch kept", t.TaskNumber)
	case st.Checks == gitpkg.PRChecksFailing && prev.PRChecks != gitpkg.PRChecksFailing:
		names := make([]string, 0, len(st.FailedChecks))
		for _, c := range st.FailedChecks {
			names = append(names, c.Name)
		}
		emitPRNotice(bus, proj, projectID, fresh, notify.KindTaskFailed, models.NotificationTaskFailed,
			fmt.Sprintf("%s — checks failing on the PR for task #%04d", name, fresh.TaskNumber),
			strings.Join(names, ", ")+" — "+fresh.PRURL)
	case st.Review == gitpkg.PRReviewChangesRequested && prev.PRReview != gitpkg.PRReviewChangesRequested:
		emitPRNotice(bus, proj, projectID, fresh, notify.KindTaskFailed, models.NotificationTaskFailed,
			fmt.Sprintf("%s — changes requested on the PR for task #%04d", name, fresh.TaskNumber), fresh.PRURL)
	}
}

// cleanupFinishedPRBranch deletes the local branch (and any leftover
// worktree) of a merged PR. It only ever touches a branch recorded on the
// task, and leaves it alone while any session on that branch is running or
// still has unfinished work — a follow-up in flight must not lose its
// checkout.
func cleanupFinishedPRBranch(projectID, projectPath string, t *models.Task, all []*models.Task, agents *agent.Manager) {
	if t.Branch == "" {
		return
	}
	busy := map[int]bool{}
	if agents != nil {
		busy = agents.BusyTasks(projectID)
	}
	for _, other := range all {
		if other.Branch != t.Branch {
			continue
		}
		unfinished := other.TaskNumber != t.TaskNumber &&
			(other.Status != models.TaskStatusDone || other.FinishState == models.FinishStatePending)
		if busy[other.TaskNumber] || unfinished {
			config.ProjectLogf(projectID, "[pr] Keeping branch %s: task #%04d is still using it", t.Branch, other.TaskNumber)
			return
		}
	}
	ws := config.WorkspaceOf(projectPath, t)
	if err := agent.RemoveWorkspace(projectPath, ws.Branch, ws.Path, agent.BranchDeleteForce); err != nil {
		config.ProjectLogf(projectID, "[pr] Could not remove branch %s after merge: %v", ws.Branch, err)
		return
	}
	config.ProjectLogf(projectID, "[pr] Removed local branch %s (pull request merged)", ws.Branch)
}

func emitPRNotice(bus *notify.Bus, proj *models.Project, projectID string, t *models.Task, kind notify.Kind, pref models.NotificationKind, title, body string) {
	settings, _ := config.LoadSettings()
	cfg := models.DefaultNotifications()
	if settings != nil {
		cfg = settings.Defaults.Notifications
	}
	var projectNotif models.ProjectNotifications
	if proj != nil {
		projectNotif = proj.Notifications
	}
	if !models.ShouldNotify(pref, cfg, projectNotif, time.Now().Local()) {
		return
	}
	emittedAt := time.Now().UTC()
	n := notify.Notification{
		ID:         notify.MakeID(kind, projectID, int32(t.TaskNumber), emittedAt),
		Kind:       kind,
		ProjectID:  projectID,
		TaskNumber: int32(t.TaskNumber),
		Title:      strings.TrimPrefix(title, " — "),
		Body:       body,
		EmittedAt:  emittedAt,
	}
	if bus != nil {
		bus.Emit(n)
	}
	if err := notify.AppendLogLine(n); err != nil {
		log.Printf("[pr] failed to append notifications.log: %v", err)
	}
}

// RefreshPullRequests re-reads the project's open PRs now and returns every
// task that has one.
func (s *sessionService) RefreshPullRequests(ctx context.Context, req *pb.ProjectId) (*pb.TaskList, error) {
	projectPath, err := getProjectPath(req.ProjectId)
	if err != nil {
		return nil, err
	}
	tasks, err := refreshProjectPRs(ctx, req.ProjectId, projectPath, s.manager, s.bus)
	if err != nil {
		return nil, fmt.Errorf("could not refresh pull requests: %w", err)
	}
	list := &pb.TaskList{Tasks: make([]*pb.Task, 0, len(tasks))}
	for _, t := range tasks {
		list.Tasks = append(list.Tasks, modelToProtoTask(t, req.ProjectId))
	}
	stampResolvedFinish(projectPath, list.Tasks...)
	return list, nil
}

// maxFollowUpPromptBytes bounds the prompt handed to the agent: it travels
// as a command-line argument.
const maxFollowUpPromptBytes = 48 * 1024

// StartFollowUp opens a session on the branch of a task's open pull
// request, with the PR's failing checks and review feedback as its prompt.
// It is recorded as its own session task (follow_up_of the original) whose
// default finish action is "push": pushing the branch updates the PR.
// Nothing is pushed until the user finishes the session.
func (s *sessionService) StartFollowUp(ctx context.Context, req *pb.StartFollowUpRequest) (*pb.Session, error) {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return nil, err
	}
	entry := index.FindProject(req.ProjectId)
	if entry == nil {
		return nil, fmt.Errorf("project not found: %s", req.ProjectId)
	}
	proj, err := config.LoadProject(entry.Path)
	if err != nil || proj == nil {
		return nil, fmt.Errorf("failed to load project: %v", err)
	}
	orig, err := s.tasks.GetTask(entry.Path, int(req.TaskNumber))
	if err != nil {
		return nil, err
	}
	if orig.PRURL == "" {
		return nil, fmt.Errorf("task #%04d has no pull request to follow up on", orig.TaskNumber)
	}
	ref, ok := gitpkg.ParsePRURL(orig.PRURL)
	if !ok {
		return nil, fmt.Errorf("task #%04d: cannot read pull request URL %q", orig.TaskNumber, orig.PRURL)
	}
	if n := len(s.manager.ListProjectAgents(req.ProjectId)); n >= MaxSessionsPerProject {
		return nil, fmt.Errorf("project already has %d sessions running (limit %d)", n, MaxSessionsPerProject)
	}

	// One follow-up at a time per PR: two sessions cannot share a branch.
	active, _ := config.LoadActiveTasks(entry.Path)
	for _, t := range active {
		if t.FollowUpOf == orig.TaskNumber && t.FinishState != models.FinishStateFinished &&
			(t.Status != models.TaskStatusDone || t.FinishState == models.FinishStatePending) {
			return nil, fmt.Errorf("task #%04d already has a follow-up in progress (session #%04d) — resume or finish that one", orig.TaskNumber, t.TaskNumber)
		}
	}

	callCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	st, err := getPRStatusFn(callCtx, entry.Path, ref)
	if err != nil {
		return nil, fmt.Errorf("could not read the pull request: %w", err)
	}
	applyPRStatus(req.ProjectId, entry.Path, orig, st, active, s.manager, s.bus)
	if st.State == gitpkg.PRStateMerged || st.State == gitpkg.PRStateClosed {
		return nil, fmt.Errorf("the pull request for task #%04d is already %s", orig.TaskNumber, st.State)
	}
	inline, _ := getPRReviewNotesFn(callCtx, entry.Path, ref)

	branch := config.WorkspaceOf(entry.Path, orig).Branch
	if st.HeadBranch != "" && orig.Branch == "" {
		branch = st.HeadBranch
	}
	// The local branch is normally still there (the PR finish keeps it).
	// If it was deleted, bring it back from the remote it was pushed to.
	if stepErr := fetchBranchFn(entry.Path, proj.PushRemote, branch); stepErr != nil {
		return nil, stepErr
	}

	prompt := gitpkg.FollowUpPrompt(orig.PRURL, req.Prompt, st, inline)
	if len(prompt) > maxFollowUpPromptBytes {
		prompt = prompt[:maxFollowUpPromptBytes] + "\n\n[…feedback truncated — see the pull request for the rest]\n"
	}
	agentName := req.Agent
	if agentName == "" {
		agentName = orig.Agent
	}
	follow, err := s.tasks.CreateTask(entry.Path, task.CreateOptions{
		Title:      "Follow-up: " + orig.Title,
		Prompt:     prompt,
		Agent:      agentName,
		Status:     string(models.TaskStatusReady),
		Kind:       models.TaskKindSession,
		Finish:     models.FinishPush,
		Branch:     branch,
		FollowUpOf: orig.TaskNumber,
	})
	if err != nil {
		return nil, err
	}

	running, err := s.manager.StartAgent(agent.StartOptions{
		SessionID:    agent.NewSessionID(),
		ProjectID:    req.ProjectId,
		ProjectName:  proj.Name,
		ProjectPath:  entry.Path,
		ProjectColor: proj.Color,
		Mode:         agent.ModeSession,
		TaskNumber:   follow.TaskNumber,
		TaskTitle:    follow.Title,
		TaskPrompt:   prompt,
		Rows:         int(req.Rows),
		Cols:         int(req.Cols),
		Sandbox:      resolveSandbox(req.Sandbox, proj),
	})
	if err != nil {
		// Nothing ran: do not leave an empty session task behind.
		_, _ = s.tasks.DeleteTask(entry.Path, follow.TaskNumber)
		return nil, err
	}
	if s.watcher != nil {
		_ = s.watcher.WatchProject(req.ProjectId, entry.Path)
	}
	if fresh, _ := config.LoadTask(entry.Path, follow.TaskNumber); fresh != nil {
		follow = fresh
	}
	return runningSession(running, proj, entry.Path, follow), nil
}

// fetchBranchFromRemote makes sure a local branch exists, fetching it from
// the push remote when it does not.
func fetchBranchFromRemote(projectPath, remote, branch string) error {
	if remote == "" {
		remote = "origin"
	}
	if err := gitQuiet(projectPath, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		return nil
	}
	if out, err := gitCombinedOutput(projectPath, "fetch", "--no-tags", remote, branch+":"+branch); err != nil {
		return fmt.Errorf("branch %s is not available locally and could not be fetched from %s: %s", branch, remote, out)
	}
	return nil
}

func gitQuiet(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	return cmd.Run()
}

func gitCombinedOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}
