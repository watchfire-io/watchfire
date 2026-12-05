// Package insights — v6.0 Ember cross-project rollup aggregator.
//
// Splits cleanly from the v6.0 export package (csv.go / markdown.go /
// export.go) so the dashboard rollup card and the TUI fleet overlay can
// share one cached Go struct. The proto contract lives at
// `proto/watchfire.proto:GlobalInsights` and is constructed in
// `internal/daemon/server/insights_service.go:GetGlobalInsights`.
//
// Cache cascade: any per-project metrics change drops both the per-project
// cache (introduced in 0057) and the fleet `_global.json` cache. The
// invalidation entry points live in cache.go.
package insights

import (
	"sort"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/models"
)

// GlobalInsights mirrors `watchfire.GlobalInsights` proto. The Go-side
// JSON tags double as the on-disk cache schema.
type GlobalInsights struct {
	WindowStart time.Time `json:"window_start"`
	WindowEnd   time.Time `json:"window_end"`

	TasksTotal     int `json:"tasks_total"`
	TasksSucceeded int `json:"tasks_succeeded"`
	TasksFailed    int `json:"tasks_failed"`

	TasksByDay     []GlobalDayBucket  `json:"tasks_by_day"`
	TopProjects    []GlobalTopProject `json:"top_projects"`
	AgentBreakdown []GlobalAgentRow   `json:"agent_breakdown"`

	TotalDurationMs  int64   `json:"total_duration_ms"`
	TotalCostUSD     float64 `json:"total_cost_usd"`
	TasksMissingCost int     `json:"tasks_missing_cost"`

	// v8.0 Inferno — fleet-wide shipped-code rollup (task 0115). Mirrors
	// ProjectInsights: tasks lacking code metrics contribute zeros and
	// are tallied in MetricsMissingCode. Cached JSON without these keys
	// reads them as zero.
	TotalCommits       int `json:"total_commits"`
	TotalFilesChanged  int `json:"total_files_changed"`
	TotalLinesAdded    int `json:"total_lines_added"`
	TotalLinesRemoved  int `json:"total_lines_removed"`
	NetLines           int `json:"net_lines"`
	TasksMerged        int `json:"tasks_merged"`
	TasksViaPR         int `json:"tasks_via_pr"`
	MetricsMissingCode int `json:"metrics_missing_code"`

	// v11 — sessions run and tokens spent across the fleet (sessions.go).
	SessionTotals
}

// GlobalDayBucket — one calendar-day worth of completed-task counts.
type GlobalDayBucket struct {
	Date      string `json:"date"`
	Count     int    `json:"count"`
	Succeeded int    `json:"succeeded"`
	Failed    int    `json:"failed"`

	// v8.0 Inferno — code churn for the day (task 0115).
	LinesAdded   int `json:"lines_added"`
	LinesRemoved int `json:"lines_removed"`

	// v11 — sessions that ended on the day and the tokens they used.
	Sessions int   `json:"sessions"`
	Tokens   int64 `json:"tokens"`
}

// GlobalTopProject is one row of the top-projects pill list. Sorted by
// Count desc, ties broken by name asc.
type GlobalTopProject struct {
	ProjectID    string  `json:"project_id"`
	ProjectName  string  `json:"project_name"`
	ProjectColor string  `json:"project_color"`
	Count        int     `json:"count"`
	SuccessRate  float64 `json:"success_rate"`

	// v8.0 Inferno — per-project shipped-code totals over the window so the
	// fleet rollup can rank/compare projects by churn, not only task count.
	Commits      int `json:"commits"`
	LinesAdded   int `json:"lines_added"`
	LinesRemoved int `json:"lines_removed"`
	NetLines     int `json:"net_lines"`
	// Merges — completed tasks merged in the window (silent merge or auto-PR),
	// so the mission-control per-card "shipped" line can show a merge count.
	Merges int `json:"merges"`

	// v11 — sessions the project ran in the window and the tokens they
	// used. Rows are ranked by Sessions.
	Sessions int   `json:"sessions"`
	Tokens   int64 `json:"tokens"`
}

// GlobalAgentRow rolls one backend agent across every project in the window.
type GlobalAgentRow struct {
	Agent          string  `json:"agent"`
	Count          int     `json:"count"`
	SuccessRate    float64 `json:"success_rate"`
	AvgDurationMs  int64   `json:"avg_duration_ms"`
	TotalTokensIn  int64   `json:"total_tokens_in"`
	TotalTokensOut int64   `json:"total_tokens_out"`
	TotalCostUSD   float64 `json:"total_cost_usd"`

	// v8.0 Inferno — output-per-agent across the fleet (task 0115).
	Commits      int `json:"commits"`
	LinesAdded   int `json:"lines_added"`
	LinesRemoved int `json:"lines_removed"`

	// v11 — sessions the agent ran. TotalTokensIn / TotalTokensOut above
	// are summed from those sessions' transcripts.
	Sessions         int   `json:"sessions"`
	TokensCacheRead  int64 `json:"tokens_cache_read"`
	TokensCacheWrite int64 `json:"tokens_cache_write"`
}

// MaxTopProjects is the *recommended client-side* cap for a rollup pill
// list. The dashboard renders a single row at ~64px tall — five pills
// already wraps awkwardly on narrow widths.
//
// v9.2: it is deliberately NOT applied server-side. `TopProjects` carries
// every project with activity in the window, because consumers read it for
// two different jobs: the top-N pill row (which wants a cap) and per-project
// shipped-code lookup on the dashboard list rows (which wants every project).
// Capping in the daemon meant a project ranked #6 by task count showed no
// churn at all, however much code it had shipped. Renderers that want a
// leaderboard slice to this constant themselves.
const MaxTopProjects = 5

// LoadGlobalInsights computes the fleet-wide rollup. Reads the cache first
// and falls back to a fresh fan-out across every registered project.
//
// Cost data is currently absent — task 0056 (per-task metrics capture) is
// the source of truth for token / cost numbers, and lands in a separate
// PR. Until then `TotalCostUSD` is 0 and every completed task counts as
// `tasks_missing_cost`, which is what the GUI partial-data caveat reads.
func LoadGlobalInsights(windowStart, windowEnd time.Time) (*GlobalInsights, error) {
	if cached, ok := readGlobalCache(windowStart, windowEnd); ok {
		return cached, nil
	}
	out, err := computeGlobalInsights(windowStart, windowEnd)
	if err != nil {
		return nil, err
	}
	writeGlobalCache(out)
	return out, nil
}

// ComputeGlobalInsightsForTasks is the testable seam — it takes a
// pre-fetched per-project task slice keyed by ProjectEntry, so unit tests
// don't have to write tasks to disk.
//
// metricsFor resolves a task's `<n>.metrics.yaml` record for the v8.0
// code-output rollup; it may be nil (no rollup) or return nil for a task
// without a metrics file. Either way the task is counted in
// MetricsMissingCode and contributes zero code output.
func ComputeGlobalInsightsForTasks(
	windowStart, windowEnd time.Time,
	projects []models.ProjectEntry,
	tasksFor func(p models.ProjectEntry) []*models.Task,
	colorFor func(p models.ProjectEntry) string,
	metricsFor func(p models.ProjectEntry, t *models.Task) *models.TaskMetrics,
) *GlobalInsights {
	g := &GlobalInsights{WindowStart: windowStart, WindowEnd: windowEnd}

	// Aggregate counters.
	dayDone := map[string]int{}
	dayFailed := map[string]int{}
	dayLinesAdded := map[string]int{}
	dayLinesRemoved := map[string]int{}
	durationsByAgent := map[string][]int64{}
	doneByAgent := map[string]int{}
	failedByAgent := map[string]int{}
	commitsByAgent := map[string]int{}
	linesAddedByAgent := map[string]int{}
	linesRemovedByAgent := map[string]int{}

	var perProject []rollupProjTally

	for _, entry := range projects {
		tally := rollupProjTally{entry: entry, color: colorFor(entry)}
		tasks := tasksFor(entry)
		for _, t := range tasks {
			if t == nil || t.HiddenFromInsights() {
				continue
			}
			if t.Status != models.TaskStatusDone {
				continue
			}
			// Metrics are fetched before the window filter because the
			// metrics capture time doubles as the completed_at fallback
			// for pre-v9.1 tasks that never got a stamp.
			var m *models.TaskMetrics
			if metricsFor != nil {
				m = metricsFor(entry, t)
			}
			completedAt := EffectiveCompletedAt(t, m)
			if completedAt == nil || !inWindow(*completedAt, windowStart, windowEnd) {
				continue
			}
			key := bucketKey(*completedAt)
			agent := agentKey(t.Agent)
			tally.count++
			g.TasksTotal++
			g.TasksMissingCost++ // task 0056 not yet wired — cost is always missing
			if t.Success != nil && *t.Success {
				g.TasksSucceeded++
				dayDone[key]++
				doneByAgent[agent]++
				tally.succeeded++
			} else {
				g.TasksFailed++
				dayFailed[key]++
				failedByAgent[agent]++
				tally.failed++
			}
			if t.StartedAt != nil {
				ms := completedAt.Sub(*t.StartedAt).Milliseconds()
				if ms > 0 {
					g.TotalDurationMs += ms
					durationsByAgent[agent] = append(durationsByAgent[agent], ms)
				}
			}

			// v8.0 code-output rollup — tolerant of missing metrics.
			cf := codeFieldsFrom(m)
			if !cf.hasCode {
				g.MetricsMissingCode++
			}
			g.TotalCommits += cf.commits
			g.TotalFilesChanged += cf.filesChanged
			g.TotalLinesAdded += cf.linesAdded
			g.TotalLinesRemoved += cf.linesRemoved
			if cf.merged {
				g.TasksMerged++
				tally.merges++
			}
			if cf.viaPR {
				g.TasksViaPR++
			}
			dayLinesAdded[key] += cf.linesAdded
			dayLinesRemoved[key] += cf.linesRemoved
			commitsByAgent[agent] += cf.commits
			linesAddedByAgent[agent] += cf.linesAdded
			linesRemovedByAgent[agent] += cf.linesRemoved
			tally.commits += cf.commits
			tally.linesAdded += cf.linesAdded
			tally.linesRemoved += cf.linesRemoved
		}
		if tally.count > 0 {
			perProject = append(perProject, tally)
		}
	}

	g.NetLines = g.TotalLinesAdded - g.TotalLinesRemoved
	g.TasksByDay = mergeDayBuckets(dayDone, dayFailed, dayLinesAdded, dayLinesRemoved)
	g.AgentBreakdown = buildAgentRows(
		doneByAgent, failedByAgent, durationsByAgent,
		commitsByAgent, linesAddedByAgent, linesRemovedByAgent,
	)
	g.TopProjects = pickTopProjects(perProject)

	return g
}

func computeGlobalInsights(windowStart, windowEnd time.Time) (*GlobalInsights, error) {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return nil, err
	}
	if index == nil {
		return &GlobalInsights{WindowStart: windowStart, WindowEnd: windowEnd}, nil
	}

	tasksFor := func(p models.ProjectEntry) []*models.Task {
		tasks, terr := config.LoadAllTasks(p.Path)
		if terr != nil {
			return nil
		}
		return tasks
	}
	colorFor := func(p models.ProjectEntry) string {
		proj, lerr := config.LoadProject(p.Path)
		if lerr != nil || proj == nil {
			return ""
		}
		return proj.Color
	}
	metricsFor := func(p models.ProjectEntry, t *models.Task) *models.TaskMetrics {
		if t == nil {
			return nil
		}
		m, merr := config.ReadMetrics(p.Path, t.TaskNumber)
		if merr != nil {
			return nil // tolerate a malformed/unreadable metrics file as "missing"
		}
		return m
	}

	out := ComputeGlobalInsightsForTasks(windowStart, windowEnd, index.Projects, tasksFor, colorFor, metricsFor)
	ApplyGlobalSessions(out, index.Projects, func(p models.ProjectEntry) []SessionRun {
		return LoadSessionRuns(p.ProjectID)
	}, colorFor)
	return out, nil
}

func mergeDayBuckets(dayDone, dayFailed, dayLinesAdded, dayLinesRemoved map[string]int) []GlobalDayBucket {
	keys := unionKeys(dayDone, dayFailed, dayLinesAdded, dayLinesRemoved)
	sort.Strings(keys)
	out := make([]GlobalDayBucket, 0, len(keys))
	for _, k := range keys {
		s, f := dayDone[k], dayFailed[k]
		out = append(out, GlobalDayBucket{
			Date:         k,
			Count:        s + f,
			Succeeded:    s,
			Failed:       f,
			LinesAdded:   dayLinesAdded[k],
			LinesRemoved: dayLinesRemoved[k],
		})
	}
	return out
}

func buildAgentRows(
	done, failed map[string]int,
	durations map[string][]int64,
	commits, linesAdded, linesRemoved map[string]int,
) []GlobalAgentRow {
	all := unionKeys(done, failed)
	out := make([]GlobalAgentRow, 0, len(all))
	for _, k := range all {
		count := done[k] + failed[k]
		row := GlobalAgentRow{Agent: k, Count: count}
		if count > 0 {
			row.SuccessRate = float64(done[k]) / float64(count)
		}
		row.AvgDurationMs = averageInt64(durations[k])
		row.Commits = commits[k]
		row.LinesAdded = linesAdded[k]
		row.LinesRemoved = linesRemoved[k]
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Agent < out[j].Agent
	})
	return out
}

type rollupProjTally struct {
	entry        models.ProjectEntry
	color        string
	count        int
	succeeded    int
	failed       int
	commits      int
	linesAdded   int
	linesRemoved int
	merges       int
}

// pickTopProjects sorts every project that had activity in the window by
// completed-task count descending (name as a stable tiebreak). It does not
// truncate — see MaxTopProjects for why the cap is a renderer concern.
func pickTopProjects(rows []rollupProjTally) []GlobalTopProject {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].count != rows[j].count {
			return rows[i].count > rows[j].count
		}
		return rows[i].entry.Name < rows[j].entry.Name
	})
	out := make([]GlobalTopProject, 0, len(rows))
	for _, r := range rows {
		var rate float64
		if r.count > 0 {
			rate = float64(r.succeeded) / float64(r.count)
		}
		out = append(out, GlobalTopProject{
			ProjectID:    r.entry.ProjectID,
			ProjectName:  r.entry.Name,
			ProjectColor: r.color,
			Count:        r.count,
			SuccessRate:  rate,
			Commits:      r.commits,
			LinesAdded:   r.linesAdded,
			LinesRemoved: r.linesRemoved,
			NetLines:     r.linesAdded - r.linesRemoved,
			Merges:       r.merges,
		})
	}
	return out
}
