// Session history helpers (v11). Mirrors lib/session-history.ts — the test
// runner has no TypeScript loader, so the pure helpers are restated here.

import { test } from 'node:test'
import assert from 'node:assert/strict'

const MODE_TITLES = {
  chat: 'Chat',
  session: 'Session',
  task: 'Task run',
  'start-all': 'Run All',
  wildfire: 'Wildfire',
  'generate-definition': 'Generate definition',
  'generate-tasks': 'Plan tasks',
  'retrofit-definition': 'Retrofit definition'
}

function historyTitle(e) {
  const mode = MODE_TITLES[e.mode] ?? (e.mode || 'Session')
  if (e.taskNumber > 0) {
    const task = `Task #${String(e.taskNumber).padStart(4, '0')}`
    return e.mode === 'wildfire' || e.mode === 'start-all' ? `${task} · ${mode}` : task
  }
  return mode
}

function historyDuration(e) {
  const start = Date.parse(e.startedAt)
  const end = Date.parse(e.endedAt)
  if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) return ''
  const secs = Math.round((end - start) / 1000)
  if (secs < 60) return `${secs}s`
  const mins = Math.floor(secs / 60)
  if (mins < 60) return `${mins}m`
  return `${Math.floor(mins / 60)}h ${String(mins % 60).padStart(2, '0')}m`
}

function historyWhen(e, now) {
  const at = Date.parse(e.endedAt || e.startedAt)
  if (!Number.isFinite(at)) return ''
  const mins = Math.floor((now - at) / 60_000)
  if (mins < 1) return 'just now'
  if (mins < 60) return `${mins}m ago`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours}h ago`
  if (hours < 48) return 'yesterday'
  return new Date(at).toLocaleDateString(undefined, { day: 'numeric', month: 'short' })
}

function visibleHistory(entries, limit) {
  const shown = entries.slice(0, Math.max(0, limit))
  return { shown, hidden: entries.length - shown.length }
}

test('historyTitle names a session by task, then by mode', () => {
  assert.equal(historyTitle({ mode: 'chat', taskNumber: 0 }), 'Chat')
  assert.equal(historyTitle({ mode: 'task', taskNumber: 12 }), 'Task #0012')
  assert.equal(historyTitle({ mode: 'wildfire', taskNumber: 7 }), 'Task #0007 · Wildfire')
  assert.equal(historyTitle({ mode: 'wildfire', taskNumber: 0 }), 'Wildfire')
  assert.equal(historyTitle({ mode: 'something-new', taskNumber: 0 }), 'something-new')
  assert.equal(historyTitle({ mode: '', taskNumber: 0 }), 'Session')
})

test('historyDuration formats seconds, minutes and hours', () => {
  const at = (s) => new Date(Date.UTC(2026, 0, 1, 0, 0, s)).toISOString()
  assert.equal(historyDuration({ startedAt: at(0), endedAt: at(42) }), '42s')
  assert.equal(historyDuration({ startedAt: at(0), endedAt: at(12 * 60) }), '12m')
  assert.equal(historyDuration({ startedAt: at(0), endedAt: at(65 * 60) }), '1h 05m')
  assert.equal(historyDuration({ startedAt: at(10), endedAt: at(10) }), '')
  assert.equal(historyDuration({ startedAt: 'nope', endedAt: at(10) }), '')
})

test('historyWhen is relative for recent sessions', () => {
  const now = Date.UTC(2026, 0, 10, 12, 0, 0)
  const ago = (mins) => ({ startedAt: '', endedAt: new Date(now - mins * 60_000).toISOString() })
  assert.equal(historyWhen(ago(0), now), 'just now')
  assert.equal(historyWhen(ago(14), now), '14m ago')
  assert.equal(historyWhen(ago(3 * 60), now), '3h ago')
  assert.equal(historyWhen(ago(30 * 60), now), 'yesterday')
  assert.equal(historyWhen({ startedAt: '', endedAt: '' }, now), '')
})

test('visibleHistory pages the newest entries', () => {
  const all = Array.from({ length: 25 }, (_, i) => i)
  assert.deepEqual(visibleHistory(all, 20), { shown: all.slice(0, 20), hidden: 5 })
  assert.deepEqual(visibleHistory([1, 2], 20), { shown: [1, 2], hidden: 0 })
})

// --- Mirrors of historyResumable / baseBranchOptions -----------------------

const RESUMABLE_AGENTS = new Set(['', 'claude-code'])
function historyResumable(e) {
  return e.hasTranscript && RESUMABLE_AGENTS.has(e.agent)
}

function baseBranchOptions(currentBranch, projectBaseRef, localBranches, remoteBranches) {
  const base = projectBaseRef.trim()
  const fallback =
    base !== ''
      ? `Project default (${base})`
      : currentBranch !== '' && currentBranch !== 'HEAD'
        ? `Current branch (${currentBranch})`
        : 'Current commit'
  const seen = new Set()
  const named = [...localBranches, ...remoteBranches].filter((b) => {
    if (b === '' || seen.has(b)) return false
    seen.add(b)
    return true
  })
  return [{ value: '', label: fallback }, ...named.map((b) => ({ value: b, label: b }))]
}

test('historyResumable needs a transcript and an agent that can resume', () => {
  assert.equal(historyResumable({ agent: 'claude-code', hasTranscript: true }), true)
  assert.equal(historyResumable({ agent: '', hasTranscript: true }), true)
  assert.equal(historyResumable({ agent: 'claude-code', hasTranscript: false }), false)
  assert.equal(historyResumable({ agent: 'codex', hasTranscript: true }), false)
})

test('baseBranchOptions leads with the default, then local and remote branches', () => {
  assert.deepEqual(
    baseBranchOptions('feature/x', '', ['feature/x', 'main'], ['origin/main']).map((o) => o.label),
    ['Current branch (feature/x)', 'feature/x', 'main', 'origin/main']
  )
  assert.equal(baseBranchOptions('main', 'upstream/main', [], [])[0].label, 'Project default (upstream/main)')
  // Detached HEAD has no branch name to show.
  assert.equal(baseBranchOptions('HEAD', '', [], [])[0].label, 'Current commit')
  assert.equal(baseBranchOptions('main', '', ['main', 'main', ''], []).length, 2)
})

// --- Mirrors of historyEmpty / conversationHistory -------------------------

function historyEmpty(e) {
  return !e.hasTranscript && (e.mode === 'chat' || e.mode === 'session')
}
function conversationHistory(entries, showEmpty) {
  const empty = entries.filter(historyEmpty).length
  const talked = entries.filter((e) => !historyEmpty(e))
  // Shown, the empty ones go last: they are never what someone is looking for.
  return { entries: showEmpty ? [...talked, ...entries.filter(historyEmpty)] : talked, empty }
}

test('chats nobody typed into are kept out of History unless asked for', () => {
  const talked = { mode: 'chat', hasTranscript: true }
  const idle = { mode: 'chat', hasTranscript: false }
  const idleSession = { mode: 'session', hasTranscript: false }
  // An automated run with no transcript still did work.
  const run = { mode: 'task', hasTranscript: false }
  const all = [talked, idle, run, idleSession]
  assert.deepEqual(conversationHistory(all, false), { entries: [talked, run], empty: 2 })
  assert.deepEqual(conversationHistory(all, true), { entries: [talked, run, idle, idleSession], empty: 2 })
})
