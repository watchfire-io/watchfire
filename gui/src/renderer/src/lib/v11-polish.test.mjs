// v11 polish round — the "legacy look" gates, display names, the dashboard
// Sessions filter and error framing. Imports the real .ts modules via node's
// type stripping.

import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import { showLanesControl, runAllParallel } from './workflow.ts'
import {
  FINISH_ACTIONS,
  showTaskFinishSelect,
  stripErrorFraming,
  daemonErrorText,
  finishedToastText
} from './finish-actions.ts'
import { runningByAttention, agentDisplayName, runningDetail } from './sessions.ts'

describe('lanes control visibility', () => {
  test('a legacy project never shows it, and Run All sends parallel 0', () => {
    assert.equal(showLanesControl(undefined, true), false)
    assert.equal(showLanesControl({ finishAction: '', maxParallel: 0 }, true), false)
    assert.equal(showLanesControl({ maxParallel: 1 }, true), false)
    assert.equal(runAllParallel(undefined, true, 5), 0)
    assert.equal(runAllParallel({ maxParallel: 1 }, true, 5), 0)
  })

  test('shown for a finish action or maxParallel > 1, sending the chosen lanes', () => {
    assert.equal(showLanesControl({ finishAction: 'pr' }, true), true)
    assert.equal(showLanesControl({ maxParallel: 2 }, true), true)
    assert.equal(runAllParallel({ finishAction: 'pr' }, true, 3), 3)
    assert.equal(runAllParallel({ maxParallel: 4 }, true, '99'), 16)
    assert.equal(runAllParallel({ finishAction: 'pr' }, true, ''), 1)
  })

  test('never against an old daemon', () => {
    assert.equal(showLanesControl({ finishAction: 'pr', maxParallel: 4 }, false), false)
    assert.equal(runAllParallel({ finishAction: 'pr', maxParallel: 4 }, false, 4), 0)
  })
})

describe('task modal "When done" visibility', () => {
  test('legacy project + task without an override: hidden', () => {
    assert.equal(showTaskFinishSelect('', '', true), false)
    assert.equal(showTaskFinishSelect(undefined, undefined, true), false)
    assert.equal(showTaskFinishSelect('  ', '', true), false)
  })

  test('shown once the project has a finish action or the task an override', () => {
    assert.equal(showTaskFinishSelect('ask', '', true), true)
    assert.equal(showTaskFinishSelect('', 'merge', true), true)
    assert.equal(showTaskFinishSelect('pr', undefined, true), true) // new task
  })

  test('never against an old daemon', () => {
    assert.equal(showTaskFinishSelect('pr', 'merge', false), false)
  })
})

describe('Sessions page rows', () => {
  const base = { projectId: 'p', taskNumber: 0, title: '', kind: '', slot: 1, agent: 'claude-code', finishAction: '' }
  const chat = { ...base, sessionId: '', mode: 'chat', state: 'running', isRunning: true }
  const lane = { ...base, sessionId: 's1', mode: 'task', taskNumber: 3, state: 'running', isRunning: true, slot: 2 }
  const ask = { ...base, sessionId: 's2', mode: 'task', taskNumber: 4, state: 'needs_input', isRunning: true, slot: 3 }
  const waiting = { ...base, sessionId: '', mode: '', taskNumber: 9, state: 'ready_to_finish', isRunning: false, slot: 0 }

  test('every running agent, chats too — finished work waits in the Inbox', () => {
    assert.deepEqual(runningByAttention([waiting, lane, chat, ask]).map((s) => s.sessionId), ['s2', 's1', ''])
  })

  test('an agent whose turn is over comes after those at work', () => {
    const over = { ...chat, activity: 'waiting' }
    assert.deepEqual(runningByAttention([over, lane, ask]).map((s) => s.sessionId), ['s2', 's1', ''])
  })

  test('nothing running → nothing to show', () => {
    assert.deepEqual(runningByAttention([waiting]), [])
    assert.deepEqual(runningByAttention(undefined), [])
  })

  test('agents show by display name on every surface', () => {
    const agents = [{ name: 'claude-code', displayName: 'Claude Code' }]
    assert.equal(agentDisplayName(agents, 'claude-code'), 'Claude Code')
    assert.equal(agentDisplayName(agents, 'codex'), 'codex') // unknown: raw id
    assert.equal(agentDisplayName(undefined, 'codex'), 'codex')
    assert.equal(agentDisplayName(agents, ''), '')
    assert.equal(runningDetail(lane, agents), 'Claude Code · slot 2')
    assert.equal(runningDetail({ ...lane, slot: 0 }, agents), 'Claude Code')
  })
})

describe('finish buttons and errors', () => {
  test('every finish button has its one-line tooltip', () => {
    assert.deepEqual(Object.fromEntries(FINISH_ACTIONS.map((a) => [a.label, a.title])), {
      'Open PR': 'Commit, push the branch and open a pull request',
      'Push branch': 'Commit and push the branch',
      'Merge locally': 'Merge into the branch checked out in the project',
      'Keep branch': 'Remove the worktree, keep the branch',
      'Keep worktree': 'Leave the branch and worktree as they are',
      Discard: 'Delete the branch and the worktree'
    })
  })

  test('the success toast carries the PR link', () => {
    assert.equal(
      finishedToastText('#0009', 'pr', 'https://github.com/acme/app/pull/12'),
      '#0009 · Pull request opened: https://github.com/acme/app/pull/12'
    )
    assert.equal(finishedToastText('#0009', 'merge', ''), '#0009 · Merged locally')
    assert.equal(finishedToastText('#0009', 'push', undefined), '#0009 · Branch pushed')
  })

  test('transport framing is stripped, the daemon message kept whole', () => {
    const msg = 'No GitHub repository found for this project — add a GitHub remote or set a PR base repo'
    assert.equal(stripErrorFraming(`rpc error: code = Unknown desc = ${msg}`), msg)
    assert.equal(stripErrorFraming(`[unknown] ${msg}`), msg)
    assert.equal(stripErrorFraming(`ConnectError: [unknown] rpc error: code = Unknown desc = ${msg}`), msg)
    assert.equal(stripErrorFraming(msg), msg)
    assert.equal(daemonErrorText({ rawMessage: `rpc error: code = Unknown desc = ${msg}` }), msg)
    assert.equal(daemonErrorText(new Error(`[unknown] ${msg}`)), msg)
    // A bracket later in the message is content, not framing.
    assert.equal(stripErrorFraming('push failed [remote rejected]'), 'push failed [remote rejected]')
  })
})
