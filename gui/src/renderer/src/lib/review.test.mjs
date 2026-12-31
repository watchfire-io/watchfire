import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import { changesHint, inboxKey, inboxKindLabel, nextRow, nextSelection, reviewState, stepSelection, whileAwayText } from './review.ts'

const task = (over = {}) => ({
  status: 'done', success: true, failureReason: '', mergeFailureReason: '', finishState: '', finishedWith: '',
  finishError: '', verifyState: '', prUrl: '', prState: '', prNeedsAttention: false, undoneCommit: '', ...over
})
const state = (over = {}, opts = {}) => reviewState(task(over), { merged: false, active: false, targetBranch: 'main', ...opts })

test('an agent that gave up is not reported as failed checks', () => {
  const it = (t) => ({ kind: 'checks_failed', needsYou: true, projectId: 'p', sessionId: '', task: { taskNumber: 1, ...t } })
  assert.equal(inboxKindLabel(it({ failureReason: 'no key', finishError: 'the agent reported failure: no key' })), 'Task failed')
  assert.equal(inboxKindLabel(it({ failureReason: 'test failed', finishError: 'test failed' })), 'Checks failed')
})

describe('what the Review screen offers', () => {
  test('merged work: reviewed first, undo last', () => {
    const s = state({}, { merged: true })
    assert.equal(s.headline, 'Merged into main')
    assert.deepEqual(s.actions, ['reviewed', 'changes', 'undo'])
    assert.equal(state({ reviewedAt: {} }, { merged: true }).actions[0], 'unreview')
  })
  test('work that did not pass is never offered a plain merge', () => {
    const s = state({ verifyState: 'failed', finishState: 'pending', finishError: 'test failed' })
    assert.deepEqual(s.actions, ['retry', 'changes', 'merge_anyway', 'finish', 'discard'])
    assert.equal(s.problem, 'Test failed')
    assert.equal(state({ verifyState: 'failed', failureReason: 'no key' }).headline, 'The agent reported a failure')
  })
  test('nothing can be done to work in progress', () => {
    assert.deepEqual(state({}, { active: true }).actions, [])
    assert.deepEqual(state({ verifyState: 'checking' }).actions, [])
  })
  test('undone work is not offered another undo', () => {
    assert.deepEqual(state({ undoneCommit: 'abc' }, { merged: true }).actions, ['changes', 'retry'])
  })
  test('a failed merge, a finish choice and a reported failure', () => {
    assert.equal(state({ mergeFailureReason: 'conflict' }).actions[0], 'merge')
    assert.equal(state({ finishState: 'pending' }).tone, 'warn')
    assert.deepEqual(state({ success: false, failureReason: 'no key' }).actions, ['retry', 'changes', 'dismiss'])
  })
  test('a closed pull request takes no follow-up', () => {
    const pr = { prUrl: 'https://x/1', prState: 'open' }
    assert.deepEqual(state(pr).actions, ['reviewed', 'changes'])
    assert.deepEqual(state({ ...pr, prState: 'closed' }).actions, ['reviewed'])
  })
  test('the hint says where the changes go', () => {
    assert.match(changesHint(task(), true), /new task/)
    assert.match(changesHint(task(), false), /own branch/)
    assert.match(changesHint(task({ prState: 'open' }), false), /pull request/)
    assert.match(changesHint(task({ undoneCommit: 'a' }), true), /current branch/)
  })
})

describe('the Inbox list', () => {
  const item = (over) => ({ kind: 'review', needsYou: false, projectId: 'p', sessionId: '', task: { taskNumber: 1 }, ...over })

  test('an agent and the result of the same task are two rows', () => {
    assert.notEqual(inboxKey(item({ kind: 'agent' })), inboxKey(item({})))
  })
  test('a row that is dealt with hands over to the next, then the previous', () => {
    assert.equal(nextSelection(['a', 'b', 'c'], ['a', 'c'], 'b'), 'c')
    assert.equal(nextSelection(['a', 'b'], ['a'], 'b'), 'a')
    assert.equal(nextSelection(['a'], [], 'a'), '')
    assert.equal(nextSelection([], ['x', 'y'], ''), 'x')
  })
  test('steps stop at both ends', () => {
    assert.equal(stepSelection(['a', 'b'], 'b', 1), 'b')
    assert.equal(stepSelection(['a', 'b'], 'b', -1), 'a')
    assert.equal(stepSelection([], '', 1), '')
  })
  test('while you were away', () => {
    const at = (s) => ({ at: { seconds: BigInt(s) } })
    const items = [
      item({ ...at(100) }),
      item({ ...at(100), projectId: 'q' }),
      item({ ...at(100), kind: 'checks_failed', needsYou: true }),
      item({ ...at(10) })
    ]
    assert.equal(whileAwayText(items, 50_000), '2 tasks finished in 2 projects and 1 needs you')
    assert.equal(whileAwayText(items, 200_000), '')
    assert.equal(whileAwayText(items.slice(2, 3), 0), '1 item needs you')
  })
})

test('nextRow: on to the next that waits, then to the overview', () => {
  const all = ['home', 'a', 'b', 'old']
  assert.equal(nextRow([], ['a', 'b'], all, ''), 'a')
  assert.equal(nextRow([], [], ['home', 'old'], ''), 'home')
  assert.equal(nextRow(['a', 'b'], ['a', 'b'], all, 'b'), 'b')
  // Dealt with: it is still listed, under Earlier, but the next one is shown.
  assert.equal(nextRow(['a', 'b'], ['b'], all, 'a'), 'b')
  assert.equal(nextRow(['a'], [], ['home', 'a'], 'a'), 'home')
  // Someone reading the overview or an old result is left there.
  assert.equal(nextRow(['a'], ['a', 'b'], all, 'home'), 'home')
  assert.equal(nextRow(['a'], ['b'], all, 'old'), 'old')
  assert.equal(nextRow(['a'], ['a'], ['home', 'a'], 'gone'), 'home')
})
