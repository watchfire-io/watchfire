// Sessions heatmap layout (v11) — the calendar grid behind "Sessions per day".

import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import { buildHeatmap, heatmapLevel, localDateKey } from './session-heatmap.ts'

describe('sessions heatmap', () => {
  test('levels: any session shows, the busiest day is the darkest', () => {
    assert.equal(heatmapLevel(0, 8), 0)
    assert.equal(heatmapLevel(1, 8), 1)
    assert.equal(heatmapLevel(2, 8), 1)
    assert.equal(heatmapLevel(4, 8), 2)
    assert.equal(heatmapLevel(5, 8), 3)
    assert.equal(heatmapLevel(8, 8), 4)
    assert.equal(heatmapLevel(1, 1), 4)
    assert.equal(heatmapLevel(3, 0), 0)
  })

  test('fills the quiet days between sparse buckets', () => {
    // 2026-12-05 is a Saturday; the window opens on Sunday 2026-11-29.
    const g = buildHeatmap(
      [
        { date: '2026-12-01', sessions: 1 },
        { date: '2026-12-03', sessions: 4, tokens: 1200n },
        { date: '2026-12-05', sessions: 8n }
      ],
      '2026-11-29',
      '2026-12-05'
    )
    assert.equal(g.days, 7)
    assert.equal(g.total, 13)
    assert.equal(g.peak, 8)
    assert.equal(g.activeDays, 3)
    assert.equal(g.weeks.length, 2)
    // First column: only Sunday is inside the window.
    assert.deepEqual(g.weeks[0].map((c) => c && c.date), [null, null, null, null, null, null, '2026-11-29'])
    // Second column: Monday Nov 30 … Saturday Dec 5, Sunday is in the future.
    const second = g.weeks[1]
    assert.equal(second[0].date, '2026-11-30')
    assert.equal(second[0].sessions, 0)
    assert.equal(second[1].sessions, 1)
    assert.equal(second[3].sessions, 4)
    assert.equal(second[3].tokens, 1200)
    assert.equal(second[5].level, 4)
    assert.equal(second[6], null)
  })

  test('an open-ended window starts at the first day with data', () => {
    const g = buildHeatmap([{ date: '2026-08-20', sessions: 2 }], '', '2026-12-05')
    assert.equal(g.weeks[0].find((c) => c !== null).date, '2026-08-20')
    assert.equal(g.truncated, false)
    assert.equal(g.total, 2)
  })

  test('a window longer than a year keeps its most recent weeks', () => {
    const g = buildHeatmap(
      [
        { date: '2024-01-10', sessions: 50 },
        { date: '2026-12-01', sessions: 3 }
      ],
      '',
      '2026-12-05'
    )
    assert.equal(g.truncated, true)
    assert.equal(g.weeks.length, 53)
    // The dropped day counts for nothing — not the total, not the shading.
    assert.equal(g.total, 3)
    assert.equal(g.peak, 3)
  })

  test('no data and no window: an empty grid', () => {
    assert.equal(buildHeatmap([], '', '').weeks.length, 0)
    // A window with no sessions still draws its empty days.
    const g = buildHeatmap([], '2026-12-01', '2026-12-05')
    assert.equal(g.days, 5)
    assert.equal(g.total, 0)
  })

  test('month labels: one per month, never crowded together', () => {
    const g = buildHeatmap([], '2026-09-06', '2026-12-05')
    assert.deepEqual(
      g.months.map((m) => m.label),
      ['Sep', 'Oct', 'Nov', 'Dec']
    )
    // Nov 29 – Dec 5: the one-day November column gives way to December.
    const short = buildHeatmap([], '2026-11-29', '2026-12-05')
    assert.deepEqual(short.months.map((m) => m.label), ['Dec'])
  })

  test('a fixed column count pads a short window and trims a long one', () => {
    const buckets = [{ date: '2026-12-03', sessions: 4 }]
    // 7-day window in a 6-column grid: earlier days are drawn but not counted.
    const padded = buildHeatmap(buckets, '2026-11-29', '2026-12-05', undefined, 6)
    assert.equal(padded.weeks.length, 6)
    assert.equal(padded.days, 7)
    assert.equal(padded.total, 4)
    assert.equal(padded.truncated, false)
    assert.equal(padded.weeks[0][0].outside, true)
    assert.equal(padded.weeks[0][0].date, '2026-10-26')
    assert.equal(padded.weeks[4][6].date, '2026-11-29')
    assert.equal(padded.weeks[4][6].outside, undefined)
    assert.equal(padded.weeks[4][5].outside, true)
    // 90-day window in 4 columns: the most recent four weeks.
    const trimmed = buildHeatmap(buckets, '2026-09-06', '2026-12-05', undefined, 4)
    assert.equal(trimmed.weeks.length, 4)
    assert.equal(trimmed.truncated, true)
    assert.equal(trimmed.weeks[0][0].date, '2026-11-09')
    assert.equal(trimmed.weeks[0][0].outside, undefined)
  })

  test('localDateKey pads month and day', () => {
    assert.equal(localDateKey(new Date(2026, 0, 5, 23, 30)), '2026-01-05')
  })
})
