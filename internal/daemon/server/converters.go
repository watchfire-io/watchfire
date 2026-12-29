package server

import (
	"google.golang.org/protobuf/types/known/timestamppb"

	gitpkg "github.com/watchfire-io/watchfire/internal/daemon/git"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/project"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

func modelToProtoProject(pwe project.ProjectWithEntry) *pb.Project {
	p := pwe.Project
	return &pb.Project{
		ProjectId:              p.ProjectID,
		Name:                   p.Name,
		Path:                   pwe.Path,
		Status:                 p.Status,
		Color:                  p.Color,
		DefaultAgent:           p.DefaultAgent,
		Sandbox:                p.Sandbox,
		AutoMerge:              p.AutoMerge,
		AutoDeleteBranch:       p.AutoDeleteBranch,
		AutoStartTasks:         p.AutoStartTasks,
		Definition:             p.Definition,
		SecretsInstructions:    p.SecretsInstructions,
		CreatedAt:              timestamppb.New(p.CreatedAt),
		UpdatedAt:              timestamppb.New(p.UpdatedAt),
		NextTaskNumber:         int32(p.NextTaskNumber),
		LastRetrofitTaskNumber: int32(p.LastRetrofitTaskNumber),
		Position:               int32(pwe.Position),
		Notifications:          projectNotificationsToProto(p.Notifications),
		Integrations:           projectIntegrationsToProto(p),
		Workflow:               projectWorkflowToProto(p),
		Checks:                 projectChecksToProto(p.ProjectChecks),
	}
}

func projectChecksToProto(c models.ProjectChecks) *pb.ProjectChecks {
	out := &pb.ProjectChecks{TimeoutMinutes: int32(c.CheckTimeout), Reviewer: c.Reviewer, RunCommand: c.RunCommand}
	for _, ch := range c.Checks {
		out.Checks = append(out.Checks, &pb.Check{Name: ch.Name, Command: ch.Command})
	}
	return out
}

// projectChecksFromProto converts the wire block; nil stays nil ("leave the
// checks alone").
func projectChecksFromProto(c *pb.ProjectChecks) *models.ProjectChecks {
	if c == nil {
		return nil
	}
	out := &models.ProjectChecks{CheckTimeout: int(c.TimeoutMinutes), Reviewer: c.Reviewer, RunCommand: c.RunCommand}
	for _, ch := range c.Checks {
		out.Checks = append(out.Checks, models.Check{Name: ch.GetName(), Command: ch.GetCommand()})
	}
	return out
}

func verifyResultToProto(r *models.VerifyResult) *pb.VerifyResult {
	if r == nil {
		return &pb.VerifyResult{}
	}
	out := &pb.VerifyResult{
		Status: r.Status, Attempt: int32(r.Attempt), BaseCommit: r.BaseCommit, Commit: r.Commit,
		StartedAt: timestamppb.New(r.StartedAt), Conflicts: r.Conflicts, Summary: r.Summary(),
	}
	if r.FinishedAt != nil {
		out.FinishedAt = timestamppb.New(*r.FinishedAt)
	}
	for _, c := range r.Checks {
		out.Checks = append(out.Checks, &pb.CheckResult{
			Name: c.Name, Command: c.Command, Status: c.Status,
			ExitCode: int32(c.ExitCode), DurationMs: c.DurationMs, Output: c.Output,
		})
	}
	if v := r.Review; v != nil {
		out.Review = &pb.ReviewResult{Agent: v.Agent, Status: v.Status, Text: v.Text, Error: v.Error, DurationMs: v.DurationMs}
	}
	return out
}

// projectWorkflowToProto fans the v11 workflow settings into the wire block.
func projectWorkflowToProto(p *models.Project) *pb.ProjectWorkflow {
	return &pb.ProjectWorkflow{
		FinishAction:   p.FinishAction,
		PrDraft:        p.PRDraft,
		BaseRef:        p.BaseRef,
		BranchTemplate: p.BranchTemplate,
		PushRemote:     p.PushRemote,
		PrBaseRepo:     p.PRBaseRepo,
		PrBaseBranch:   p.PRBaseBranch,
		WorktreeRoot:   p.WorktreeRoot,
		SetupCommand:   p.SetupCommand,
		MaxParallel:    int32(p.MaxParallel),
	}
}

// projectWorkflowFromProto converts the wire block; nil stays nil ("leave
// the workflow settings alone").
func projectWorkflowFromProto(w *pb.ProjectWorkflow) *project.Workflow {
	if w == nil {
		return nil
	}
	return &project.Workflow{
		FinishAction:   w.FinishAction,
		PRDraft:        w.PrDraft,
		BaseRef:        w.BaseRef,
		BranchTemplate: w.BranchTemplate,
		PushRemote:     w.PushRemote,
		PRBaseRepo:     w.PrBaseRepo,
		PRBaseBranch:   w.PrBaseBranch,
		WorktreeRoot:   w.WorktreeRoot,
		SetupCommand:   w.SetupCommand,
		MaxParallel:    int(w.MaxParallel),
	}
}

// projectNotificationsToProto fans the model's per-project notification
// override block into the wire shape. nil-safe on the QuietHoursOverride
// pointer; an absent override surfaces as a nil pb.QuietHoursConfig so the
// UI can distinguish "inherit global" from "explicit override".
func projectNotificationsToProto(n models.ProjectNotifications) *pb.ProjectNotifications {
	out := &pb.ProjectNotifications{
		Muted:          n.Muted,
		OverrideEvents: n.OverrideEvents,
	}
	if len(n.Events) > 0 {
		out.Events = make(map[string]*pb.ProjectEventPref, len(n.Events))
		for k, v := range n.Events {
			out.Events[k] = &pb.ProjectEventPref{
				Enabled: v.Enabled,
				Sound:   v.Sound,
			}
		}
	}
	if n.QuietHoursOverride != nil {
		out.QuietHoursOverride = &pb.QuietHoursConfig{
			Enabled: n.QuietHoursOverride.Enabled,
			Start:   n.QuietHoursOverride.Start,
			End:     n.QuietHoursOverride.End,
		}
	}
	return out
}

// projectNotificationsFromProto inverts projectNotificationsToProto. A nil
// proto returns the zero value (= inherit globals). When the on-disk model
// already had per-event overrides, an empty `events` map in the proto wipes
// them — call sites must round-trip the existing block (rather than zeroing
// it) when they only intend to flip the master mute.
func projectNotificationsFromProto(p *pb.ProjectNotifications) models.ProjectNotifications {
	if p == nil {
		return models.ProjectNotifications{}
	}
	out := models.ProjectNotifications{
		Muted:          p.Muted,
		OverrideEvents: p.OverrideEvents,
	}
	if len(p.Events) > 0 {
		out.Events = make(map[string]models.ProjectEventPref, len(p.Events))
		for k, v := range p.Events {
			if v == nil {
				continue
			}
			out.Events[k] = models.ProjectEventPref{
				Enabled: v.Enabled,
				Sound:   v.Sound,
			}
		}
	}
	if p.QuietHoursOverride != nil {
		out.QuietHoursOverride = &models.QuietHoursConfig{
			Enabled: p.QuietHoursOverride.Enabled,
			Start:   p.QuietHoursOverride.Start,
			End:     p.QuietHoursOverride.End,
		}
	}
	return out
}

// projectIntegrationsToProto fans the project's integration bindings into
// the wire shape. The GitHub auto-PR boolean is computed from the global
// `integrations.yaml` membership rather than the project YAML — see
// `integrations.go` for the source of truth.
func projectIntegrationsToProto(p *models.Project) *pb.ProjectIntegrations {
	autoPR := false
	if cfg, err := config.LoadIntegrations(); err == nil && cfg != nil {
		autoPR = cfg.GitHub.AutoPRApplies(p.ProjectID)
	}
	return &pb.ProjectIntegrations{
		SlackChannel:   p.Integrations.SlackChannel,
		DiscordGuildId: p.Integrations.DiscordGuildID,
		GithubAutoPr:   autoPR,
	}
}

func modelToProtoTask(t *models.Task, projectID string) *pb.Task {
	protoTask := &pb.Task{
		TaskId:             t.TaskID,
		TaskNumber:         int32(t.TaskNumber),
		ProjectId:          projectID,
		Title:              t.Title,
		Prompt:             t.Prompt,
		AcceptanceCriteria: t.AcceptanceCriteria,
		Agent:              t.Agent,
		Status:             string(t.Status),
		Position:           int32(t.Position),
		AgentSessions:      int32(t.AgentSessions),
		CreatedAt:          timestamppb.New(t.CreatedAt),
		UpdatedAt:          timestamppb.New(t.UpdatedAt),
	}

	if t.Success != nil {
		protoTask.Success = t.Success
	}
	if t.FailureReason != "" {
		protoTask.FailureReason = &t.FailureReason
	}
	if t.MergeFailureReason != "" {
		protoTask.MergeFailureReason = &t.MergeFailureReason
	}
	if t.StartedAt != nil {
		protoTask.StartedAt = timestamppb.New(*t.StartedAt)
	}
	if t.CompletedAt != nil {
		protoTask.CompletedAt = timestamppb.New(*t.CompletedAt)
	}
	if t.DeletedAt != nil {
		protoTask.DeletedAt = timestamppb.New(*t.DeletedAt)
	}

	// v11 — all empty for a v10 task.
	protoTask.Kind = t.Kind
	protoTask.Finish = t.Finish
	protoTask.Branch = t.Branch
	protoTask.WorktreePath = t.WorktreePath
	protoTask.FinishState = t.FinishState
	protoTask.FinishedWith = t.FinishedWith
	protoTask.PrUrl = t.PRURL
	protoTask.FinishError = t.FinishError
	protoTask.PrState = t.PRState
	protoTask.PrChecks = t.PRChecks
	protoTask.PrReview = t.PRReview
	protoTask.FollowUpOf = int32(t.FollowUpOf)
	protoTask.PrNeedsAttention = t.PRNeedsAttention()
	protoTask.VerifyState = t.VerifyState
	protoTask.VerifyAttempts = int32(t.VerifyAttempts)
	protoTask.UndoneCommit = t.UndoneCommit
	protoTask.ChangeRequest = t.ChangeRequest
	if t.ReviewedAt != nil {
		protoTask.ReviewedAt = timestamppb.New(*t.ReviewedAt)
	}
	for _, n := range t.DependsOn {
		protoTask.DependsOn = append(protoTask.DependsOn, int32(n))
	}
	if t.PRCheckedAt != nil {
		protoTask.PrCheckedAt = timestamppb.New(*t.PRCheckedAt)
	}
	if ref, ok := gitpkg.ParsePRURL(t.PRURL); ok {
		protoTask.PrNumber = int32(ref.Number)
	}
	if t.Source != nil {
		protoTask.Source = &pb.TaskSource{
			Kind:   t.Source.Kind,
			Repo:   t.Source.Repo,
			Number: int32(t.Source.Number),
			Url:    t.Source.URL,
		}
	}

	return protoTask
}

func modelToProtoSettings(s *models.Settings) *pb.Settings {
	agents := make(map[string]*pb.AgentConfig, len(s.Agents))
	for name, cfg := range s.Agents {
		agents[name] = &pb.AgentConfig{Path: cfg.Path}
	}
	return &pb.Settings{
		Version: int32(s.Version),
		Agents:  agents,
		Defaults: &pb.DefaultsConfig{
			AutoMerge:        s.Defaults.AutoMerge,
			AutoDeleteBranch: s.Defaults.AutoDeleteBranch,
			AutoStartTasks:   s.Defaults.AutoStartTasks,
			DefaultSandbox:   s.Defaults.DefaultSandbox,
			DefaultAgent:     s.Defaults.DefaultAgent,
			Notifications:    notificationsToProto(s.Defaults.Notifications),
			TerminalShell:    s.Defaults.TerminalShell,
		},
		Updates: &pb.UpdatesConfig{
			CheckOnStartup: s.Updates.CheckOnStartup,
			CheckFrequency: s.Updates.CheckFrequency,
			AutoDownload:   s.Updates.AutoDownload,
		},
		Appearance: &pb.AppearanceConfig{
			Theme: s.Appearance.Theme,
		},
	}
}

func notificationsToProto(n models.NotificationsConfig) *pb.NotificationsConfig {
	return &pb.NotificationsConfig{
		Enabled: n.Enabled,
		Events: &pb.NotificationsEvents{
			TaskFailed:   n.Events.TaskFailed,
			RunComplete:  n.Events.RunComplete,
			WeeklyDigest: n.Events.WeeklyDigest,
		},
		Sounds: &pb.NotificationsSounds{
			Enabled:     n.Sounds.Enabled,
			TaskFailed:  n.Sounds.TaskFailed,
			RunComplete: n.Sounds.RunComplete,
			Volume:      n.Sounds.Volume,
		},
		QuietHours: &pb.QuietHoursConfig{
			Enabled: n.QuietHours.Enabled,
			Start:   n.QuietHours.Start,
			End:     n.QuietHours.End,
		},
		DigestSchedule: n.DigestSchedule,
	}
}

func notificationsFromProto(p *pb.NotificationsConfig) models.NotificationsConfig {
	if p == nil {
		return models.DefaultNotifications()
	}
	out := models.NotificationsConfig{Enabled: p.Enabled}
	if p.Events != nil {
		out.Events.TaskFailed = p.Events.TaskFailed
		out.Events.RunComplete = p.Events.RunComplete
		out.Events.WeeklyDigest = p.Events.WeeklyDigest
	}
	if p.Sounds != nil {
		out.Sounds.Enabled = p.Sounds.Enabled
		out.Sounds.TaskFailed = p.Sounds.TaskFailed
		out.Sounds.RunComplete = p.Sounds.RunComplete
		out.Sounds.Volume = p.Sounds.Volume
	}
	if p.QuietHours != nil {
		out.QuietHours.Enabled = p.QuietHours.Enabled
		out.QuietHours.Start = p.QuietHours.Start
		out.QuietHours.End = p.QuietHours.End
	}
	out.DigestSchedule = p.DigestSchedule
	return out
}
