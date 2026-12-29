import { test } from 'node:test'
import assert from 'node:assert/strict'
import { headline, nextSteps, projectLine, runTitle } from './inbox-home.ts'

const project = (over = {}) => ({
  projectId: 'p', name: 'shop', running: [], ready: 0, blocked: 0, drafts: 0, tasks: 3, hasChecks: true, hasDefinition: true, ...over
})
const run = (over = {}) => ({ sessionId: '', mode: 'task', taskNumber: 1, title: 'A', checking: false, ...over })
const none = new Set()

test('projectLine says the same as the terminal and the command line', () => {
  assert.equal(projectLine(project({ running: [run(), run({ checking: true })], ready: 3, blocked: 1, drafts: 2 })),
    '1 at work, 1 being checked, 2 ready to run, 1 waiting for another task, 2 drafts')
  assert.equal(projectLine(project({ drafts: 1 })), '1 draft')
  assert.equal(projectLine(project({ tasks: 0 })), 'no tasks yet')
  assert.equal(projectLine(project()), 'all tasks done')
})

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
