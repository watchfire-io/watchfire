// v11 — pending-finish tasks in the dashboard needs-attention predicate.
//
// needs-attention.test.mjs mirrors the v8 logic and is left untouched (it
// still passes: its fixtures have no finishState, exactly like tasks from a
// pre-v11 daemon). This file imports the real .ts module via node's type
// stripping and covers the v11 addition.

import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import {
  failedTasks,
  pendingFinishTasks,
  taskNeedsAttention,
  buildAttentionEntries
} from './needs-attention.ts'

const task = (over = {}) => ({
  taskNumber: 1,
  title: 'A task',
  status: 'done',
  success: true,
  finishState: '',
  ...over
})

const project = { projectId: 'p1', name: 'Alpha' }

describe('pending finish needs attention', () => {
  test('finishState "pending" is the predicate', () => {
    assert.deepEqual(
      pendingFinishTasks([
        task({ taskNumber: 1, finishState: 'pending' }),
        task({ taskNumber: 2, finishState: 'finished' }),
        task({ taskNumber: 3, finishState: '' }),
        task({ taskNumber: 4 })
      ]).map((t) => t.taskNumber),
      [1]
    )
    assert.deepEqual(pendingFinishTasks(undefined), [])
  })

  test('deleted tasks never need attention', () => {
    assert.deepEqual(
      pendingFinishTasks([task({ finishState: 'pending', deletedAt: { seconds: 1n } })]),
      []
    )
  })

  test('a v10 task (no finishState field at all) is not pending', () => {
    const v10 = { taskNumber: 5, title: 'old', status: 'done', success: true }
    assert.deepEqual(pendingFinishTasks([v10]), [])
    assert.equal(taskNeedsAttention(v10), false)
  })

  test('taskNeedsAttention: failed OR pending', () => {
    assert.equal(taskNeedsAttention(task()), false)
    assert.equal(taskNeedsAttention(task({ finishState: 'pending' })), true)
    assert.equal(taskNeedsAttention(task({ success: false })), true)
    assert.equal(taskNeedsAttention(task({ mergeFailureReason: 'conflict' })), true)
    assert.equal(taskNeedsAttention(task({ finishState: 'finished' })), false)
  })

  test('a pending task becomes a "Needs finish" entry routed to the Tasks tab', () => {
    const entries = buildAttentionEntries(
      [project],
      { p1: [task({ taskNumber: 7, title: 'Ship it', finishState: 'pending' })] },
      {}
    )
    assert.equal(entries.length, 1)
    assert.deepEqual(entries[0], {
      id: 'finish:p1:7',
      projectId: 'p1',
      projectName: 'Alpha',
      kind: 'finish_pending',
      label: 'Needs finish',
      detail: 'Ship it',
      taskNumber: 7,
      target: 'tasks'
    })
  })

  test('order: agent issues, then failed tasks, then pending finishes', () => {
    const entries = buildAttentionEntries(
      [project],
      {
        p1: [
          task({ taskNumber: 1, finishState: 'pending' }),
          task({ taskNumber: 2, success: false })
        ]
      },
      { p1: { issueType: 'auth_required', message: 'login' } }
    )
    assert.deepEqual(entries.map((e) => e.kind), ['auth_required', 'task_failed', 'finish_pending'])
  })

  test('a task that is both failed and pending is listed once, as failed', () => {
    const both = task({ taskNumber: 3, success: false, finishState: 'pending' })
    const entries = buildAttentionEntries([project], { p1: [both] }, {})
    assert.deepEqual(entries.map((e) => e.kind), ['task_failed'])
    assert.equal(failedTasks([both]).length, 1)
  })

  test('nothing pending → the list is exactly what v10 produced', () => {
    const entries = buildAttentionEntries(
      [project],
      { p1: [task({ taskNumber: 1 }), task({ taskNumber: 2, success: false })] },
      {}
    )
    assert.deepEqual(entries.map((e) => e.id), ['task:p1:2'])
  })
})
