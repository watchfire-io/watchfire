// The numbers across all projects: sessions, lines, tokens, time and the
// calendar grid on Home; with bars, commits, projects and agents on Insights.

import { useMemo, useState, type ReactNode } from 'react'
import { AlertTriangle, ArrowRight } from 'lucide-react'
import { ExportPill } from '../../components/ExportPill'
import { useAppStore } from '../../stores/app-store'
import {
  agentSegmentWidths,
  aggregateDayBuckets,
  churnBarHeights,
  classifyRollup,
  codeCoverageNote,
  agentsBySessions,
  agentTokens,
  formatSessionSplit,
  formatTokenBreakdown,
  formatTokens,
  linesChanged,
  sessionBarHeights,
  tokenCoverageNote,
  tokensTotal,
  dayChartSummary,
  formatBucketLabel,
  formatDuration,
  formatInt,
  formatLinesPair,
  formatPercent,
  formatSignedLines,
  hasCodeData,
  INSIGHTS_GRANULARITIES,
  INSIGHTS_WINDOWS,
  mergeRate,
  readSavedCompare,
  readSavedGranularity,
  saveCompare,
  saveGranularity,
  successRate,
  tooltipAnchor,
  type InsightsGranularity,
  type InsightsWindow
} from '../../lib/insights-rollup'
import { cn } from '../../lib/utils'
import { SessionsHeatmap } from '../../components/insights/SessionsHeatmap'
import type { GlobalInsights } from '../../generated/watchfire_pb'

const BAR_HEIGHT_PX = 64
const MAX_DAY_CELLS = 30

const AGENT_PALETTE = [
  '#f97316', // orange — primary accent
  '#3b82f6',
  '#22c55e',
  '#a855f7',
  '#06b6d4',
  '#ec4899',
  '#eab308'
]

function agentColor(idx: number): string {
  return AGENT_PALETTE[idx % AGENT_PALETTE.length]
}

const WINDOW_LABEL: Record<InsightsWindow, string> = {
  '7d': '7d',
  '30d': '30d',
  '90d': '90d',
  all: 'All'
}

interface InsightsRollupCardProps {
  insights: GlobalInsights | null
  loading: boolean
  error: Error | null
  window: InsightsWindow
  onWindowChange: (next: InsightsWindow) => void
  /** Everything, as on the Insights page. */
  full?: boolean
}

export function InsightsRollupCard({
  insights,
  loading,
  error,
  window,
  onWindowChange,
  full = false
}: InsightsRollupCardProps) {
  const setView = useAppStore((s) => s.setView)
  const state = classifyRollup(insights, loading)

  // Chart controls (v10 Torch): bucket granularity + tasks-vs-lines compare.
  // Persisted like the window preset so the dashboard reopens as configured.
  const [granularity, setGranularity] = useState<InsightsGranularity>(readSavedGranularity)
  const [compareLines, setCompareLines] = useState<boolean>(readSavedCompare)
  const updateGranularity = (g: InsightsGranularity) => {
    setGranularity(g)
    saveGranularity(g)
  }
  const updateCompare = (on: boolean) => {
    setCompareLines(on)
    saveCompare(on)
  }

  return (
    <section aria-label={full ? 'Insights' : 'Activity'}>
      <header className="flex flex-wrap items-center gap-x-4 gap-y-2 mb-2">
        {full ? (
          <h2 className="font-heading text-2xl font-semibold leading-tight">Insights</h2>
        ) : (
          <h3 className="text-sm font-semibold">Activity</h3>
        )}
        <div className="flex-1" />
        <div className="flex items-center gap-1.5 shrink-0">
          {full && (
            <>
              <CompareToggle on={compareLines} onChange={updateCompare} />
              <GranularitySelector value={granularity} onChange={updateGranularity} />
            </>
          )}
          <WindowSelector value={window} onChange={onWindowChange} />
          {full ? (
            <ExportPill scope={{ kind: 'global' }} label="Export" />
          ) : (
            <button
              type="button"
              onClick={() => setView('insights')}
              className="inline-flex items-center gap-1 pl-2 text-xs text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]"
            >
              All insights <ArrowRight size={12} aria-hidden="true" />
            </button>
          )}
        </div>
      </header>
      <div className="rounded-[var(--wf-radius-lg)] border border-[var(--wf-border)] bg-[var(--wf-bg-secondary)] p-4">
        {error ? (
          <p className="text-xs text-[var(--wf-warning)]">
            Couldn&apos;t load insights: {error.message}
          </p>
        ) : state === 'loading' ? (
          <RollupSkeleton />
        ) : state === 'empty' ? (
          <EmptyState />
        ) : (
          <RollupBody
            insights={insights as GlobalInsights}
            granularity={granularity}
            compareLines={compareLines}
            full={full}
          />
        )}
      </div>
    </section>
  )
}

const GRANULARITY_LABEL: Record<InsightsGranularity, string> = {
  day: 'D',
  week: 'W',
  month: 'M'
}

const GRANULARITY_TITLE: Record<InsightsGranularity, string> = {
  day: 'Aggregate per day',
  week: 'Aggregate per week',
  month: 'Aggregate per month'
}

function GranularitySelector({
  value,
  onChange
}: {
  value: InsightsGranularity
  onChange: (next: InsightsGranularity) => void
}) {
  return (
    <div
      role="group"
      aria-label="Chart granularity"
      className="inline-flex items-center gap-0.5 p-0.5 rounded-[var(--wf-radius-md)] border border-[var(--wf-border)] bg-[var(--wf-bg-elevated)] shrink-0"
    >
      {INSIGHTS_GRANULARITIES.map((g) => {
        const active = g === value
        return (
          <button
            key={g}
            type="button"
            title={GRANULARITY_TITLE[g]}
            aria-pressed={active}
            onClick={() => onChange(g)}
            className={cn(
              'px-2 py-0.5 text-[11px] rounded-[var(--wf-radius-sm)] transition-colors',
              active
                ? 'bg-[var(--wf-bg-secondary)] text-[var(--wf-text-primary)] font-medium'
                : 'text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]'
            )}
          >
            {GRANULARITY_LABEL[g]}
          </button>
        )
      })}
    </div>
  )
}

function CompareToggle({ on, onChange }: { on: boolean; onChange: (next: boolean) => void }) {
  return (
    <button
      type="button"
      aria-pressed={on}
      title="Pair the sessions chart with an aligned lines-of-code chart"
      onClick={() => onChange(!on)}
      className={cn(
        'px-2 py-0.5 text-[11px] rounded-[var(--wf-radius-md)] border transition-colors shrink-0',
        on
          ? 'border-fire-500/40 bg-fire-500/15 text-fire-500 font-medium'
          : 'border-[var(--wf-border)] bg-[var(--wf-bg-elevated)] text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]'
      )}
    >
      vs lines
    </button>
  )
}

interface WindowSelectorProps {
  value: InsightsWindow
  onChange: (next: InsightsWindow) => void
}

function WindowSelector({ value, onChange }: WindowSelectorProps) {
  return (
    <div
      role="group"
      aria-label="Insights window"
      className="inline-flex items-center gap-0.5 p-0.5 rounded-[var(--wf-radius-md)] border border-[var(--wf-border)] bg-[var(--wf-bg-elevated)] shrink-0"
    >
      {INSIGHTS_WINDOWS.map((w) => {
        const active = w === value
        return (
          <button
            key={w}
            type="button"
            aria-pressed={active}
            onClick={() => onChange(w)}
            className={cn(
              'px-2 py-0.5 text-[11px] rounded-[var(--wf-radius-sm)] transition-colors',
              active
                ? 'bg-[var(--wf-bg-secondary)] text-[var(--wf-text-primary)] font-medium'
                : 'text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]'
            )}
          >
            {WINDOW_LABEL[w]}
          </button>
        )
      })}
    </div>
  )
}

function EmptyState() {
  return (
    <div className="py-3 text-xs text-[var(--wf-text-muted)] text-center">
      Nothing ran in this window — start a session to populate insights.
    </div>
  )
}

function RollupSkeleton() {
  return (
    <div className="space-y-3 animate-pulse" aria-busy="true">
      <div className="grid grid-cols-4 gap-3">
        {Array.from({ length: 4 }).map((_, i) => (
          <div key={i} className="h-12 rounded bg-[var(--wf-bg-elevated)]" />
        ))}
      </div>
      <div className="h-16 rounded bg-[var(--wf-bg-elevated)]" />
      <div className="h-6 rounded bg-[var(--wf-bg-elevated)]" />
    </div>
  )
}

interface RollupBodyProps {
  insights: GlobalInsights
  granularity: InsightsGranularity
  compareLines: boolean
  full: boolean
}

function RollupBody({ insights, granularity, compareLines, full }: RollupBodyProps) {
  const selectProject = useAppStore((s) => s.selectProject)

  const durationLabel = useMemo(() => formatDuration(insights.sessionsDurationMs), [insights])
  const tokens = useMemo(() => tokensTotal(insights), [insights])
  const tokenNote = useMemo(
    () => tokenCoverageNote(insights.sessionsWithTokens, insights.sessionsTotal),
    [insights]
  )
  const changed = useMemo(
    () => linesChanged(insights.totalLinesAdded, insights.totalLinesRemoved),
    [insights]
  )
  const hasTokens = insights.sessionsWithTokens > 0

  return (
    <div className="space-y-3">
      <div className="grid grid-cols-2 sm:grid-cols-4 gap-2">
        <KpiCell
          label="Sessions run"
          value={formatInt(insights.sessionsTotal)}
          sub={formatSessionSplit(insights.sessionsTotal, insights.sessionsInteractive)}
        />
        <KpiCell
          label="Lines changed"
          value={formatInt(changed)}
          sub={formatLinesPair(insights.totalLinesAdded, insights.totalLinesRemoved)}
        />
        <KpiCell
          label="Tokens spent"
          value={hasTokens ? formatTokens(tokens) : '—'}
          sub={hasTokens ? formatTokenBreakdown(insights) : 'No token data yet'}
          warn={hasTokens && tokenNote !== null}
          warnHint={tokenNote ?? undefined}
        />
        <KpiCell label="Agent time" value={durationLabel} />
      </div>

      {/* Always shown, whatever the saved chart controls say. */}
      <div className="rounded-[var(--wf-radius-sm)] bg-[var(--wf-bg-elevated)] p-2">
        <div className="text-[10px] uppercase tracking-wide text-[var(--wf-text-muted)] mb-1.5">
          Sessions per day
        </div>
        <SessionsHeatmap buckets={insights.tasksByDay} windowStart={insights.windowStart} />
      </div>

      {full && (
        <>
          {/* The grid already is the plain per-day view. Weeks, months and the
              "vs lines" compare add bars, which share an axis. */}
          {(granularity !== 'day' || compareLines) && (
            <DayStackedBar
              buckets={insights.tasksByDay}
              granularity={granularity}
              compareLines={compareLines}
            />
          )}

          <ShippedKpis insights={insights} />

          <ProjectsTable projects={insights.topProjects} onPick={selectProject} />

          <AgentStackedBar agents={insights.agentBreakdown} />
        </>
      )}
    </div>
  )
}

// ShippedKpis — the second row: commit volume, net-line delta and tasks done,
// with an honest coverage caption. Hidden entirely when no task in the window
// carried code metrics (a fleet of pre-v8.0 tasks).
function ShippedKpis({ insights }: { insights: GlobalInsights }) {
  const coverage = useMemo(
    () => codeCoverageNote(insights.metricsMissingCode, insights.tasksTotal),
    [insights]
  )
  const mergePct = useMemo(
    () => formatPercent(mergeRate(insights.tasksMerged, insights.tasksTotal)),
    [insights]
  )

  if (!hasCodeData(insights)) return null

  return (
    <div aria-label="Shipped code" className="space-y-1">
      <div className="grid grid-cols-3 gap-2">
        <KpiCell label="Commits" value={formatInt(insights.totalCommits)} />
        <KpiCell
          label="Net lines"
          value={formatSignedLines(insights.netLines)}
          sub={formatLinesPair(insights.totalLinesAdded, insights.totalLinesRemoved)}
        />
        <KpiCell
          label="Tasks done"
          value={formatInt(insights.tasksTotal)}
          sub={`${formatPercent(successRate(insights))} succeeded · ${mergePct} merged`}
        />
      </div>
      {coverage && (
        <p className="text-[10px] text-[var(--wf-text-muted)] flex items-center gap-1">
          <AlertTriangle size={10} className="text-[var(--wf-warning)]" />
          {coverage}
        </p>
      )}
    </div>
  )
}

interface KpiCellProps {
  label: string
  value: string
  warn?: boolean
  warnHint?: string
  sub?: string
}

function KpiCell({ label, value, warn, warnHint, sub }: KpiCellProps) {
  return (
    <div className="rounded-[var(--wf-radius-sm)] bg-[var(--wf-bg-elevated)] px-3 py-2">
      <div className="text-[10px] uppercase tracking-wide text-[var(--wf-text-muted)]">
        {label}
      </div>
      <div className="text-sm font-semibold text-[var(--wf-text-primary)] tabular-nums flex items-center gap-1">
        <span>{value}</span>
        {warn && (
          <span title={warnHint} aria-label={warnHint} className="text-[var(--wf-warning)]">
            <AlertTriangle size={11} />
          </span>
        )}
      </div>
      {sub && (
        <div className="text-[9px] tabular-nums text-[var(--wf-text-muted)] mt-0.5 truncate">
          {sub}
        </div>
      )}
    </div>
  )
}

interface DayStackedBarProps {
  buckets: GlobalInsights['tasksByDay']
  granularity: InsightsGranularity
  compareLines: boolean
}

const CHURN_BAR_HEIGHT_PX = 36

const GRANULARITY_NOUN: Record<InsightsGranularity, string> = {
  day: 'day',
  week: 'week',
  month: 'month'
}

function DayStackedBar({ buckets, granularity, compareLines }: DayStackedBarProps) {
  // Re-bucket the daemon's per-day series to the selected granularity, then
  // (day view only) trim to the last MAX_DAY_CELLS so a 90d window doesn't
  // crush the chart into invisible slivers.
  const aggregated = useMemo(
    () => aggregateDayBuckets(buckets, granularity),
    [buckets, granularity]
  )
  const slice =
    granularity === 'day' && aggregated.length > MAX_DAY_CELLS
      ? aggregated.slice(-MAX_DAY_CELLS)
      : aggregated
  const cells = useMemo(() => sessionBarHeights(slice, BAR_HEIGHT_PX), [slice])
  const summary = useMemo(() => dayChartSummary(slice), [slice])
  const churnCells = useMemo(
    () => (compareLines ? churnBarHeights(slice, CHURN_BAR_HEIGHT_PX) : []),
    [slice, compareLines]
  )
  const [hovered, setHovered] = useState<number | null>(null)

  const noun = GRANULARITY_NOUN[granularity]

  if (cells.length === 0) {
    return (
      <div
        className="h-16 rounded-[var(--wf-radius-sm)] bg-[var(--wf-bg-elevated)] flex items-center justify-center"
        aria-label={`Sessions per ${noun}`}
      >
        <span className="text-[10px] text-[var(--wf-text-muted)]">No activity</span>
      </div>
    )
  }

  const truncated = aggregated.length > slice.length
  const hasChurn = summary.linesAdded > 0 || summary.linesRemoved > 0
  const showChurnRow = compareLines && hasChurn
  const bucket = hovered === null ? null : slice[hovered]
  const anchor = hovered === null ? null : tooltipAnchor(hovered, cells.length)

  return (
    <div
      className="rounded-[var(--wf-radius-sm)] bg-[var(--wf-bg-elevated)] p-2"
      role="img"
      aria-label={
        `Sessions per ${noun} over ${summary.days} ${noun}s: ${summary.sessions} sessions, ` +
        `peak ${summary.sessionsPeak} in a ${noun}, ${summary.total} tasks done`
      }
    >
      <ChartHeader
        label={truncated ? `Sessions per ${noun} · last ${slice.length}d` : `Sessions per ${noun}`}
        stats={
          <>
            <span title={`Busiest single ${noun} in the window`}>
              peak {formatInt(summary.sessionsPeak)}
            </span>
            <Dot />
            <span title={`${summary.activeDays} of ${summary.days} ${noun}s had activity`}>
              {formatInt(summary.sessions)} total
            </span>
            {hasChurn && (
              <>
                <Dot />
                <span title="Lines added / removed across the window">
                  {formatLinesPair(summary.linesAdded, summary.linesRemoved)}
                </span>
              </>
            )}
          </>
        }
      />

      <div className="relative" onMouseLeave={() => setHovered(null)}>
        <div className="flex items-stretch gap-0.5" style={{ height: `${BAR_HEIGHT_PX}px` }}>
          {cells.map((c, i) => (
            <div
              key={c.date}
              onMouseEnter={() => setHovered(i)}
              // Full-column hit area — a 2px-tall bar on a quiet day would
              // otherwise be almost impossible to hover.
              className={cn(
                'flex-1 flex flex-col-reverse min-w-[2px] h-full rounded-[1px] transition-opacity',
                hovered !== null && hovered !== i && 'opacity-40',
                hovered === i && 'bg-[var(--wf-bg-secondary)]'
              )}
            >
              <div
                style={{ height: `${c.height}px`, backgroundColor: 'var(--wf-fire, #f97316)' }}
              />
            </div>
          ))}
        </div>

        {/* Aligned lines-of-code row ("vs lines"): same buckets, same column
            order and shared hover, so sessions and churn compare per-column. */}
        {showChurnRow && (
          <>
            <div className="mt-1.5 mb-0.5 text-[9px] uppercase tracking-wide text-[var(--wf-text-muted)]">
              Lines changed
            </div>
            <div
              className="flex items-stretch gap-0.5"
              style={{ height: `${CHURN_BAR_HEIGHT_PX}px` }}
              aria-label={`Lines changed per ${noun}`}
            >
              {churnCells.map((c, i) => (
                <div
                  key={c.date}
                  onMouseEnter={() => setHovered(i)}
                  className={cn(
                    'flex-1 flex flex-col-reverse min-w-[2px] h-full rounded-[1px] transition-opacity',
                    hovered !== null && hovered !== i && 'opacity-40',
                    hovered === i && 'bg-[var(--wf-bg-secondary)]'
                  )}
                >
                  <div style={{ height: `${c.addedHeight}px`, backgroundColor: '#3b82f6' }} />
                  <div style={{ height: `${c.removedHeight}px`, backgroundColor: '#94a3b8' }} />
                </div>
              ))}
            </div>
            <div className="mt-1 flex items-center gap-3 text-[9px] text-[var(--wf-text-muted)]">
              <span className="inline-flex items-center gap-1">
                <span className="inline-block w-1.5 h-1.5 rounded-full" style={{ backgroundColor: '#3b82f6' }} />
                added
              </span>
              <span className="inline-flex items-center gap-1">
                <span className="inline-block w-1.5 h-1.5 rounded-full" style={{ backgroundColor: '#94a3b8' }} />
                removed
              </span>
            </div>
          </>
        )}

        {bucket && anchor && (
          <ChartTooltip anchor={anchor} title={formatBucketLabel(bucket.date, granularity)}>
            <TooltipRow
              label={`${formatInt(bucket.sessions)} session${bucket.sessions === 1 ? '' : 's'}`}
              detail={bucket.tokens > 0 ? `${formatTokens(bucket.tokens)} tokens` : undefined}
            />
            {(bucket.linesAdded > 0 || bucket.linesRemoved > 0) && (
              <TooltipRow
                label={`${formatLinesPair(bucket.linesAdded, bucket.linesRemoved)} lines`}
              />
            )}
            {bucket.count > 0 && (
              <TooltipRow
                label={`${formatInt(bucket.count)} task${bucket.count === 1 ? '' : 's'} done`}
                detail={bucket.failed > 0 ? `${formatInt(bucket.failed)} failed` : undefined}
              />
            )}
          </ChartTooltip>
        )}
      </div>
    </div>
  )
}

// --- Shared chart chrome (v9.2) -----------------------------------------
// Before v9.2 both charts were number-free and leaned on the native `title`
// attribute, which has a ~1s delay, can't be styled, and shows one flat
// string. These give every chart an always-visible headline plus an instant,
// styled hover card.

function ChartHeader({ label, stats }: { label: string; stats: ReactNode }) {
  return (
    <div className="flex items-baseline justify-between gap-2 mb-1.5">
      <span className="text-[10px] uppercase tracking-wide text-[var(--wf-text-muted)] shrink-0">
        {label}
      </span>
      <span className="flex items-center text-[10px] tabular-nums text-[var(--wf-text-secondary)] truncate">
        {stats}
      </span>
    </div>
  )
}

function Dot() {
  return <span className="mx-1.5 text-[var(--wf-border)]">·</span>
}

interface ChartTooltipProps {
  anchor: { leftPercent: number; transform: string }
  title: string
  swatch?: string
  children: ReactNode
}

function ChartTooltip({ anchor, title, swatch, children }: ChartTooltipProps) {
  return (
    <div
      // pointer-events-none so the card can never steal the hover from the
      // bar underneath it and cause a flicker loop.
      className="pointer-events-none absolute z-20 bottom-full mb-1.5 whitespace-nowrap rounded-[var(--wf-radius-sm)] border border-[var(--wf-border)] bg-[var(--wf-bg-secondary)] px-2 py-1.5 shadow-lg"
      style={{ left: `${anchor.leftPercent}%`, transform: anchor.transform }}
      role="tooltip"
    >
      <div className="flex items-center gap-1.5 text-[11px] font-medium text-[var(--wf-text-primary)]">
        {swatch && (
          <span
            aria-hidden="true"
            className="inline-block w-1.5 h-1.5 rounded-full shrink-0"
            style={{ backgroundColor: swatch }}
          />
        )}
        {title}
      </div>
      <div className="mt-0.5 space-y-0.5">{children}</div>
    </div>
  )
}

function TooltipRow({ label, detail }: { label: string; detail?: string }) {
  return (
    <div className="text-[10px] tabular-nums text-[var(--wf-text-secondary)]">
      {label}
      {detail && (
        <>
          <Dot />
          <span className="text-[var(--wf-text-muted)]">{detail}</span>
        </>
      )}
    </div>
  )
}

type Column = { label: string; value: ReactNode }

/** A name and its numbers per row. */
function NumbersTable({ title, rows }: { title: string; rows: { key: string; name: ReactNode; columns: Column[] }[] }) {
  return (
    <div className="overflow-x-auto">
      <table aria-label={title} className="w-full text-xs tabular-nums">
        <thead>
          <tr className="text-[10px] uppercase tracking-wide text-[var(--wf-text-muted)]">
            <th scope="col" className="py-1.5 pr-3 text-left font-normal">{title}</th>
            {rows[0].columns.map((c) => (
              <th key={c.label} scope="col" className="py-1.5 pl-3 text-right font-normal whitespace-nowrap">{c.label}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => (
            <tr key={r.key} className="border-t border-[var(--wf-border)] text-[var(--wf-text-secondary)]">
              <th scope="row" className="py-1.5 pr-3 text-left font-medium text-[var(--wf-text-primary)]">{r.name}</th>
              {r.columns.map((c) => (
                <td key={c.label} className="py-1.5 pl-3 text-right whitespace-nowrap">{c.value}</td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function Swatch({ color }: { color: string }) {
  return <span aria-hidden="true" className="inline-block w-2 h-2 rounded-full shrink-0" style={{ backgroundColor: color }} />
}

const linesOrDash = (added: number, removed: number): string =>
  added > 0 || removed > 0 ? formatLinesPair(added, removed) : '—'

/** Every project that was active in the period, most sessions first. */
function ProjectsTable({ projects, onPick }: { projects: GlobalInsights['topProjects']; onPick: (projectId: string) => void }) {
  if (projects.length === 0) return null
  return (
    <NumbersTable
      title="Projects"
      rows={projects.map((p) => ({
        key: p.projectId,
        name: (
          <button type="button" onClick={() => onPick(p.projectId)} className="inline-flex items-center gap-2 hover:text-[var(--wf-fire)]">
            <Swatch color={p.projectColor || 'var(--wf-fire)'} />
            {p.projectName}
          </button>
        ),
        columns: [
          { label: 'Sessions', value: formatInt(p.sessions) },
          { label: 'Tokens', value: Number(p.tokens) > 0 ? formatTokens(p.tokens) : '—' },
          { label: 'Lines', value: linesOrDash(p.linesAdded, p.linesRemoved) },
          { label: 'Commits', value: formatInt(p.commits) },
          { label: 'Merges', value: formatInt(p.merges) },
          { label: 'Tasks done', value: formatInt(p.count) }
        ]
      }))}
    />
  )
}

interface AgentStackedBarProps {
  agents: GlobalInsights['agentBreakdown']
}

function AgentStackedBar({ agents }: AgentStackedBarProps) {
  const segments = useMemo(() => agentSegmentWidths(agentsBySessions(agents)), [agents])
  const rowByAgent = useMemo(
    () => new Map(agents.map((a) => [a.agent, a])),
    [agents]
  )
  // Tasks whose agent was not recorded are in none of the rows shown. Then
  // what each agent shipped is unknown, and a zero would be wrong.
  const attributed = useMemo(() => {
    const shown = new Set(segments.map((s) => s.agent))
    return agents.some((a) => a.count > 0) && agents.every((a) => a.count === 0 || shown.has(a.agent))
  }, [agents, segments])
  const totalSessions = useMemo(
    () => segments.reduce((sum, s) => sum + s.count, 0),
    [segments]
  )
  const [hovered, setHovered] = useState<number | null>(null)

  if (segments.length === 0) {
    return null
  }

  const seg = hovered === null ? null : segments[hovered]
  const row = seg ? rowByAgent.get(seg.agent) : undefined
  // Segments are variable-width, so anchor the card at the midpoint of the
  // hovered segment rather than at an even slot boundary.
  const segLeft =
    hovered === null
      ? 0
      : segments.slice(0, hovered).reduce((sum, s) => sum + s.widthPercent, 0) +
        segments[hovered].widthPercent / 2
  const anchor =
    hovered === null
      ? null
      : {
          leftPercent: segLeft,
          transform:
            segLeft < 20
              ? 'translateX(0)'
              : segLeft > 80
                ? 'translateX(-100%)'
                : 'translateX(-50%)'
        }

  return (
    <div aria-label={`Agent breakdown: ${formatInt(totalSessions)} sessions across ${segments.length} agents`}>
      <ChartHeader
        label="By agent"
        stats={
          <>
            <span>{formatInt(totalSessions)} sessions</span>
            <Dot />
            <span>
              {segments.length} agent{segments.length === 1 ? '' : 's'}
            </span>
          </>
        }
      />
      <div className="relative" onMouseLeave={() => setHovered(null)}>
        <div className="h-2 w-full flex rounded-full overflow-hidden bg-[var(--wf-bg-elevated)]">
          {segments.map((s, i) => (
            <div
              key={s.agent}
              onMouseEnter={() => setHovered(i)}
              className={cn('transition-opacity', hovered !== null && hovered !== i && 'opacity-40')}
              style={{ width: `${s.widthPercent}%`, backgroundColor: agentColor(i) }}
            />
          ))}
        </div>
        {seg && anchor && (
          <ChartTooltip anchor={anchor} title={seg.agent} swatch={agentColor(hovered as number)}>
            <TooltipRow
              label={`${formatInt(seg.count)} session${seg.count === 1 ? '' : 's'}`}
              detail={`${seg.widthPercent}% of fleet`}
            />
            {row && agentTokens(row) > 0 && (
              <TooltipRow label={`${formatTokens(agentTokens(row))} tokens`} />
            )}
            {row && Number(row.count) > 0 && (
              <TooltipRow
                label={`${formatInt(row.count)} task${Number(row.count) === 1 ? '' : 's'} done`}
                detail={`${formatPercent(row.successRate)} succeeded`}
              />
            )}
            {row && (Number(row.linesAdded) > 0 || Number(row.linesRemoved) > 0) && (
              <TooltipRow
                label={`${formatLinesPair(row.linesAdded, row.linesRemoved)} lines`}
                detail={
                  Number(row.commits) > 0
                    ? `${formatInt(row.commits)} commit${Number(row.commits) === 1 ? '' : 's'}`
                    : undefined
                }
              />
            )}
          </ChartTooltip>
        )}
      </div>
      <div className="mt-2">
        <NumbersTable
          title="Agents"
          rows={segments.map((s, i) => {
            const a = rowByAgent.get(s.agent)
            return {
              key: s.agent,
              name: (
                <span className="inline-flex items-center gap-2">
                  <Swatch color={agentColor(i)} />
                  {s.agent}
                </span>
              ),
              columns: [
                { label: 'Sessions', value: formatInt(s.count) },
                { label: 'Tokens', value: a && agentTokens(a) > 0 ? formatTokens(agentTokens(a)) : '—' },
                ...(attributed
                  ? [
                      { label: 'Lines', value: a ? linesOrDash(a.linesAdded, a.linesRemoved) : '—' },
                      { label: 'Commits', value: formatInt(a?.commits ?? 0) },
                      { label: 'Tasks done', value: formatInt(a?.count ?? 0) }
                    ]
                  : [])
              ]
            }
          })}
        />
      </div>
    </div>
  )
}
