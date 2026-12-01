// v11 — session ordering / filtering / row actions / attachment resolution.
// Imports the real .ts module via node's type stripping.

import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import {
  isPlainPrimaryChat,
  sortSessions,
  visibleSessions,
  sessionRowKey,
  sessionStateLabel,
  sessionActions,
  canFinishSession,
  resolveAttached,
  finishTargetAfterDetach,
  resolveFinishTarget,
  isSessionTask,
  runningTaskNumbers,
  monitorSessionLines,
  sessionTitle,
  sessionListsEqual
} from './sessions.ts'

function sess(over = {}) {
  return {
    sessionId: '',
    projectId: 'p1',
    taskNumber: 0,
    title: '',
    mode: '',
    kind: '',
    state: 'running',
    slot: 0,
    agent: 'claude-code',
    finishAction: '',
    isRunning: true,
    ...over
  }
}

const primaryChat = sess({ mode: 'chat', title: 'Chat', slot: 1 })
const primaryTask = sess({ mode: 'task', taskNumber: 4, title: 'Fix login', slot: 1 })
const lane = sess({ sessionId: 's-lane', mode: 'task', taskNumber: 5, title: 'Lane', slot: 2 })
const hand = sess({ sessionId: 's-hand', mode: 'session', kind: 'session', taskNumber: 9, title: 'Explore', slot: 3 })
const needsYou = sess({ sessionId: 's-ask', mode: 'task', taskNumber: 6, state: 'needs_input', slot: 4 })
const waitingTask = sess({ taskNumber: 7, title: 'Done work', state: 'ready_to_finish', isRunning: false, finishAction: 'ask' })
const stoppedHand = sess({ kind: 'session', taskNumber: 8, title: 'Stopped', state: 'ready_to_finish', isRunning: false })

describe('filtering', () => {
  test('the primary agent in plain chat with no task is not a row', () => {
    assert.equal(isPlainPrimaryChat(primaryChat), true)
    assert.deepEqual(visibleSessions([primaryChat]), [])
  })

  test('the primary agent IS a row once it has a task or another mode', () => {
    assert.equal(isPlainPrimaryChat(primaryTask), false)
    assert.equal(isPlainPrimaryChat(sess({ mode: 'wildfire' })), false)
    assert.equal(isPlainPrimaryChat(sess({ mode: 'chat', taskNumber: 3 })), false)
  })

  test('an additional session in chat mode is still a row', () => {
    assert.equal(isPlainPrimaryChat(sess({ sessionId: 's-x', mode: 'chat' })), false)
  })

  test('undefined list is empty', () => {
    assert.deepEqual(visibleSessions(undefined), [])
  })
})

describe('ordering', () => {
  test('needs-you first, then running, then ready to finish', () => {
    const out = sortSessions([waitingTask, lane, needsYou, hand, stoppedHand])
    assert.deepEqual(
      out.map((s) => s.state),
      ['needs_input', 'running', 'running', 'ready_to_finish', 'ready_to_finish']
    )
  })

  test('stable within a rank, and does not mutate its input', () => {
    const input = [waitingTask, hand, lane, stoppedHand]
    const copy = [...input]
    const out = sortSessions(input)
    assert.deepEqual(input, copy)
    assert.deepEqual(out.map((s) => s.taskNumber), [9, 5, 7, 8])
  })

  test('visibleSessions = filter + sort', () => {
    const out = visibleSessions([waitingTask, primaryChat, lane, needsYou])
    assert.deepEqual(out.map((s) => s.taskNumber), [6, 5, 7])
  })
})

describe('row actions', () => {
  test('running queue task: Attach + Stop', () => {
    assert.deepEqual(sessionActions(lane), { attach: true, stop: true, resume: false, finish: false })
  })

  test('running hand-started session: Attach + Stop + Finish…', () => {
    assert.deepEqual(sessionActions(hand), { attach: true, stop: true, resume: false, finish: true })
  })

  test('ready-to-finish queue task: Finish… only', () => {
    assert.deepEqual(sessionActions(waitingTask), { attach: false, stop: false, resume: false, finish: true })
  })

  test('stopped hand-started session: Resume + Finish…', () => {
    assert.deepEqual(sessionActions(stoppedHand), { attach: false, stop: false, resume: true, finish: true })
  })

  test('a task-less row can never be finished or resumed', () => {
    const wildfire = sess({ mode: 'wildfire' })
    assert.equal(sessionActions(wildfire).finish, false)
    assert.equal(sessionActions(sess({ kind: 'session', isRunning: false, state: 'ready_to_finish' })).resume, false)
    assert.equal(canFinishSession(undefined), false)
    assert.equal(canFinishSession(hand), true)
    assert.equal(canFinishSession(lane), false)
  })
})

describe('attachment', () => {
  test('the primary agent is always a valid attachment', () => {
    assert.equal(resolveAttached('', []), '')
    assert.equal(resolveAttached('', undefined), '')
  })

  test('stays attached while the session runs', () => {
    assert.equal(resolveAttached('s-hand', [primaryChat, hand]), 's-hand')
  })

  test('falls back to the primary agent when the session stops or vanishes', () => {
    assert.equal(resolveAttached('s-hand', [primaryChat]), '')
    assert.equal(resolveAttached('s-hand', undefined), '')
    const stopped = { ...hand, sessionId: '', isRunning: false, state: 'ready_to_finish' }
    assert.equal(resolveAttached('s-hand', [primaryChat, stopped]), '')
  })

  test('after a detach, work now waiting to be finished stays selected', () => {
    const before = [primaryChat, hand]
    const after = [primaryChat, { ...hand, sessionId: '', isRunning: false, state: 'ready_to_finish', slot: 0 }]
    assert.equal(finishTargetAfterDetach(before, after, 's-hand'), 9)
  })

  test('…but nothing is selected when the work did not end up waiting', () => {
    assert.equal(finishTargetAfterDetach([primaryChat, hand], [primaryChat], 's-hand'), 0)
    assert.equal(finishTargetAfterDetach([primaryChat, hand], [primaryChat, hand], ''), 0)
    assert.equal(finishTargetAfterDetach(undefined, [waitingTask], 's-gone'), 0)
  })

  test('a selected finish target survives only while its work is waiting', () => {
    assert.equal(resolveFinishTarget(7, [waitingTask]), 7)
    assert.equal(resolveFinishTarget(9, [hand]), 9) // running hand-started: finishable
    assert.equal(resolveFinishTarget(5, [lane]), 0) // running queue task: not finishable
    assert.equal(resolveFinishTarget(7, []), 0)
    assert.equal(resolveFinishTarget(0, [waitingTask]), 0)
  })
})

describe('task list + monitor helpers', () => {
  test('hand-started session tasks are kept out of the task groups', () => {
    assert.equal(isSessionTask({ kind: 'session' }), true)
    assert.equal(isSessionTask({ kind: '' }), false)
    assert.equal(isSessionTask({}), false) // a v10 task has no kind at all
  })

  test('runningTaskNumbers ignores waiting work and task-less agents', () => {
    assert.deepEqual([...runningTaskNumbers([primaryChat, lane, hand, waitingTask])].sort(), [5, 9])
    assert.equal(runningTaskNumbers(undefined).size, 0)
  })

  test('mini monitor: one classic row for 0 or 1 running sessions', () => {
    assert.deepEqual(monitorSessionLines([primaryChat, waitingTask], 'p1'), [])
    assert.deepEqual(monitorSessionLines([], 'p1'), [])
    assert.deepEqual(monitorSessionLines(undefined, 'p1'), [])
  })

  test('mini monitor: one line per running session when there is more than one', () => {
    const other = sess({ projectId: 'p2', sessionId: 's-other', mode: 'task', taskNumber: 1 })
    const lines = monitorSessionLines([primaryChat, lane, needsYou, waitingTask, other], 'p1')
    assert.deepEqual(lines.map((s) => s.sessionId), ['s-ask', '', 's-lane'])
    assert.deepEqual(monitorSessionLines([primaryChat, lane, other], 'p2'), [])
  })
})

describe('presentation', () => {
  test('row keys are unique per running session / waiting task', () => {
    const keys = [primaryChat, lane, hand, waitingTask, stoppedHand].map(sessionRowKey)
    assert.equal(new Set(keys).size, keys.length)
    assert.equal(sessionRowKey(lane), 's:s-lane')
    assert.equal(sessionRowKey(waitingTask), 't:p1:7:w')
    assert.equal(sessionRowKey(primaryChat), 'p:p1')
  })

  test('state labels', () => {
    assert.equal(sessionStateLabel('running'), 'Running')
    assert.equal(sessionStateLabel('needs_input'), 'Needs you')
    assert.equal(sessionStateLabel('ready_to_finish'), 'Ready to finish')
  })

  test('title falls back to the task number, then the mode', () => {
    assert.equal(sessionTitle(lane), 'Lane')
    assert.equal(sessionTitle(sess({ taskNumber: 12 })), 'Task #0012')
    assert.equal(sessionTitle(sess({ mode: 'wildfire' })), 'wildfire')
    assert.equal(sessionTitle(sess()), 'Session')
  })

  test('sessionListsEqual detects the changes a row renders', () => {
    assert.equal(sessionListsEqual([lane, hand], [{ ...lane }, { ...hand }]), true)
    assert.equal(sessionListsEqual(undefined, []), false)
    assert.equal(sessionListsEqual([lane], [lane, hand]), false)
    assert.equal(sessionListsEqual([lane], [{ ...lane, state: 'needs_input' }]), false)
    assert.equal(sessionListsEqual([waitingTask], [{ ...waitingTask, finishError: 'push rejected' }]), false)
    assert.equal(sessionListsEqual([lane], [{ ...lane, issue: { issueType: 'input_required', message: '' } }]), false)
  })
})
