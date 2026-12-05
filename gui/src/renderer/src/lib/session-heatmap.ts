// Sessions heatmap (v11) — the calendar grid behind "Sessions per day":
// one column per week, one row per weekday, each cell shaded by how many
// sessions ended that day. The daemon only sends days that had activity, so
// the grid fills in the quiet days between the window's start and end.

export const HEATMAP_LEVELS = 4
/** A year of columns — the "All" window shows the most recent year. */
export const HEATMAP_MAX_WEEKS = 53

export interface HeatmapDayInput {
  date: string
  sessions?: number | bigint
  tokens?: number | bigint
}

export interface HeatmapCell {
  /** YYYY-MM-DD */
  date: string
  sessions: number
  tokens: number
  /** 0 = no sessions, 1..HEATMAP_LEVELS = share of the busiest day. */
  level: number
  /** A day before the window opens (or before the first session ever),
   *  drawn as an empty day so the grid fills its width. Never counted. */
  outside?: boolean
}

export interface HeatmapMonthLabel {
  /** Index of the week column the label sits above. */
  week: number
  label: string
}

export interface HeatmapGrid {
  /** Columns, oldest first. Each has 7 slots, Monday first; a slot outside
   *  the window is null. */
  weeks: Array<Array<HeatmapCell | null>>
  months: HeatmapMonthLabel[]
  peak: number
  total: number
  activeDays: number
  days: number
  /** True when the window was longer than the grid can show. */
  truncated: boolean
}

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
const DAY_MS = 86_400_000

function num(v: number | bigint | undefined): number {
  return v === undefined ? 0 : typeof v === 'bigint' ? Number(v) : v
}

/** Day number (days since the epoch) of a YYYY-MM-DD key, or null. Calendar
 *  arithmetic runs in UTC so a DST change can never skip or repeat a day. */
function dayNumber(key: string): number | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(key)
  if (!m) return null
  const t = Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3]))
  return Number.isNaN(t) ? null : Math.round(t / DAY_MS)
}

function keyOf(day: number): string {
  return new Date(day * DAY_MS).toISOString().slice(0, 10)
}

/** Monday = 0 … Sunday = 6. */
function weekdayOf(day: number): number {
  return (new Date(day * DAY_MS).getUTCDay() + 6) % 7
}

/** The local calendar day of a moment, as YYYY-MM-DD. */
export function localDateKey(d: Date): string {
  const p = (n: number): string => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`
}

/** heatmapLevel shades a day against the busiest one. Any session at all is
 *  at least level 1, so a quiet day never looks like an empty one. */
export function heatmapLevel(sessions: number, peak: number): number {
  if (sessions <= 0 || peak <= 0) return 0
  return Math.min(HEATMAP_LEVELS, Math.max(1, Math.ceil((sessions / peak) * HEATMAP_LEVELS)))
}

/**
 * buildHeatmap lays the days from `startKey` to `endKey` out as week columns.
 * An empty `startKey` (the "All" window) starts at the first day with data.
 * Windows longer than `maxWeeks` keep their most recent weeks.
 *
 * `columns` asks for exactly that many week columns ending this week, so the
 * grid can fill the space it is given: a longer window keeps its most recent
 * weeks, a shorter one is padded on the left with `outside` days.
 */
export function buildHeatmap(
  buckets: ReadonlyArray<HeatmapDayInput>,
  startKey: string,
  endKey: string,
  maxWeeks: number = HEATMAP_MAX_WEEKS,
  columns?: number
): HeatmapGrid {
  const byDay = new Map<number, { sessions: number; tokens: number }>()
  let firstData: number | null = null
  let lastData: number | null = null
  for (const b of buckets) {
    const d = dayNumber(b.date)
    if (d === null) continue
    const prev = byDay.get(d) ?? { sessions: 0, tokens: 0 }
    byDay.set(d, { sessions: prev.sessions + num(b.sessions), tokens: prev.tokens + num(b.tokens) })
    if (firstData === null || d < firstData) firstData = d
    if (lastData === null || d > lastData) lastData = d
  }

  const empty: HeatmapGrid = {
    weeks: [],
    months: [],
    peak: 0,
    total: 0,
    activeDays: 0,
    days: 0,
    truncated: false
  }
  const end = dayNumber(endKey) ?? lastData
  if (end === null) return empty
  let start = dayNumber(startKey) ?? firstData ?? end
  if (start > end) start = end

  // Whole weeks: the first column starts on the Monday of the start day.
  const lastMonday = end - weekdayOf(end)
  let firstMonday = start - weekdayOf(start)
  let truncated = false
  const weekCount = (lastMonday - firstMonday) / 7 + 1
  const limit = columns !== undefined && columns > 0 ? Math.floor(columns) : maxWeeks
  if (weekCount > limit) {
    firstMonday = lastMonday - (limit - 1) * 7
    start = firstMonday
    truncated = true
  } else if (columns !== undefined && weekCount < limit) {
    firstMonday = lastMonday - (limit - 1) * 7
  }

  let peak = 0
  let total = 0
  let activeDays = 0
  for (let d = start; d <= end; d++) {
    const s = byDay.get(d)?.sessions ?? 0
    if (s > peak) peak = s
    total += s
    if (s > 0) activeDays++
  }

  const weeks: Array<Array<HeatmapCell | null>> = []
  const months: HeatmapMonthLabel[] = []
  let lastMonth = -1
  for (let monday = firstMonday; monday <= lastMonday; monday += 7) {
    const col: Array<HeatmapCell | null> = []
    for (let i = 0; i < 7; i++) {
      const d = monday + i
      if (d > end) {
        col.push(null)
        continue
      }
      if (d < start) {
        // Only a padded grid reaches back past the window.
        col.push(
          columns === undefined
            ? null
            : { date: keyOf(d), sessions: 0, tokens: 0, level: 0, outside: true }
        )
        continue
      }
      const v = byDay.get(d) ?? { sessions: 0, tokens: 0 }
      col.push({
        date: keyOf(d),
        sessions: v.sessions,
        tokens: v.tokens,
        level: heatmapLevel(v.sessions, peak)
      })
    }
    // Label the column where a month begins: the month of its last in-window
    // day, once per month.
    const last = [...col].reverse().find((c) => c !== null)
    if (last) {
      const month = Number(last.date.slice(5, 7)) - 1
      if (month !== lastMonth) {
        months.push({ week: weeks.length, label: MONTHS[month] })
        lastMonth = month
      }
    }
    weeks.push(col)
  }

  // Two labels closer than three columns would overlap; the newer one wins,
  // since the first column is often a sliver of the previous month.
  const spaced = months.filter((m, i) => i === months.length - 1 || months[i + 1].week - m.week >= 3)

  return { weeks, months: spaced, peak, total, activeDays, days: end - start + 1, truncated }
}
