// Dashboard summary-line counters (v11). Imports the real .ts module via
// node's type stripping.

import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import {
  summaryCounts,
  workingProjectIds,
  isProjectWorkingWithSessions
} from './dashboard-summary.ts'

const projects = [{ projectId: 'a' }, { projectId: 'b' }, { projectId: 'c' }]
const sess = (over = {}) => ({
  projectId: 'a', sessionId: '', mode: 'chat', taskNumber: 0, isRunning: true, ...over
})
const NOW = new Date(2026, 5, 15, 12, 0, 0).getTime()
const ts = (ms) => ({ seconds: BigInt(Math.floor(ms / 1000)), nanos: 0 })

describe('working', () => {
  test('a running primary agent counts, chat included (unchanged from v10)', () => {
    const ids = workingProjectIds(projects, { a: { isRunning: true }, b: { isRunning: false } }, [])
    assert.deepEqual([...ids], ['a'])
  })

  test('an additional session makes the project working even with an idle primary', () => {
    const ids = workingProjectIds(projects, {}, [sess({ projectId: 'b', sessionId: 's1', mode: 'session', taskNumber: 4 })])
    assert.deepEqual([...ids], ['b'])
  })

  test('a non-chat primary agent seen only through the sessions list counts', () => {
    assert.equal(isProjectWorkingWithSessions('a', undefined, [sess({ mode: 'task', taskNumber: 2 })]), true)
    assert.equal(isProjectWorkingWithSessions('a', undefined, [sess({ mode: 'wildfire' })]), true)
  })

  test('waiting work (no agent running) is not working', () => {
    const waiting = sess({ projectId: 'c', isRunning: false, mode: '', taskNumber: 7 })
    assert.equal(workingProjectIds(projects, {}, [waiting]).size, 0)
  })

  test('sessions of unknown projects are ignored; undefined list is fine', () => {
    assert.equal(workingProjectIds(projects, {}, [sess({ projectId: 'zzz', sessionId: 's' })]).size, 0)
    assert.equal(workingProjectIds(projects, {}, undefined).size, 0)
  })

  test('a project is counted once however many agents it runs', () => {
    const many = [sess({ sessionId: 's1' }), sess({ sessionId: 's2' }), sess({ mode: 'task', taskNumber: 1 })]
    assert.equal(workingProjectIds(projects, { a: { isRunning: true } }, many).size, 1)
  })
})

describe('summary line', () => {
  test('needs attention equals the number of panel rows', () => {
    const rows = [{ projectId: 'a' }, { projectId: 'a' }, { projectId: 'b' }]
    const c = summaryCounts(projects, {}, {}, [], rows, NOW)
    assert.equal(c.needsAttention, 3)
    assert.equal(c.idle, 1) // only c has neither work nor rows
  })

  test('the reported screenshot: session running + 3 rows is not "0 · 0 · 1 idle"', () => {
    const one = [{ projectId: 'a' }]
    const rows = [{ projectId: 'a' }, { projectId: 'a' }, { projectId: 'a' }]
    const c = summaryCounts(one, {}, {}, [sess({ sessionId: 's1', mode: 'task', taskNumber: 9 })], rows, NOW)
    assert.deepEqual(c, { working: 1, needsAttention: 3, idle: 0, doneToday: 0 })
  })

  test('idle = neither working nor in the panel', () => {
    const c = summaryCounts(projects, {}, { a: { isRunning: true } }, [], [{ projectId: 'b' }], NOW)
    assert.deepEqual(c, { working: 1, needsAttention: 1, idle: 1, doneToday: 0 })
  })

  test('rows for projects no longer listed are not counted', () => {
    assert.equal(summaryCounts(projects, {}, {}, [], [{ projectId: 'gone' }], NOW).needsAttention, 0)
  })

  test('done today counts successful tasks updated since local midnight', () => {
    const tasks = {
      a: [
        { status: 'done', success: true, updatedAt: ts(NOW - 60_000) },
        { status: 'done', success: true, updatedAt: ts(NOW - 36 * 3600_000) },
        { status: 'done', success: false, updatedAt: ts(NOW - 60_000) },
        { status: 'ready', updatedAt: ts(NOW - 60_000) },
        { status: 'done', success: true }
      ]
    }
    assert.equal(summaryCounts(projects, tasks, {}, [], [], NOW).doneToday, 1)
  })

  test('an empty fleet is all zeros', () => {
    assert.deepEqual(summaryCounts([], {}, {}, [], [], NOW), {
      working: 0, needsAttention: 0, idle: 0, doneToday: 0
    })
  })
})
