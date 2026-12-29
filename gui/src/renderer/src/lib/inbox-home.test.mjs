import { test } from 'node:test'
import assert from 'node:assert/strict'
import { headline, nextSteps, runTitle } from './inbox-home.ts'

const project = (over = {}) => ({
  projectId: 'p', name: 'shop', running: [], ready: 0, blocked: 0, drafts: 0, tasks: 3, hasChecks: true, hasDefinition: true, ...over
})
const run = (over = {}) => ({ sessionId: '', mode: 'task', taskNumber: 1, title: 'A', checking: false, ...over })
const none = new Set()

test('headline', () => {
  assert.equal(headline(0, 0), 'Nothing waits for you')
  assert.equal(headline(1, 0), '1 thing needs you')
  assert.equal(headline(3, 1), '3 things need you, 1 result to review')
  assert.equal(headline(0, 2), '2 results to review')
})

test('ready tasks come first, then what a project lacks', () => {
  const steps = nextSteps([
    project({ projectId: 'a', hasChecks: false }),
    project({ projectId: 'b', tasks: 0, hasChecks: false }),
    project({ projectId: 'c', ready: 2 }),
    project({ projectId: 'd', drafts: 1 })
  ], none)
  assert.deepEqual(steps.map((s) => `${s.projectId}:${s.kind}`), ['c:run', 'b:write', 'd:drafts', 'a:checks'])
})

test('a run is not offered where it would stop an agent', () => {
  const kinds = (p, busy = none) => nextSteps([p], busy).map((s) => s.kind)
  assert.deepEqual(kinds(project({ ready: 1, running: [run()] })), [])
  assert.deepEqual(kinds(project({ ready: 1 }), new Set(['p'])), [])
  assert.deepEqual(kinds(project({ ready: 1, blocked: 1 })), [])
  assert.deepEqual(kinds(project({ ready: 1, running: [run({ mode: 'chat' })] })), ['run'])
})

test('runTitle', () => {
  assert.equal(runTitle(run()), 'A')
  assert.equal(runTitle(run({ title: '', mode: 'chat' })), 'Chat')
  assert.equal(runTitle(run({ title: '', mode: 'other' })), 'Session')
})
