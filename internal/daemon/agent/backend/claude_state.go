package backend

import (
	"encoding/json"
	"runtime"
	"strings"
	"time"
)

// claudeEventsEnv names the file the hooks of claudeHookSettings append to.
const claudeEventsEnv = "WATCHFIRE_AGENT_EVENTS"

// claudeHookSettings makes Claude Code append every event Watchfire cares
// about to a file, one JSON object per line. Claude merges these hooks with
// the user's own. A single printf keeps lines whole when two hooks overlap.
func claudeHookSettings() string {
	type hook struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	}
	type group struct {
		Matcher string `json:"matcher,omitempty"`
		Hooks   []hook `json:"hooks"`
	}
	write := func(matcher string) []group {
		return []group{{Matcher: matcher, Hooks: []hook{{
			Type:    "command",
			Command: `[ -z "$` + claudeEventsEnv + `" ] || printf '%s\n' "$(cat)" >> "$` + claudeEventsEnv + `" 2>/dev/null || true`,
			Timeout: 5,
		}}}}
	}
	const dialogs = "AskUserQuestion|ExitPlanMode"
	data, _ := json.Marshal(map[string]any{"hooks": map[string][]group{
		"SessionStart":       write(""),
		"UserPromptSubmit":   write(""),
		"Stop":               write(""),
		"StopFailure":        write(""),
		"PreToolUse":         write(dialogs),
		"PostToolUse":        write(dialogs),
		"PostToolUseFailure": write(dialogs),
		"Notification":       write("auth_success|quota_auto_resume_fired"),
	}})
	return string(data)
}

// claudeStateArgs are the extra argument and variable that turn reports on.
// Hook commands need a POSIX shell, which Windows may not have; there the
// screen stays the only source.
func claudeStateArgs(eventsFile string) (args, env []string) {
	if eventsFile == "" || runtime.GOOS == "windows" {
		return nil, nil
	}
	return []string{"--settings", claudeHookSettings()}, []string{claudeEventsEnv + "=" + eventsFile}
}

// StateFile implements StateReporter.
func (c *Claude) StateFile(eventsFile, _, _ string, _ time.Time) string { return eventsFile }

// ParseState implements StateReporter.
func (c *Claude) ParseState(line []byte) StateEvent {
	var ev struct {
		Event            string            `json:"hook_event_name"`
		Transcript       string            `json:"transcript_path"`
		AgentID          string            `json:"agent_id"`
		Error            string            `json:"error"`
		LastMessage      string            `json:"last_assistant_message"`
		Background       []json.RawMessage `json:"background_tasks"`
		Scheduled        []json.RawMessage `json:"session_crons"`
		NotificationType string            `json:"notification_type"`
		ToolName         string            `json:"tool_name"`
		ToolInput        struct {
			Questions []struct {
				Question string `json:"question"`
				Options  []struct {
					Label       string `json:"label"`
					Description string `json:"description"`
				} `json:"options"`
			} `json:"questions"`
			Plan string `json:"plan"`
		} `json:"tool_input"`
	}
	if json.Unmarshal(line, &ev) != nil {
		return StateEvent{}
	}
	out := StateEvent{Transcript: ev.Transcript}
	switch ev.Event {
	case "SessionStart":
		out.Kind = StateStarted
	case "UserPromptSubmit":
		out.Kind = StateWorking
	case "PreToolUse":
		out.Kind = StateQuestion
		if ev.ToolName == "ExitPlanMode" {
			out.Message = "Approve this plan?\n" + ev.ToolInput.Plan
			break
		}
		for i, q := range ev.ToolInput.Questions {
			if i > 0 {
				out.Message += "\n"
			}
			out.Message += q.Question
		}
		// Several questions are asked one after the other; the options of
		// the first are the ones on screen.
		if len(ev.ToolInput.Questions) > 0 {
			for _, o := range ev.ToolInput.Questions[0].Options {
				out.Options = append(out.Options, o.Label)
				out.Details = append(out.Details, o.Description)
			}
		}
	case "PostToolUse", "PostToolUseFailure":
		out.Kind = StateAnswered
	case "Stop":
		if ev.AgentID != "" {
			return StateEvent{} // a helper agent's turn, not the session's
		}
		out.Kind = StateIdle
		out.Background = len(ev.Background)+len(ev.Scheduled) > 0
	case "StopFailure":
		if ev.AgentID != "" {
			return StateEvent{}
		}
		out.Kind = StateIdle
		out.Message = strings.TrimSpace(ev.LastMessage)
		if out.Message == "" {
			out.Message = ev.Error
		}
		switch ev.Error {
		case "rate_limit":
			out.Kind = StateLimited
		case "authentication_failed", "oauth_org_not_allowed", "account_on_hold", "billing_error", "cloud_credential_error":
			out.Kind = StateAuth
		}
	case "Notification":
		switch ev.NotificationType {
		case "auth_success":
			out.Kind = StateLoggedIn
		case "quota_auto_resume_fired":
			out.Kind = StateWorking
		}
	}
	return out
}
