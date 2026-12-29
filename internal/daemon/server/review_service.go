package server

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent"
	"github.com/watchfire-io/watchfire/internal/daemon/task"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

// reviewService (v12) serves the Inbox and the Review screen.
type reviewService struct {
	pb.UnimplementedReviewServiceServer
	sessions *sessionService
	cache    taskCache
}

func (s *reviewService) ListInbox(_ context.Context, req *pb.ListInboxRequest) (*pb.Inbox, error) {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return nil, err
	}
	if req.ProjectId != "" && index.FindProject(req.ProjectId) == nil {
		return nil, fmt.Errorf("project not found: %s", req.ProjectId)
	}
	since, now := inboxSince(), time.Now()
	out := &pb.Inbox{}
	for _, entry := range index.Projects {
		if req.ProjectId != "" && entry.ProjectID != req.ProjectId {
			continue
		}
		if p := s.inbox(entry.ProjectID, entry.Path, since, now); p != nil {
			out.Items = append(out.Items, p.items...)
			out.Recent = append(out.Recent, p.recent...)
			out.Projects = append(out.Projects, p.project)
		}
	}
	sortInbox(out.Items)
	sortInbox(out.Recent)
	out.Recent = out.Recent[:min(len(out.Recent), maxRecent)]
	return out, nil
}

// task loads what a request is about.
func (s *reviewService) task(id *pb.TaskId) (string, *models.Project, *models.Task, error) {
	projectPath, err := getProjectPath(id.ProjectId)
	if err != nil {
		return "", nil, nil, err
	}
	proj, err := config.LoadProject(projectPath)
	if err != nil {
		return "", nil, nil, err
	}
	if proj == nil {
		return "", nil, nil, fmt.Errorf("project not found: %s", id.ProjectId)
	}
	t, err := config.LoadTask(projectPath, int(id.TaskNumber))
	if err != nil {
		return "", nil, nil, err
	}
	if t == nil {
		return "", nil, nil, fmt.Errorf("task not found: %d", id.TaskNumber)
	}
	return projectPath, proj, t, nil
}

func (s *reviewService) proto(projectID, projectPath string, t *models.Task) *pb.Task {
	pt := modelToProtoTask(t, projectID)
	stampResolvedFinish(projectPath, pt)
	return pt
}

// active reports whether an agent or the checks are at work on the task.
func (s *reviewService) active(projectID, projectPath string, taskNumber int) bool {
	_, running := s.sessions.manager.FindAgentForTask(projectID, taskNumber)
	return running || agent.IsVerifying(projectPath, taskNumber)
}

func (s *reviewService) GetReview(_ context.Context, id *pb.TaskId) (*pb.Review, error) {
	projectPath, proj, t, err := s.task(id)
	if err != nil {
		return nil, err
	}
	out := &pb.Review{
		Task:         s.proto(id.ProjectId, projectPath, t),
		Active:       s.active(id.ProjectId, projectPath, t.TaskNumber),
		RunCommand:   proj.RunCommand,
		App:          appToProto(agent.GetApp(projectPath, t.TaskNumber)),
		TargetBranch: currentBranch(projectPath),
	}
	if r, _ := config.LoadVerifyResult(projectPath, t.TaskNumber); r != nil {
		out.Verify = verifyResultToProto(r)
	}
	if t.UndoneCommit == "" {
		out.MergeCommit = agent.MergeCommit(projectPath, t)
	}
	out.UndoBlocked = agent.UndoBlocked(projectPath, t, out.MergeCommit)
	if out.Active {
		out.UndoBlocked = "work on this task is still going on"
	}
	if _, err := agent.AppWorkspace(projectPath, t); err != nil {
		out.RunBlocked = err.Error()
	}
	return out, nil
}

func currentBranch(projectPath string) string {
	cmd := exec.Command("git", "rev-parse", "--abbrev-ref", "HEAD")
	cmd.Dir = projectPath
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (s *reviewService) SetReviewed(_ context.Context, req *pb.SetReviewedRequest) (*pb.TaskList, error) {
	projectPath, err := getProjectPath(req.ProjectId)
	if err != nil {
		return nil, err
	}
	tasks, err := agent.MarkReviewed(projectPath, taskNumbers(req.TaskNumbers), req.Reviewed)
	if err != nil {
		return nil, err
	}
	out := &pb.TaskList{}
	for _, t := range tasks {
		out.Tasks = append(out.Tasks, s.proto(req.ProjectId, projectPath, t))
	}
	return out, nil
}

func (s *reviewService) UndoMerge(_ context.Context, id *pb.TaskId) (*pb.Task, error) {
	projectPath, _, t, err := s.task(id)
	if err != nil {
		return nil, err
	}
	if s.active(id.ProjectId, projectPath, t.TaskNumber) {
		return nil, fmt.Errorf("work on task #%04d is still going on", t.TaskNumber)
	}
	agent.StopApp(projectPath, t.TaskNumber)
	t, err = agent.UndoMerge(projectPath, t.TaskNumber)
	if err != nil {
		return nil, err
	}
	return s.proto(id.ProjectId, projectPath, t), nil
}

// changeRequestText renders the user's message and line comments for an agent.
func changeRequestText(message string, comments []*pb.LineComment) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(message))
	for _, c := range comments {
		text := strings.TrimSpace(c.Text)
		if text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		side := ""
		if c.OldSide {
			side = " (a line the change removed)"
		}
		fmt.Fprintf(&b, "%s, line %d%s:\n", c.Path, c.Line, side)
		if code := strings.TrimSpace(c.Code); code != "" {
			b.WriteString("> " + code + "\n")
		}
		b.WriteString(text)
	}
	return b.String()
}

func (s *reviewService) RequestChanges(ctx context.Context, req *pb.RequestChangesRequest) (*pb.RequestChangesResponse, error) {
	id := &pb.TaskId{ProjectId: req.ProjectId, TaskNumber: req.TaskNumber}
	projectPath, _, t, err := s.task(id)
	if err != nil {
		return nil, err
	}
	text := changeRequestText(req.Message, req.Comments)
	if text == "" {
		return nil, errors.New("say what should change: a message or a comment on a line")
	}
	if t.Status != models.TaskStatusDone {
		return nil, fmt.Errorf("task #%04d is not finished yet", t.TaskNumber)
	}
	if s.active(req.ProjectId, projectPath, t.TaskNumber) {
		return nil, fmt.Errorf("work on task #%04d is still going on", t.TaskNumber)
	}
	agent.StopApp(projectPath, t.TaskNumber)

	if t.PRState == "open" || t.PRState == "draft" {
		sess, startErr := s.sessions.StartFollowUp(ctx, &pb.StartFollowUpRequest{
			Meta: req.Meta, ProjectId: req.ProjectId, TaskNumber: req.TaskNumber, Prompt: text,
		})
		if startErr != nil {
			return nil, startErr
		}
		if _, stepErr := agent.MarkReviewed(projectPath, []int{t.TaskNumber}, true); stepErr != nil {
			return nil, stepErr
		}
		followUp, stepErr := config.LoadTask(projectPath, int(sess.TaskNumber))
		if stepErr != nil || followUp == nil {
			return nil, fmt.Errorf("the follow-up started, but its task could not be read: %v", stepErr)
		}
		return &pb.RequestChangesResponse{Task: s.proto(req.ProjectId, projectPath, followUp), How: "follow_up", SessionId: sess.SessionId}, nil
	}

	if t.Landed() && agent.MergeCommit(projectPath, t) != "" {
		title := fmt.Sprintf("Changes to #%04d: %s", t.TaskNumber, t.Title)
		prompt := fmt.Sprintf("The user looked at the result of task #%04d (%s), which is already merged, and wants this changed:\n\n%s\n\n"+
			"The merge commit is %s; `git show -m --first-parent` on it shows what was done.\n\nWhat that task asked for:\n\n%s",
			t.TaskNumber, t.Title, text, agent.MergeCommit(projectPath, t), t.Prompt)
		next, stepErr := s.sessions.tasks.CreateTask(projectPath, task.CreateOptions{
			Title: title, Prompt: prompt, Agent: t.Agent, Finish: t.Finish, Status: string(models.TaskStatusReady),
		})
		if stepErr != nil {
			return nil, stepErr
		}
		if _, reviewErr := agent.MarkReviewed(projectPath, []int{t.TaskNumber}, true); reviewErr != nil {
			return nil, reviewErr
		}
		return &pb.RequestChangesResponse{Task: s.proto(req.ProjectId, projectPath, next), How: "new_task"}, nil
	}

	t, err = agent.ReworkTask(projectPath, t.TaskNumber, text)
	if err != nil {
		return nil, err
	}
	return &pb.RequestChangesResponse{Task: s.proto(req.ProjectId, projectPath, t), How: "retry"}, nil
}

func (s *reviewService) StartApp(_ context.Context, id *pb.TaskId) (*pb.AppRun, error) {
	projectPath, proj, t, err := s.task(id)
	if err != nil {
		return nil, err
	}
	st, err := agent.StartApp(projectPath, proj, t)
	if err != nil {
		return nil, err
	}
	return appToProto(st), nil
}

func (s *reviewService) StopApp(_ context.Context, id *pb.TaskId) (*pb.AppRun, error) {
	projectPath, err := getProjectPath(id.ProjectId)
	if err != nil {
		return nil, err
	}
	return appToProto(agent.StopApp(projectPath, int(id.TaskNumber))), nil
}

func (s *reviewService) GetApp(_ context.Context, id *pb.TaskId) (*pb.AppRun, error) {
	projectPath, err := getProjectPath(id.ProjectId)
	if err != nil {
		return nil, err
	}
	return appToProto(agent.GetApp(projectPath, int(id.TaskNumber))), nil
}

func appToProto(a agent.AppState) *pb.AppRun {
	out := &pb.AppRun{State: a.State, Command: a.Command, Dir: a.Dir, Url: a.URL, Output: a.Output, ExitCode: int32(a.ExitCode)}
	if !a.StartedAt.IsZero() {
		out.StartedAt = timestamppb.New(a.StartedAt)
	}
	return out
}
