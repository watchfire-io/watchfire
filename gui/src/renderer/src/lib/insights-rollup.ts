// Pure helpers for the v6.0 Ember dashboard rollup card. Kept out of the
// React component so the formatting + bar-sizing logic is unit-testable
// without spinning up a React renderer (matching the .test.mjs pattern
// used by useExportReport).

import type { GlobalInsights } from '../generated/watchfire_pb'

export const INSIGHTS_WINDOWS = ['7d', '30d', '90d', 'all'] as const
export type InsightsWindow = (typeof INSIGHTS_WINDOWS)[number]

export const INSIGHTS_WINDOW_KEY = 'wf-insights-window'
export const DEFAULT_INSIGHTS_WINDOW: InsightsWindow = 'all'

/** windowToRange returns ISO Date bounds for the given preset. `all` returns
 *  `{ start: undefined, end: undefined }` so the daemon treats it as
 *  unbounded. The dashboard end is always "now" so today's tasks show. */
export function windowToRange(
  window: InsightsWindow,
  now: Date = new Date()
): { start?: Date; end?: Date } {
  if (window === 'all') return {}
  const days = window === '7d' ? 7 : window === '90d' ? 90 : 30
  const start = new Date(now)
  start.setDate(start.getDate() - days)
  return { start, end: now }
}

export function readSavedWindow(): InsightsWindow {
  try {
    const saved = localStorage.getItem(INSIGHTS_WINDOW_KEY)
    if (saved && (INSIGHTS_WINDOWS as readonly string[]).includes(saved)) {
      return saved as InsightsWindow
    }
  } catch {
    /* storage unavailable — fall through */
  }
  return DEFAULT_INSIGHTS_WINDOW
}

export function saveWindow(window: InsightsWindow): void {
  try {
    localStorage.setItem(INSIGHTS_WINDOW_KEY, window)
  } catch {
    /* storage unavailable — ignore */
  }
}

// --- Chart aggregation controls (v10 Torch) --------------------------------
// The tasks chart can re-bucket the daemon's per-day series into weeks or
// months client-side, and optionally pair it with an aligned lines-of-code
// chart. Both choices persist like the window preset.

export const INSIGHTS_GRANULARITIES = ['day', 'week', 'month'] as const
export type InsightsGranularity = (typeof INSIGHTS_GRANULARITIES)[number]

export const INSIGHTS_GRANULARITY_KEY = 'wf-insights-granularity'
export const INSIGHTS_COMPARE_KEY = 'wf-insights-compare-lines'

export function readSavedGranularity(): InsightsGranularity {
  try {
    const saved = localStorage.getItem(INSIGHTS_GRANULARITY_KEY)
    if (saved && (INSIGHTS_GRANULARITIES as readonly string[]).includes(saved)) {
      return saved as InsightsGranularity
    }
  } catch {
    /* storage unavailable — fall through */
  }
  return 'day'
}

export function saveGranularity(g: InsightsGranularity): void {
  try {
    localStorage.setItem(INSIGHTS_GRANULARITY_KEY, g)
  } catch {
    /* storage unavailable — ignore */
  }
}

export function readSavedCompare(): boolean {
  try {
    return localStorage.getItem(INSIGHTS_COMPARE_KEY) === 'true'
  } catch {
    return false
  }
}

export function saveCompare(on: boolean): void {
  try {
    localStorage.setItem(INSIGHTS_COMPARE_KEY, String(on))
  } catch {
    /* storage unavailable — ignore */
  }
}

/** DayBucketLike is the normalized (bigint-free) bucket shape the chart
 *  helpers consume — the aggregation output for any granularity. `date` is
 *  the bucket's start day as `YYYY-MM-DD` (the day itself, the week's Monday,
 *  or the month's first). */
export interface DayBucketLike {
  date: string
  count: number
  succeeded: number
  failed: number
  linesAdded: number
  linesRemoved: number
  /** v11 — agent sessions that ended in the bucket, and the tokens they used. */
  sessions: number
  tokens: number
}

function toNum(v: number | bigint | undefined): number {
  return v === undefined ? 0 : typeof v === 'bigint' ? Number(v) : v
}

function pad2(n: number): string {
  return String(n).padStart(2, '0')
}

/** bucketKeyFor maps a `YYYY-MM-DD` day to its bucket-start key for the
 *  given granularity: the day itself, the Monday of its ISO week, or the
 *  first of its month. Unparseable keys pass through untouched (they group
 *  as themselves). */
export function bucketKeyFor(date: string, granularity: InsightsGranularity): string {
  if (granularity === 'day') return date
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(date)
  if (!m) return date
  const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]))
  if (Number.isNaN(d.getTime())) return date
  if (granularity === 'month') {
    return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-01`
  }
  // week: back up to Monday (getDay(): Sun=0 … Sat=6)
  d.setDate(d.getDate() - ((d.getDay() + 6) % 7))
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`
}

/** aggregateDayBuckets re-buckets the daemon's chronological per-day series
 *  into day/week/month buckets, summing counts and churn. Input order is
 *  preserved (the daemon emits days in order, so bucket starts come out in
 *  order too). Also normalizes any bigint churn fields to numbers. */
export function aggregateDayBuckets(
  buckets: ReadonlyArray<{
    date: string
    count: number | bigint
    succeeded: number | bigint
    failed: number | bigint
    linesAdded?: number | bigint
    linesRemoved?: number | bigint
    sessions?: number | bigint
    tokens?: number | bigint
  }>,
  granularity: InsightsGranularity
): DayBucketLike[] {
  const out: DayBucketLike[] = []
  const byKey = new Map<string, DayBucketLike>()
  for (const b of buckets) {
    const key = bucketKeyFor(b.date, granularity)
    let row = byKey.get(key)
    if (!row) {
      row = {
        date: key,
        count: 0,
        succeeded: 0,
        failed: 0,
        linesAdded: 0,
        linesRemoved: 0,
        sessions: 0,
        tokens: 0
      }
      byKey.set(key, row)
      out.push(row)
    }
    row.count += toNum(b.count)
    row.succeeded += toNum(b.succeeded)
    row.failed += toNum(b.failed)
    row.linesAdded += toNum(b.linesAdded)
    row.linesRemoved += toNum(b.linesRemoved)
    row.sessions += toNum(b.sessions)
    row.tokens += toNum(b.tokens)
  }
  return out
}

/** formatBucketLabel renders a bucket-start key for the hover card at the
 *  given granularity: "Fri 24 Jul", "Wk of 21 Jul", or "Jul 2026". */
export function formatBucketLabel(date: string, granularity: InsightsGranularity): string {
  if (granularity === 'day') return formatBucketDate(date)
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(date)
  if (!m) return date
  const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]))
  if (Number.isNaN(d.getTime())) return date
  if (granularity === 'month') {
    return d.toLocaleDateString(undefined, { month: 'short', year: 'numeric' })
  }
  return `Wk of ${d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' })}`
}

/** formatDuration turns a duration in milliseconds into the compact
 *  display the rollup KPI strip uses ("71h 04m"). Hours dominate the
 *  format because the dashboard window is always days-long; sub-minute
 *  totals collapse to "0m" rather than seconds noise. */
export function formatDuration(ms: number | bigint): string {
  const total = typeof ms === 'bigint' ? Number(ms) : ms
  if (!Number.isFinite(total) || total <= 0) return '0m'
  const totalMin = Math.floor(total / 60_000)
  if (totalMin < 60) return `${totalMin}m`
  const hr = Math.floor(totalMin / 60)
  const minPad = String(totalMin % 60).padStart(2, '0')
  return `${hr}h ${minPad}m`
}

/** formatCost formats a USD total with a partial-data caveat suffix when
 *  some completed tasks didn't carry a cost number. */
export function formatCost(cost: number, missing: number): string {
  const usd = `$${cost.toFixed(2)}`
  if (missing > 0) {
    return `${usd} (${missing} part)`
  }
  return usd
}

/** formatPercent renders a 0..1 ratio as a whole-number percentage. */
export function formatPercent(rate: number): string {
  if (!Number.isFinite(rate) || rate <= 0) return '0%'
  return `${Math.round(rate * 100)}%`
}

/** formatInt renders an integer count with thousands separators. Accepts
 *  the number | bigint the generated proto fields surface. */
export function formatInt(value: number | bigint): string {
  const n = typeof value === 'bigint' ? Number(value) : value
  if (!Number.isFinite(n)) return '0'
  return Math.round(n).toLocaleString()
}

/** formatSignedLines renders a net-line delta with an explicit sign, using a
 *  real minus glyph (U+2212) so "−97" lines up under "+412". Zero renders as
 *  a bare "0". */
export function formatSignedLines(value: number | bigint): string {
  const n = typeof value === 'bigint' ? Number(value) : value
  if (!Number.isFinite(n) || n === 0) return '0'
  if (n > 0) return `+${Math.round(n).toLocaleString()}`
  return `−${Math.round(Math.abs(n)).toLocaleString()}`
}

/** formatLinesPair renders the added/removed churn pair the "shipped" line
 *  uses ("+412 / −97"). */
export function formatLinesPair(added: number | bigint, removed: number | bigint): string {
  const a = typeof added === 'bigint' ? Number(added) : added
  const r = typeof removed === 'bigint' ? Number(removed) : removed
  return `+${Math.round(a).toLocaleString()} / −${Math.round(r).toLocaleString()}`
}

/** mergeRate returns the merged-tasks ratio in [0, 1]. Returns 0 when no
 *  tasks are in scope so the KPI shows "0%" instead of NaN. */
export function mergeRate(merged: number | bigint, total: number | bigint): number {
  const m = typeof merged === 'bigint' ? Number(merged) : merged
  const t = typeof total === 'bigint' ? Number(total) : total
  if (t <= 0) return 0
  return m / t
}

/** codeCoverageNote builds the honest "based on N of M tasks" caption for
 *  the code KPIs, given the missing-code counter and the task total. Returns
 *  null when every task carried code data (or there are no tasks) so the
 *  caller can omit the caption entirely. */
export function codeCoverageNote(
  missingCode: number | bigint,
  tasksTotal: number | bigint
): string | null {
  const missing = typeof missingCode === 'bigint' ? Number(missingCode) : missingCode
  const total = typeof tasksTotal === 'bigint' ? Number(tasksTotal) : tasksTotal
  if (total <= 0 || missing <= 0) return null
  const covered = Math.max(0, total - missing)
  return `Code stats based on ${covered} of ${total} tasks`
}

/** ProjectChurn is the per-project shipped-code slice the mission-control
 *  card "shipped" line reads. Derived from a fleet rollup's top-projects rows
 *  so the home window needs only the single global insights fetch — no
 *  per-card recompute. */
export interface ProjectChurn {
  linesAdded: number
  linesRemoved: number
  netLines: number
  commits: number
  merges: number
}

/** churnByProjectId indexes a fleet rollup's top-projects rows by project id,
 *  keeping only projects that actually shipped code in the window (added,
 *  removed, or merges). Projects with no code signal are omitted entirely so
 *  the caller can degrade gracefully (no `+0 / −0` noise) rather than render a
 *  zeroed line. Returns an empty map for a null/absent rollup. */
export function churnByProjectId(
  insights: { topProjects: ReadonlyArray<GlobalInsights['topProjects'][number]> } | null
): Map<string, ProjectChurn> {
  const map = new Map<string, ProjectChurn>()
  if (!insights) return map
  for (const p of insights.topProjects) {
    const added = Number(p.linesAdded)
    const removed = Number(p.linesRemoved)
    const merges = Number(p.merges)
    if (added <= 0 && removed <= 0 && merges <= 0) continue
    map.set(p.projectId, {
      linesAdded: added,
      linesRemoved: removed,
      netLines: Number(p.netLines),
      commits: Number(p.commits),
      merges
    })
  }
  return map
}

/** formatShippedLine renders the compact per-card "shipped" summary
 *  ("+412 / −97 · 3 merges"). The merge clause is dropped when no task merged
 *  in the window so a churn-only project still reads cleanly. */
export function formatShippedLine(churn: ProjectChurn): string {
  const pair = formatLinesPair(churn.linesAdded, churn.linesRemoved)
  if (churn.merges > 0) {
    return `${pair} · ${churn.merges} merge${churn.merges === 1 ? '' : 's'}`
  }
  return pair
}

/** ChurnCell is the per-day sizing the code-churn-by-day chart reads —
 *  parallel to DayCell but stacking added (up) over removed so the bar height
 *  reflects total churn for the day. */
export interface ChurnCell {
  date: string
  addedHeight: number
  removedHeight: number
  added: number
  removed: number
}

/** churnBarHeights converts the lines-added/removed series into stacked
 *  pixel heights, scaled to the busiest day's total churn. Mirrors
 *  dayBarHeights so the churn chart can reuse the tasks-by-day layout. */
export function churnBarHeights(
  buckets: ReadonlyArray<{ date: string; linesAdded: number | bigint; linesRemoved: number | bigint }>,
  maxHeightPx: number
): ChurnCell[] {
  if (buckets.length === 0) return []
  const rows = buckets.map((b) => ({
    date: b.date,
    added: typeof b.linesAdded === 'bigint' ? Number(b.linesAdded) : b.linesAdded,
    removed: typeof b.linesRemoved === 'bigint' ? Number(b.linesRemoved) : b.linesRemoved
  }))
  const peak = rows.reduce((m, r) => Math.max(m, r.added + r.removed), 0)
  if (peak <= 0) {
    return rows.map((r) => ({ date: r.date, addedHeight: 0, removedHeight: 0, added: 0, removed: 0 }))
  }
  return rows.map((r) => ({
    date: r.date,
    addedHeight: Math.round((r.added / peak) * maxHeightPx),
    removedHeight: Math.round((r.removed / peak) * maxHeightPx),
    added: r.added,
    removed: r.removed
  }))
}

/** hasCodeData reports whether a rollup carries any shipped-code signal, so
 *  the UI can hide the code section (rather than render a row of zeros) for
 *  windows made entirely of pre-v8.0 tasks. */
export function hasCodeData(
  insights: { totalCommits: number | bigint; totalLinesAdded: number | bigint; totalLinesRemoved: number | bigint; tasksMerged: number | bigint }
): boolean {
  const n = (v: number | bigint) => (typeof v === 'bigint' ? Number(v) : v)
  return (
    n(insights.totalCommits) > 0 ||
    n(insights.totalLinesAdded) > 0 ||
    n(insights.totalLinesRemoved) > 0 ||
    n(insights.tasksMerged) > 0
  )
}

/** successRate computes the rollup-level success ratio as a number in
 *  [0, 1]. Returns 0 when no tasks are in scope (so the KPI shows "0%"
 *  instead of NaN). */
export function successRate(insights: Pick<GlobalInsights, 'tasksTotal' | 'tasksSucceeded'>): number {
  const total = Number(insights.tasksTotal)
  if (total <= 0) return 0
  return Number(insights.tasksSucceeded) / total
}

/** dayBarHeights converts the tasks_by_day series into a list of
 *  pixel-relative cell heights so the SVG bars can be laid out without
 *  a chart library. The returned list keeps the original ordering. */
export interface DayCell {
  date: string
  succeededHeight: number
  failedHeight: number
  total: number
}

export function dayBarHeights(
  buckets: ReadonlyArray<{ date: string; succeeded: number; failed: number; count: number }>,
  maxHeightPx: number
): DayCell[] {
  if (buckets.length === 0) return []
  const peak = buckets.reduce((m, b) => Math.max(m, b.count), 0)
  if (peak <= 0) {
    return buckets.map((b) => ({ date: b.date, succeededHeight: 0, failedHeight: 0, total: 0 }))
  }
  return buckets.map((b) => {
    const succeededHeight = (b.succeeded / peak) * maxHeightPx
    const failedHeight = (b.failed / peak) * maxHeightPx
    return {
      date: b.date,
      succeededHeight: Math.round(succeededHeight),
      failedHeight: Math.round(failedHeight),
      total: b.count
    }
  })
}

/** ChartSummary is the always-visible headline for a bar chart (v9.2). The
 *  charts previously carried no numbers at all — only a native `title` you
 *  had to discover by hovering — so a glance told you the *shape* of the
 *  window but never its magnitude. Peak + total fix that without adding an
 *  axis. Code fields are zero for windows made of pre-v8.0 tasks. */
export interface ChartSummary {
  peak: number
  total: number
  succeeded: number
  failed: number
  linesAdded: number
  linesRemoved: number
  days: number
  /** Days with at least one completed task — the denominator for "N of M
   *  days active", which is more honest than dividing by the raw window. */
  activeDays: number
  /** v11 — sessions in the window, the busiest bucket's session count, and
   *  the tokens those sessions used. The sessions chart reads these. */
  sessions: number
  sessionsPeak: number
  tokens: number
}

export function dayChartSummary(
  buckets: ReadonlyArray<{
    date: string
    count: number | bigint
    succeeded: number | bigint
    failed: number | bigint
    linesAdded?: number | bigint
    linesRemoved?: number | bigint
    sessions?: number | bigint
    tokens?: number | bigint
  }>
): ChartSummary {
  const n = (v: number | bigint | undefined) =>
    v === undefined ? 0 : typeof v === 'bigint' ? Number(v) : v
  const summary: ChartSummary = {
    peak: 0,
    total: 0,
    succeeded: 0,
    failed: 0,
    linesAdded: 0,
    linesRemoved: 0,
    days: buckets.length,
    activeDays: 0,
    sessions: 0,
    sessionsPeak: 0,
    tokens: 0
  }
  for (const b of buckets) {
    const count = n(b.count)
    summary.total += count
    summary.succeeded += n(b.succeeded)
    summary.failed += n(b.failed)
    summary.linesAdded += n(b.linesAdded)
    summary.linesRemoved += n(b.linesRemoved)
    const sessions = n(b.sessions)
    summary.sessions += sessions
    summary.tokens += n(b.tokens)
    if (sessions > summary.sessionsPeak) summary.sessionsPeak = sessions
    if (count > summary.peak) summary.peak = count
    if (count > 0 || sessions > 0) summary.activeDays++
  }
  return summary
}

/** formatBucketDate renders a `YYYY-MM-DD` bucket key as "Fri 24 Jul" for
 *  the hover card. The key is parsed as a *local* calendar date — passing it
 *  to `new Date(string)` would parse it as UTC midnight and shift the
 *  weekday backwards for anyone west of Greenwich. Unparseable keys are
 *  returned verbatim rather than rendering "Invalid Date". */
export function formatBucketDate(date: string): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(date)
  if (!m) return date
  const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]))
  if (Number.isNaN(d.getTime())) return date
  const weekday = d.toLocaleDateString(undefined, { weekday: 'short' })
  const day = d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' })
  return `${weekday} ${day}`
}

/** TooltipAnchor positions a hover card over a bar without letting it spill
 *  outside the card. Bars near either edge flip their alignment instead of
 *  centring, which would clip the card against the panel border. */
export interface TooltipAnchor {
  leftPercent: number
  transform: string
}

export function tooltipAnchor(index: number, count: number): TooltipAnchor {
  if (count <= 0) return { leftPercent: 0, transform: 'translateX(0)' }
  // Centre of the index-th slot, as a percentage of the track width.
  const leftPercent = ((index + 0.5) / count) * 100
  if (leftPercent < 20) return { leftPercent, transform: 'translateX(0)' }
  if (leftPercent > 80) return { leftPercent, transform: 'translateX(-100%)' }
  return { leftPercent, transform: 'translateX(-50%)' }
}

/** agentSegmentWidths spreads agent counts proportionally across the bar
 *  width. Zero-count agents are filtered out. The widths are rounded to
 *  one decimal — the residual rounding error is absorbed into the last
 *  segment so the bar always sums to 100%. */
export interface AgentSegment {
  agent: string
  count: number
  widthPercent: number
}

export function agentSegmentWidths(
  agents: ReadonlyArray<{ agent: string; count: number }>
): AgentSegment[] {
  const filtered = agents.filter((a) => a.count > 0)
  const total = filtered.reduce((sum, a) => sum + a.count, 0)
  if (total <= 0) return []
  let runningPct = 0
  const out: AgentSegment[] = []
  for (let i = 0; i < filtered.length; i++) {
    const a = filtered[i]
    const isLast = i === filtered.length - 1
    const raw = (a.count / total) * 100
    const widthPercent = isLast ? Math.max(0, 100 - runningPct) : Math.round(raw * 10) / 10
    runningPct += widthPercent
    out.push({ agent: a.agent, count: a.count, widthPercent })
  }
  return out
}

/** PartialDataState summarises the three render modes the rollup card
 *  cycles through. Used by snapshot-style tests + the empty/loading
 *  branches in the React component. */
export type RollupRenderState = 'empty' | 'partial' | 'full' | 'loading'

export function classifyRollup(
  insights: GlobalInsights | null,
  loading: boolean
): RollupRenderState {
  if (loading && !insights) return 'loading'
  // v11: a window is empty only when nothing ran at all. Chats and sessions
  // that completed no task still count as activity.
  if (!insights || (insights.tasksTotal === 0 && Number(insights.sessionsTotal ?? 0) === 0)) {
    return 'empty'
  }
  if (insights.tasksMissingCost > 0 || insights.topProjects.length === 0) return 'partial'
  return 'full'
}

// --- Sessions and tokens (v11) -------------------------------------------
// The headline of every insights surface is how much the agents ran
// (sessions), what that produced (lines changed) and what it used (tokens).
// Tasks done is a planning figure and moved to the second row.

/** formatTokens renders a token count compactly: 950, 12.3K, 4.6M, 1.2B. */
export function formatTokens(value: number | bigint): string {
  const n = typeof value === 'bigint' ? Number(value) : value
  if (!Number.isFinite(n) || n <= 0) return '0'
  const units: Array<[number, string]> = [
    [1e9, 'B'],
    [1e6, 'M'],
    [1e3, 'K']
  ]
  for (const [size, suffix] of units) {
    if (n >= size) {
      const scaled = n / size
      return `${scaled >= 100 ? Math.round(scaled) : scaled.toFixed(1)}${suffix}`
    }
  }
  return String(Math.round(n))
}

export interface TokenFields {
  tokensInput: number | bigint
  tokensOutput: number | bigint
  tokensCacheRead: number | bigint
  tokensCacheWrite: number | bigint
}

/** tokensTotal is every token processed: input, output and both cache sides. */
export function tokensTotal(t: TokenFields): number {
  return (
    toNum(t.tokensInput) + toNum(t.tokensOutput) + toNum(t.tokensCacheRead) + toNum(t.tokensCacheWrite)
  )
}

/** formatTokenBreakdown is the line under the tokens figure. Cache reads are
 *  shown apart because they dominate the total and are billed far cheaper. */
export function formatTokenBreakdown(t: TokenFields): string {
  const fresh = toNum(t.tokensInput) + toNum(t.tokensCacheWrite)
  return `${formatTokens(fresh)} in · ${formatTokens(t.tokensOutput)} out · ${formatTokens(t.tokensCacheRead)} cached`
}

/** tokenCoverageNote says how many sessions the token total is built from,
 *  or null when every session had token data (or none ran). Only sessions
 *  with a transcript that records usage are counted. */
export function tokenCoverageNote(
  withTokens: number | bigint,
  sessionsTotal: number | bigint
): string | null {
  const have = toNum(withTokens)
  const total = toNum(sessionsTotal)
  if (total <= 0 || have >= total) return null
  return `Tokens from ${have} of ${total} sessions`
}

/** linesChanged is total churn: lines added plus lines removed. */
export function linesChanged(added: number | bigint, removed: number | bigint): number {
  return toNum(added) + toNum(removed)
}

/** formatSessionSplit renders "12 interactive · 30 automated". */
export function formatSessionSplit(total: number | bigint, interactive: number | bigint): string {
  const i = toNum(interactive)
  const automated = Math.max(0, toNum(total) - i)
  return `${formatInt(i)} interactive · ${formatInt(automated)} automated`
}

export interface SessionCell {
  date: string
  height: number
  sessions: number
}

/** sessionBarHeights sizes the sessions-per-bucket bars against the busiest
 *  bucket. A bucket with at least one session is never rounded down to an
 *  invisible bar. */
export function sessionBarHeights(
  buckets: ReadonlyArray<{ date: string; sessions?: number | bigint }>,
  maxHeightPx: number
): SessionCell[] {
  const rows = buckets.map((b) => ({ date: b.date, sessions: toNum(b.sessions) }))
  const peak = rows.reduce((m, r) => Math.max(m, r.sessions), 0)
  return rows.map((r) => ({
    date: r.date,
    sessions: r.sessions,
    height:
      peak <= 0 || r.sessions <= 0 ? 0 : Math.max(2, Math.round((r.sessions / peak) * maxHeightPx))
  }))
}

/** agentsBySessions maps agent rows to the shape agentSegmentWidths takes,
 *  sized by sessions run instead of tasks completed. */
export function agentsBySessions(
  agents: ReadonlyArray<{ agent: string; sessions?: number | bigint }>
): Array<{ agent: string; count: number }> {
  return agents.map((a) => ({ agent: a.agent, count: toNum(a.sessions) }))
}

/** agentTokens is every token an agent's sessions processed. */
export function agentTokens(a: {
  totalTokensIn?: number | bigint
  totalTokensOut?: number | bigint
  tokensCacheRead?: number | bigint
  tokensCacheWrite?: number | bigint
}): number {
  return (
    toNum(a.totalTokensIn) + toNum(a.totalTokensOut) + toNum(a.tokensCacheRead) + toNum(a.tokensCacheWrite)
  )
}
