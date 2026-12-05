package insights

import (
	"testing"
	"time"

	"github.com/watchfire-io/watchfire/internal/models"
)

func run(agent, mode string, end time.Time, mins int, tokens int64) SessionRun {
	r := SessionRun{
		Agent:     agent,
		Mode:      mode,
		StartedAt: end.Add(-time.Duration(mins) * time.Minute),
		EndedAt:   end,
	}
	if tokens > 0 {
		r.HasUsage = true
		r.Usage = models.LogUsage{Input: tokens / 2, Output: tokens / 2, Messages: 1}
	}
	return r
}

func TestApplyProjectSessions(t *testing.T) {
	day1 := time.Date(2026, 3, 10, 12, 0, 0, 0, time.Local)
	day2 := day1.Add(24 * time.Hour)
	p := &ProjectInsights{
		WindowStart: day1.Add(-time.Hour),
		WindowEnd:   day2.Add(time.Hour),
		TasksByDay:  []ProjectDayBucket{{Date: bucketKey(day2), Count: 1, Succeeded: 1}},
		AgentBreakdown: []ProjectAgentRow{
			{Agent: "codex", Count: 3},
		},
	}
	ApplyProjectSessions(p, []SessionRun{
		run("claude-code", "chat", day1, 10, 1000),
		run("claude-code", "wildfire", day2, 5, 0),
		run("codex", "task", day2, 5, 0),
		run("claude-code", "chat", day1.Add(-48*time.Hour), 5, 9999), // outside window
	})

	if p.SessionsTotal != 3 || p.SessionsInteractive != 1 {
		t.Fatalf("sessions = %d (interactive %d), want 3 (1)", p.SessionsTotal, p.SessionsInteractive)
	}
	if p.SessionsWithTokens != 1 || p.TokensTotal() != 1000 {
		t.Fatalf("tokens = %d from %d sessions, want 1000 from 1", p.TokensTotal(), p.SessionsWithTokens)
	}
	if want := int64(20 * time.Minute / time.Millisecond); p.SessionsDurationMs != want {
		t.Fatalf("duration = %d, want %d", p.SessionsDurationMs, want)
	}
	// A day with only a chat gets its own bucket, in date order.
	if len(p.TasksByDay) != 2 || p.TasksByDay[0].Date != bucketKey(day1) {
		t.Fatalf("day buckets = %+v", p.TasksByDay)
	}
	if p.TasksByDay[0].Sessions != 1 || p.TasksByDay[0].Tokens != 1000 || p.TasksByDay[1].Sessions != 2 {
		t.Fatalf("day buckets = %+v", p.TasksByDay)
	}
	// Agents are ranked by sessions; an agent seen only in sessions is added.
	if len(p.AgentBreakdown) != 2 || p.AgentBreakdown[0].Agent != "claude-code" || p.AgentBreakdown[0].Sessions != 2 {
		t.Fatalf("agents = %+v", p.AgentBreakdown)
	}
	if p.AgentBreakdown[1].Agent != "codex" || p.AgentBreakdown[1].Count != 3 || p.AgentBreakdown[1].Sessions != 1 {
		t.Fatalf("agents = %+v", p.AgentBreakdown)
	}
}

func TestApplyGlobalSessionsRanksAndAddsProjects(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.Local)
	a := models.ProjectEntry{ProjectID: "a", Name: "alpha"}
	b := models.ProjectEntry{ProjectID: "b", Name: "beta"}
	g := &GlobalInsights{
		// alpha completed tasks; beta only ran chats.
		TopProjects: []GlobalTopProject{{ProjectID: "a", ProjectName: "alpha", Count: 4}},
	}
	runs := map[string][]SessionRun{
		"a": {run("claude-code", "task", now, 5, 100)},
		"b": {run("claude-code", "chat", now, 5, 300), run("claude-code", "chat", now, 5, 0)},
	}
	ApplyGlobalSessions(g, []models.ProjectEntry{a, b},
		func(p models.ProjectEntry) []SessionRun { return runs[p.ProjectID] },
		func(models.ProjectEntry) string { return "#fff" })

	if g.SessionsTotal != 3 || g.TokensTotal() != 400 || g.SessionsWithTokens != 2 {
		t.Fatalf("totals = %+v", g.SessionTotals)
	}
	if len(g.TopProjects) != 2 || g.TopProjects[0].ProjectID != "b" {
		t.Fatalf("top projects = %+v", g.TopProjects)
	}
	if g.TopProjects[0].Sessions != 2 || g.TopProjects[0].Tokens != 300 || g.TopProjects[0].ProjectColor != "#fff" {
		t.Fatalf("beta row = %+v", g.TopProjects[0])
	}
	if g.TopProjects[1].Sessions != 1 || g.TopProjects[1].Count != 4 {
		t.Fatalf("alpha row = %+v", g.TopProjects[1])
	}
}
