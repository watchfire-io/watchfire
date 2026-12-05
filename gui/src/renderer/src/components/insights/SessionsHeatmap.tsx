import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import {
  HEATMAP_LEVELS,
  buildHeatmap,
  localDateKey,
  type HeatmapCell,
  type HeatmapDayInput
} from '../../lib/session-heatmap'
import { formatBucketDate, formatInt, formatTokens } from '../../lib/insights-rollup'

// SessionsHeatmap — "Sessions per day" as a calendar grid: one column per
// week, one row per weekday, each square shaded by the sessions that ended
// that day. Shared by the project Insights tab and the dashboard card.

// The grid fills the width it is given: it shows as many week columns as fit
// at about PITCH_PX each, then stretches the squares so they fit exactly.
const PITCH_PX = 16
const GAP_PX = 3
const LABEL_COL_PX = 30
const FALLBACK_COLUMNS = 26
const ROW_LABELS = ['Mon', '', 'Wed', '', 'Fri', '', '']

// Level 0 is an empty day; 1..4 deepen toward the busiest day in the window.
const LEVEL_COLORS = [
  'var(--wf-border)',
  'color-mix(in srgb, var(--color-fire-500) 30%, transparent)',
  'color-mix(in srgb, var(--color-fire-500) 55%, transparent)',
  'color-mix(in srgb, var(--color-fire-500) 80%, transparent)',
  'var(--color-fire-500)'
]

interface Props {
  buckets: ReadonlyArray<HeatmapDayInput>
  /** Start of the window; absent or zero for the open-ended "All" window. */
  windowStart?: { seconds: bigint }
}

function describe(c: HeatmapCell): string {
  const sessions = `${formatInt(c.sessions)} session${c.sessions === 1 ? '' : 's'}`
  const tokens = c.tokens > 0 ? ` · ${formatTokens(c.tokens)} tokens` : ''
  return `${formatBucketDate(c.date)} — ${c.sessions === 0 ? 'no sessions' : sessions}${tokens}`
}

export function SessionsHeatmap({ buckets, windowStart }: Props) {
  const startSeconds = windowStart ? Number(windowStart.seconds) : 0
  const wrapRef = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(0)
  useLayoutEffect(() => {
    const el = wrapRef.current
    if (!el) return
    setWidth(el.clientWidth)
    const ro = new ResizeObserver(() => setWidth(el.clientWidth))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  const avail = Math.max(0, width - LABEL_COL_PX)
  const columns = width > 0 ? Math.max(1, Math.floor((avail + GAP_PX) / PITCH_PX)) : FALLBACK_COLUMNS
  // Each column is a square plus one gap; the last column's gap is spare.
  const CELL_PX = width > 0 ? Math.max(4, (avail + GAP_PX) / columns - GAP_PX) : PITCH_PX - GAP_PX

  const grid = useMemo(() => {
    const startKey = startSeconds > 0 ? localDateKey(new Date(startSeconds * 1000)) : ''
    return buildHeatmap(buckets, startKey, localDateKey(new Date()), undefined, columns)
  }, [buckets, startSeconds, columns])
  const [hovered, setHovered] = useState<HeatmapCell | null>(null)

  const summary =
    `${formatInt(grid.total)} session${grid.total === 1 ? '' : 's'} on ` +
    `${formatInt(grid.activeDays)} of ${formatInt(grid.days)} days` +
    (grid.peak > 0 ? ` · busiest day ${formatInt(grid.peak)}` : '') +
    (grid.truncated ? ` · last ${formatInt(grid.weeks.length)} weeks shown` : '')

  const colWidth = CELL_PX + GAP_PX

  return (
    <div ref={wrapRef} role="img" aria-label={`Sessions per day: ${summary}`}>
      <div className="overflow-hidden" onMouseLeave={() => setHovered(null)}>
        <div className="flex">
          <div
            className="flex flex-col text-[9px] leading-none text-[var(--wf-text-muted)]"
            style={{ gap: `${GAP_PX}px`, paddingTop: '14px', width: `${LABEL_COL_PX}px`, flexShrink: 0 }}
            aria-hidden="true"
          >
            {ROW_LABELS.map((l, i) => (
              <span key={i} className="flex items-center" style={{ height: `${CELL_PX}px` }}>
                {l}
              </span>
            ))}
          </div>
          <div>
            <div
              className="relative text-[9px] leading-none text-[var(--wf-text-muted)]"
              style={{ height: '14px', width: `${grid.weeks.length * colWidth}px` }}
              aria-hidden="true"
            >
              {grid.months.map((m) => (
                <span key={`${m.week}-${m.label}`} className="absolute top-0" style={{ left: `${m.week * colWidth}px` }}>
                  {m.label}
                </span>
              ))}
            </div>
            <div className="flex" style={{ gap: `${GAP_PX}px` }}>
              {grid.weeks.map((week, w) => (
                <div key={w} className="flex flex-col" style={{ gap: `${GAP_PX}px` }}>
                  {week.map((cell, d) =>
                    cell === null ? (
                      <span key={d} style={{ width: `${CELL_PX}px`, height: `${CELL_PX}px` }} />
                    ) : (
                      <span
                        key={d}
                        onMouseEnter={() => setHovered(cell)}
                        className="rounded-[2px]"
                        style={{
                          width: `${CELL_PX}px`,
                          height: `${CELL_PX}px`,
                          backgroundColor: LEVEL_COLORS[cell.level],
                          outline:
                            hovered?.date === cell.date ? '1px solid var(--wf-text-secondary)' : undefined
                        }}
                      />
                    )
                  )}
                </div>
              ))}
            </div>
          </div>
        </div>
      </div>

      <div className="mt-2 flex items-center justify-between gap-3 text-[10px] text-[var(--wf-text-muted)]">
        <span className="truncate tabular-nums">{hovered ? describe(hovered) : summary}</span>
        <span className="shrink-0 inline-flex items-center gap-1" aria-hidden="true">
          Less
          {Array.from({ length: HEATMAP_LEVELS + 1 }, (_, level) => (
            <span
              key={level}
              className="rounded-[2px]"
              style={{ width: '10px', height: '10px', backgroundColor: LEVEL_COLORS[level] }}
            />
          ))}
          More
        </span>
      </div>
    </div>
  )
}
