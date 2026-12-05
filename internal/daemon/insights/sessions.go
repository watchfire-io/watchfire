// Package insights — v11 session and token rollup.
//
// A task is a unit of planning; a session is a unit of work the agents
// actually did. Chats, hand-started sessions, wildfire phases and task runs
// all leave one session log behind, so the logs are the honest count of
// "how much ran". Token usage comes from each session's JSONL transcript.
//
// The task rollup (project.go / global.go) stays the source for shipped
// code; this file layers sessions and tokens on top of it.
package insights

import (
	"sort"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/metrics"
	"github.com/watchfire-io/watchfire/internal/models"
)

// SessionTotals is the session and token part of a rollup. It is embedded
// in ProjectInsights and GlobalInsights, so its JSON keys sit at the top
// level of the cached payload.
type SessionTotals struct {
	// SessionsTotal counts every agent session that ended in the window.
	SessionsTotal int `json:"sessions_total"`
	// SessionsInteractive counts the ones a person drove (chat and
	// hand-started sessions); the rest were automated.
	SessionsInteractive int   `json:"sessions_interactive"`
	SessionsDurationMs  int64 `json:"sessions_duration_ms"`

	TokensInput      int64 `json:"tokens_input"`
	TokensOutput     int64 `json:"tokens_output"`
	TokensCacheRead  int64 `json:"tokens_cache_read"`
	TokensCacheWrite int64 `json:"tokens_cache_write"`
	// SessionsWithTokens is how many sessions carried token data, so a
	// surface can say "tokens from N of M sessions" instead of implying
	// the total is complete.
	SessionsWithTokens int `json:"sessions_with_tokens"`
}

// TokensTotal is every token processed in the window.
func (s SessionTotals) TokensTotal() int64 {
	return s.TokensInput + s.TokensOutput + s.TokensCacheRead + s.TokensCacheWrite
}

// SessionRun is one finished agent session, read from its session log.
type SessionRun struct {
	LogID      string
	Agent      string
	Mode       string
	TaskNumber int
	StartedAt  time.Time
	EndedAt    time.Time
	Usage      models.LogUsage
	// HasUsage is false for sessions without a transcript or whose
	// transcript recorded no token usage (non-Claude backends today).
	HasUsage bool
}

// Interactive reports whether a person drove the session.
func (r SessionRun) Interactive() bool {
	return r.Mode == "chat" || r.Mode == "session"
}

// when is the timestamp a session is bucketed and windowed by: its end,
// falling back to its start for a log with no usable end stamp.
func (r SessionRun) when() time.Time {
	if !r.EndedAt.IsZero() {
		return r.EndedAt
	}
	return r.StartedAt
}

// LoadSessionRuns reads every session log of a project. Token usage is read
// from the per-log sidecar, which is computed from the transcript and
// written the first time a log is seen.
func LoadSessionRuns(projectID string) []SessionRun {
	logs, err := config.ListLogs(projectID)
	if err != nil {
		return nil
	}
	out := make([]SessionRun, 0, len(logs))
	for _, l := range logs {
		if l == nil {
			continue
		}
		run := SessionRun{
			LogID:      l.LogID,
			Agent:      l.Agent,
			Mode:       l.Mode,
			TaskNumber: l.TaskNumber,
			StartedAt:  parseLogTime(l.StartedAt),
			EndedAt:    parseLogTime(l.EndedAt),
		}
		if run.when().IsZero() {
			continue
		}
		if l.HasTranscript {
			run.Usage = sessionUsage(projectID, l.LogID, run.StartedAt)
			run.HasUsage = run.Usage.Messages > 0
		}
		out = append(out, run)
	}
	return out
}

// sessionUsage reads a log's token usage, computing and storing it when the
// sidecar is missing. Only responses from `since` on count: a resumed
// session's transcript also holds the runs before it.
func sessionUsage(projectID, logID string, since time.Time) models.LogUsage {
	if u, ok := config.ReadLogUsage(projectID, logID); ok {
		return u
	}
	path, err := config.LogTranscriptPath(projectID, logID)
	if err != nil {
		return models.LogUsage{}
	}
	u, err := metrics.TranscriptUsageSince(path, since)
	if err != nil {
		return models.LogUsage{} // unreadable transcript — retry next time
	}
	_ = config.WriteLogUsage(projectID, logID, u)
	return u
}

func parseLogTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// sessionTally accumulates the runs that fall inside a window.
type sessionTally struct {
	totals      SessionTotals
	daySessions map[string]int
	dayTokens   map[string]int64
	agents      map[string]*agentSessionTally
}

type agentSessionTally struct {
	sessions   int
	in, out    int64
	cacheRead  int64
	cacheWrite int64
}

func newSessionTally() *sessionTally {
	return &sessionTally{
		daySessions: map[string]int{},
		dayTokens:   map[string]int64{},
		agents:      map[string]*agentSessionTally{},
	}
}

// add counts the runs inside the window and returns their totals alone, so
// a caller rolling several projects into one tally can also keep a
// per-project figure.
func (t *sessionTally) add(runs []SessionRun, windowStart, windowEnd time.Time) SessionTotals {
	var own SessionTotals
	for i := range runs {
		r := &runs[i]
		at := r.when()
		if !inWindow(at, windowStart, windowEnd) {
			continue
		}
		own.SessionsTotal++
		if r.Interactive() {
			own.SessionsInteractive++
		}
		if !r.StartedAt.IsZero() && r.EndedAt.After(r.StartedAt) {
			own.SessionsDurationMs += r.EndedAt.Sub(r.StartedAt).Milliseconds()
		}
		key := bucketKey(at)
		t.daySessions[key]++
		agent := agentKey(r.Agent)
		a := t.agents[agent]
		if a == nil {
			a = &agentSessionTally{}
			t.agents[agent] = a
		}
		a.sessions++
		if !r.HasUsage {
			continue
		}
		own.SessionsWithTokens++
		own.TokensInput += r.Usage.Input
		own.TokensOutput += r.Usage.Output
		own.TokensCacheRead += r.Usage.CacheRead
		own.TokensCacheWrite += r.Usage.CacheWrite
		t.dayTokens[key] += r.Usage.Total()
		a.in += r.Usage.Input
		a.out += r.Usage.Output
		a.cacheRead += r.Usage.CacheRead
		a.cacheWrite += r.Usage.CacheWrite
	}
	t.totals.SessionsTotal += own.SessionsTotal
	t.totals.SessionsInteractive += own.SessionsInteractive
	t.totals.SessionsDurationMs += own.SessionsDurationMs
	t.totals.SessionsWithTokens += own.SessionsWithTokens
	t.totals.TokensInput += own.TokensInput
	t.totals.TokensOutput += own.TokensOutput
	t.totals.TokensCacheRead += own.TokensCacheRead
	t.totals.TokensCacheWrite += own.TokensCacheWrite
	return own
}

func (t *sessionTally) dayKeys() []string {
	seen := map[string]struct{}{}
	for k := range t.daySessions {
		seen[k] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	return out
}

// ApplyProjectSessions layers a project's session runs onto its task rollup:
// totals, a sessions/tokens figure on every day bucket, and a sessions/tokens
// figure on every agent row. Days and agents that only had sessions (a chat
// that shipped no task) get rows of their own.
func ApplyProjectSessions(p *ProjectInsights, runs []SessionRun) {
	if p == nil {
		return
	}
	tally := newSessionTally()
	tally.add(runs, p.WindowStart, p.WindowEnd)
	p.SessionTotals = tally.totals

	byDate := map[string]int{}
	for i := range p.TasksByDay {
		byDate[p.TasksByDay[i].Date] = i
	}
	for _, k := range tally.dayKeys() {
		i, ok := byDate[k]
		if !ok {
			p.TasksByDay = append(p.TasksByDay, ProjectDayBucket{Date: k})
			i = len(p.TasksByDay) - 1
		}
		p.TasksByDay[i].Sessions = tally.daySessions[k]
		p.TasksByDay[i].Tokens = tally.dayTokens[k]
	}
	sort.Slice(p.TasksByDay, func(i, j int) bool { return p.TasksByDay[i].Date < p.TasksByDay[j].Date })

	byAgent := map[string]int{}
	for i := range p.AgentBreakdown {
		byAgent[p.AgentBreakdown[i].Agent] = i
	}
	for name, a := range tally.agents {
		i, ok := byAgent[name]
		if !ok {
			p.AgentBreakdown = append(p.AgentBreakdown, ProjectAgentRow{Agent: name})
			i = len(p.AgentBreakdown) - 1
		}
		row := &p.AgentBreakdown[i]
		row.Sessions = a.sessions
		row.TotalTokensIn = a.in
		row.TotalTokensOut = a.out
		row.TokensCacheRead = a.cacheRead
		row.TokensCacheWrite = a.cacheWrite
	}
	sort.Slice(p.AgentBreakdown, func(i, j int) bool {
		a, b := p.AgentBreakdown[i], p.AgentBreakdown[j]
		if a.Sessions != b.Sessions {
			return a.Sessions > b.Sessions
		}
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Agent < b.Agent
	})
}

// ApplyGlobalSessions is the fleet version of ApplyProjectSessions. It also
// puts a session and token figure on every project row, adds rows for
// projects that ran sessions but completed no task in the window, and ranks
// the rows by sessions run.
func ApplyGlobalSessions(
	g *GlobalInsights,
	projects []models.ProjectEntry,
	runsFor func(p models.ProjectEntry) []SessionRun,
	colorFor func(p models.ProjectEntry) string,
) {
	if g == nil || runsFor == nil {
		return
	}
	tally := newSessionTally()
	byProject := map[string]int{}
	for i := range g.TopProjects {
		byProject[g.TopProjects[i].ProjectID] = i
	}
	for _, entry := range projects {
		own := tally.add(runsFor(entry), g.WindowStart, g.WindowEnd)
		if own.SessionsTotal == 0 {
			continue
		}
		i, ok := byProject[entry.ProjectID]
		if !ok {
			color := ""
			if colorFor != nil {
				color = colorFor(entry)
			}
			g.TopProjects = append(g.TopProjects, GlobalTopProject{
				ProjectID:    entry.ProjectID,
				ProjectName:  entry.Name,
				ProjectColor: color,
			})
			i = len(g.TopProjects) - 1
			byProject[entry.ProjectID] = i
		}
		g.TopProjects[i].Sessions = own.SessionsTotal
		g.TopProjects[i].Tokens = own.TokensTotal()
	}
	g.SessionTotals = tally.totals

	sort.SliceStable(g.TopProjects, func(i, j int) bool {
		a, b := g.TopProjects[i], g.TopProjects[j]
		if a.Sessions != b.Sessions {
			return a.Sessions > b.Sessions
		}
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.ProjectName < b.ProjectName
	})

	byDate := map[string]int{}
	for i := range g.TasksByDay {
		byDate[g.TasksByDay[i].Date] = i
	}
	for _, k := range tally.dayKeys() {
		i, ok := byDate[k]
		if !ok {
			g.TasksByDay = append(g.TasksByDay, GlobalDayBucket{Date: k})
			i = len(g.TasksByDay) - 1
		}
		g.TasksByDay[i].Sessions = tally.daySessions[k]
		g.TasksByDay[i].Tokens = tally.dayTokens[k]
	}
	sort.Slice(g.TasksByDay, func(i, j int) bool { return g.TasksByDay[i].Date < g.TasksByDay[j].Date })

	byAgent := map[string]int{}
	for i := range g.AgentBreakdown {
		byAgent[g.AgentBreakdown[i].Agent] = i
	}
	for name, a := range tally.agents {
		i, ok := byAgent[name]
		if !ok {
			g.AgentBreakdown = append(g.AgentBreakdown, GlobalAgentRow{Agent: name})
			i = len(g.AgentBreakdown) - 1
		}
		row := &g.AgentBreakdown[i]
		row.Sessions = a.sessions
		row.TotalTokensIn = a.in
		row.TotalTokensOut = a.out
		row.TokensCacheRead = a.cacheRead
		row.TokensCacheWrite = a.cacheWrite
	}
	sort.Slice(g.AgentBreakdown, func(i, j int) bool {
		a, b := g.AgentBreakdown[i], g.AgentBreakdown[j]
		if a.Sessions != b.Sessions {
			return a.Sessions > b.Sessions
		}
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Agent < b.Agent
	})
}
