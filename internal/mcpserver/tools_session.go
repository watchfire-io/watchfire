package mcpserver

import (
	"context"
	"fmt"
	"strings"

	pb "github.com/watchfire-io/watchfire/proto"
)

// v11 — sessions. A session is an agent at work in a project. The factory
// loop's tools (run_task, run_all, start_wildfire) drive the project's ONE
// main agent; these tools see and start the sessions that run next to it.

var sessionTools = []toolDef{
	// Registry group "inspect": pure observation, kept under --read-only.
	newTool(toolSpec{
		Group: groupInspect, Name: "list_sessions", Title: "List sessions",
		ReadOnly: true, Idempotent: true,
		Description: "List every session of a project — every agent at work, plus finished work waiting for a finish action. Each row has a type (\"interactive\": a person chats with it — the project chat and sessions started by hand; \"automated\": it runs by itself — a task run, a run_all lane, wildfire, generate), a workspace (\"main\": the project's own checkout; \"worktree\": its own branch and git worktree), a state (running | needs_input | ready_to_finish), and its slot, task, branch and agent backend. The row with an empty session_id and running: true is the project's main agent, the one get_agent_status and stop_agent address. Use this to see what is running before starting more work.",
	}, handleListSessions),
	newTool(toolSpec{
		Group: groupRun, Name: "start_session", Title: "Start session",
		Description: "Start an interactive session: an agent that works on a prompt next to whatever the project is already running — unlike run_task it never refuses because an agent is running and never replaces one. workspace \"worktree\" (default) gives it its own branch and git worktree; it does NOT merge when done — the work waits (state ready_to_finish) until a person picks a finish action in the GUI, TUI or `watchfire session finish`. workspace \"main\" makes it edit the project's own checkout directly: no branch, nothing to finish or undo, and it shares the folder with the main agent, so use it only for work that will not collide. There is no completion signal: the agent keeps running until stop_session. For work you want merged and verified, prefer create_task + run_task + wait_for_task.",
	}, handleStartSession,
		enumProperty("workspace", "worktree", "main"),
		defaultProperty("workspace", `"worktree"`)),
	newTool(toolSpec{
		Group: groupRun, Name: "stop_session", Title: "Stop session",
		Destructive: true, Idempotent: true,
		Description: "Stop one session's agent by session_id (see list_sessions). A worktree session keeps its branch and worktree and then waits for a finish action (state ready_to_finish) — nothing is merged or deleted. A session in the main checkout is simply gone; its edits stay in the checkout. This never stops the project's main agent — use stop_agent for that. Safe to call for a session that already ended: returns stopped: false instead of an error.",
	}, handleStopSession),
}

type startSessionArgs struct {
	Project   string `json:"project,omitempty" jsonschema:"Project id or name (see list_projects). Optional when the server runs inside a registered project directory."`
	Prompt    string `json:"prompt" jsonschema:"What the session's agent should work on — its first message. Required: nothing else will type into it."`
	Workspace string `json:"workspace,omitempty" jsonschema:"Where it works: \"worktree\" (default) = its own branch and git worktree; \"main\" = the project's own checkout."`
	Title     string `json:"title,omitempty" jsonschema:"Session title. Default: the first line of the prompt."`
	Agent     string `json:"agent,omitempty" jsonschema:"Agent backend for this session. Default: the project's agent."`
	BaseRef   string `json:"base_ref,omitempty" jsonschema:"Branch (or any git ref) the session's new branch starts from, e.g. \"develop\" or \"origin/main\". Worktree sessions only. Default: the project's base ref, else the commit checked out in the project."`
}

type stopSessionArgs struct {
	Project   string `json:"project,omitempty" jsonschema:"Project id or name (see list_projects). Optional when the server runs inside a registered project directory."`
	SessionID string `json:"session_id" jsonschema:"Session to stop (session_id from list_sessions)."`
}

type sessionView struct {
	SessionID     string            `json:"session_id"`
	Type          string            `json:"type"`      // "interactive" | "automated"
	Workspace     string            `json:"workspace"` // "main" | "worktree"
	State         string            `json:"state"`
	Running       bool              `json:"running"`
	MainAgent     bool              `json:"main_agent,omitempty"`
	Title         string            `json:"title,omitempty"`
	Mode          string            `json:"mode,omitempty"`
	TaskNumber    int32             `json:"task_number,omitempty"`
	Slot          int32             `json:"slot,omitempty"`
	Branch        string            `json:"branch,omitempty"`
	WorktreePath  string            `json:"worktree_path,omitempty"`
	Agent         string            `json:"agent,omitempty"`
	WildfirePhase string            `json:"wildfire_phase,omitempty"`
	FinishAction  string            `json:"finish_action,omitempty"`
	FinishError   string            `json:"finish_error,omitempty"`
	StartedAt     string            `json:"started_at,omitempty"`
	Issue         *agentIssueDetail `json:"issue,omitempty"`
}

func protoSessionView(s *pb.Session) sessionView {
	v := sessionView{
		SessionID:     s.SessionId,
		Type:          "automated",
		Workspace:     s.Workspace,
		State:         s.State,
		Running:       s.IsRunning,
		MainAgent:     s.IsRunning && s.SessionId == "",
		Title:         s.Title,
		Mode:          s.Mode,
		TaskNumber:    s.TaskNumber,
		Slot:          s.Slot,
		Branch:        s.Branch,
		WorktreePath:  s.WorktreePath,
		Agent:         s.Agent,
		WildfirePhase: s.WildfirePhase,
		FinishAction:  s.FinishAction,
		FinishError:   s.FinishError,
	}
	if s.Interactive {
		v.Type = "interactive"
	}
	v.StartedAt = formatTimestamp(s.StartedAt)
	if s.Issue != nil && s.Issue.IssueType != "" {
		v.Issue = &agentIssueDetail{
			Type:          s.Issue.IssueType,
			Message:       s.Issue.Message,
			DetectedAt:    formatTimestamp(s.Issue.DetectedAt),
			ResetAt:       formatTimestamp(s.Issue.ResetAt),
			CooldownUntil: formatTimestamp(s.Issue.CooldownUntil),
			Options:       s.Issue.Options,
		}
	}
	return v
}

func handleListSessions(ctx context.Context, s *server, args agentProjectArgs) (any, error) {
	projectID, err := s.resolveProject(ctx, args.Project)
	if err != nil {
		return nil, err
	}
	list, err := s.sessions.ListSessions(ctx, &pb.ListSessionsRequest{ProjectId: projectID})
	if err != nil {
		return nil, rpcErr("list sessions", err)
	}
	out := struct {
		ProjectID string        `json:"project_id"`
		Sessions  []sessionView `json:"sessions"`
	}{ProjectID: projectID, Sessions: []sessionView{}}
	for _, sess := range list.Sessions {
		out.Sessions = append(out.Sessions, protoSessionView(sess))
	}
	return out, nil
}

func handleStartSession(ctx context.Context, s *server, args startSessionArgs) (any, error) {
	prompt := strings.TrimSpace(args.Prompt)
	if prompt == "" {
		return nil, fmt.Errorf("\"prompt\" is required: a session started here has nobody typing into it")
	}
	workspace := strings.TrimSpace(args.Workspace)
	switch workspace {
	case "":
		workspace = "worktree"
	case "worktree", "main":
	default:
		return nil, fmt.Errorf("unknown workspace %q; valid values: worktree, main", workspace)
	}
	projectID, err := s.resolveProject(ctx, args.Project)
	if err != nil {
		return nil, err
	}
	sess, err := s.sessions.StartSession(ctx, &pb.StartSessionRequest{
		Meta:      &pb.RequestMeta{Origin: mcpOrigin},
		ProjectId: projectID,
		Prompt:    prompt,
		Title:     strings.TrimSpace(args.Title),
		Agent:     strings.TrimSpace(args.Agent),
		Workspace: workspace,
		BaseRef:   strings.TrimSpace(args.BaseRef),
	})
	if err != nil {
		return nil, rpcErr("start a session", err)
	}
	note := "Session started in its own worktree, next to anything already running. It does not merge by itself: stop it with stop_session, then a person chooses its finish action."
	if workspace == "main" {
		note = "Session started in the project's main checkout, next to anything already running. Its edits land directly in the checkout; stop it with stop_session."
	}
	return struct {
		Started bool        `json:"started"`
		Session sessionView `json:"session"`
		Note    string      `json:"note"`
	}{true, protoSessionView(sess), note}, nil
}

func handleStopSession(ctx context.Context, s *server, args stopSessionArgs) (any, error) {
	id := strings.TrimSpace(args.SessionID)
	if id == "" {
		return nil, fmt.Errorf("\"session_id\" is required (see list_sessions); to stop the project's main agent use stop_agent")
	}
	projectID, err := s.resolveProject(ctx, args.Project)
	if err != nil {
		return nil, err
	}
	// Pre-check so stopping a session that already ended is a no-op.
	list, err := s.sessions.ListSessions(ctx, &pb.ListSessionsRequest{ProjectId: projectID})
	if err != nil {
		return nil, rpcErr("list sessions", err)
	}
	var target *pb.Session
	for _, sess := range list.Sessions {
		if sess.IsRunning && sess.SessionId == id {
			target = sess
			break
		}
	}
	if target == nil {
		return struct {
			Stopped bool   `json:"stopped"`
			Note    string `json:"note"`
		}{false, fmt.Sprintf("No session %q is running in this project.", id)}, nil
	}
	if _, err := s.sessions.StopSession(ctx, &pb.SessionRef{ProjectId: projectID, SessionId: id}); err != nil {
		return nil, rpcErr("stop the session", err)
	}
	return struct {
		Stopped bool        `json:"stopped"`
		Was     sessionView `json:"was"`
	}{true, protoSessionView(target)}, nil
}
