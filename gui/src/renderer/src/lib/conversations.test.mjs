// Conversations (v11): History lists one row per conversation, not per run.

import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import { formatSpan, groupConversations, liveConversationIds } from './conversations.ts'

const at = (h, m = 0) => new Date(Date.UTC(2026, 11, 5, h, m)).toISOString()
const run = (logId, conversationId, mode, startH, endH, extra = {}) => ({
  logId,
  conversationId,
  mode,
  hasTranscript: true,
  startedAt: at(startH),
  endedAt: at(endH),
  tokens: 0,
  ...extra
})

describe('conversations', () => {
  // Newest first, the way the daemon lists logs.
  const resumed = run('session-0-b', 'c1', 'session', 15, 16, { tokens: 300n })
  const other = run('chat-0-x', 'c2', 'chat', 14, 15)
  const original = run('chat-0-a', 'c1', 'chat', 10, 13, { tokens: 2000 })

  test('a resumed session and the chat it continued are one row', () => {
    const groups = groupConversations([resumed, other, original])
    assert.deepEqual(groups.map((g) => g.id), ['c1', 'c2'])
    const c1 = groups[0]
    assert.deepEqual(c1.runs.map((r) => r.logId), ['session-0-b', 'chat-0-a'])
    // Opens on the newest transcript, which holds the whole conversation…
    assert.equal(c1.shown.logId, 'session-0-b')
    // …but is still the chat it started as.
    assert.equal(c1.first.logId, 'chat-0-a')
    assert.equal(c1.mode, 'chat')
    assert.equal(c1.tokens, 2300)
    assert.equal(formatSpan(c1.durationMs), '4h 00m')
  })

  test('a conversation that is live is not also in History', () => {
    const live = liveConversationIds([
      { isRunning: true, conversationId: 'c1' },
      { isRunning: false, conversationId: 'c2' },
      { isRunning: true, conversationId: '' }
    ])
    assert.deepEqual([...live], ['c1'])
    assert.deepEqual(groupConversations([resumed, other, original], live).map((g) => g.id), ['c2'])
  })

  test('a log with no conversation ID stands alone', () => {
    const a = run('chat-0-1', '', 'chat', 9, 10)
    const b = run('chat-0-2', undefined, 'chat', 8, 9)
    assert.deepEqual(groupConversations([a, b]).map((g) => g.id), ['chat-0-1', 'chat-0-2'])
  })

  test('the row opens the newest run that kept a transcript', () => {
    const idle = run('session-0-c', 'c1', 'session', 17, 18, { hasTranscript: false })
    const [g] = groupConversations([idle, original])
    assert.equal(g.shown.logId, 'chat-0-a')
    assert.equal(g.hasTranscript, true)
    const [none] = groupConversations([idle])
    assert.equal(none.shown.logId, 'session-0-c')
    assert.equal(none.hasTranscript, false)
  })

  test('formatSpan', () => {
    assert.equal(formatSpan(42_000), '42s')
    assert.equal(formatSpan(12 * 60_000), '12m')
    assert.equal(formatSpan(65 * 60_000), '1h 05m')
    assert.equal(formatSpan(0), '')
  })
})
