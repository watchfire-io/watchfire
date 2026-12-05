// v11 — the session seam the Telegram bridge's /sessions and /session
// verbs act through. It reuses SessionService, so Telegram lists and
// starts sessions exactly as the CLI, TUI and GUI do. No PTY access:
// starting, stopping and listing only.

package server

import (
	"context"
	"fmt"

	"github.com/watchfire-io/watchfire/internal/daemon/telegram"
	pb "github.com/watchfire-io/watchfire/proto"
)

type telegramSessionController struct {
	svc *sessionService
}

func telegramSessionInfo(s *pb.Session) telegram.SessionInfo {
	return telegram.SessionInfo{
		SessionID:   s.SessionId,
		Slot:        int(s.Slot),
		Title:       s.Title,
		Mode:        s.Mode,
		TaskNumber:  int(s.TaskNumber),
		Workspace:   s.Workspace,
		Branch:      s.Branch,
		Interactive: s.Interactive,
		State:       s.State,
		Agent:       s.Agent,
		Running:     s.IsRunning,
	}
}

func (c *telegramSessionController) ListSessions(projectID string) ([]telegram.SessionInfo, error) {
	list, err := c.svc.ListSessions(context.Background(), &pb.ListSessionsRequest{ProjectId: projectID})
	if err != nil {
		return nil, err
	}
	out := make([]telegram.SessionInfo, 0, len(list.Sessions))
	for _, s := range list.Sessions {
		out = append(out, telegramSessionInfo(s))
	}
	return out, nil
}

func (c *telegramSessionController) StartSession(ctx context.Context, projectID, workspace, prompt string) (telegram.SessionInfo, error) {
	sess, err := c.svc.StartSession(ctx, &pb.StartSessionRequest{
		Meta:      &pb.RequestMeta{Origin: "telegram"},
		ProjectId: projectID,
		Prompt:    prompt,
		Workspace: workspace,
		// Rows/Cols 0: the daemon's default PTY size, like the bridge's
		// other starts (there is no client terminal to measure).
	})
	if err != nil {
		return telegram.SessionInfo{}, err
	}
	return telegramSessionInfo(sess), nil
}

func (c *telegramSessionController) StopSession(projectID string, slot int) (telegram.SessionInfo, error) {
	list, err := c.svc.ListSessions(context.Background(), &pb.ListSessionsRequest{ProjectId: projectID})
	if err != nil {
		return telegram.SessionInfo{}, err
	}
	for _, s := range list.Sessions {
		if !s.IsRunning || int(s.Slot) != slot {
			continue
		}
		if s.SessionId == "" {
			return telegram.SessionInfo{}, fmt.Errorf("slot %d is the project's main agent — use /stop for that", slot)
		}
		if _, err := c.svc.StopSession(context.Background(), &pb.SessionRef{ProjectId: projectID, SessionId: s.SessionId}); err != nil {
			return telegram.SessionInfo{}, err
		}
		return telegramSessionInfo(s), nil
	}
	return telegram.SessionInfo{}, fmt.Errorf("no session is running in slot %d — see /sessions", slot)
}
