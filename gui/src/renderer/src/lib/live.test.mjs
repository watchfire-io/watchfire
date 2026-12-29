import { test, mock } from 'node:test'
import assert from 'node:assert/strict'
import { changeConcerns, keepFresh, receiveChange } from './live.ts'

const change = (projectId, ...topics) => ({ live: true, projectId, topics })
const settle = () => new Promise((r) => setImmediate(r))

test('a change concerns a view of that project and topic', () => {
  const view = { topics: ['tasks'], projectId: 'a' }
  assert.equal(changeConcerns(change('a', 'tasks'), view), true)
  assert.equal(changeConcerns(change('', 'tasks'), view), true)
  assert.equal(changeConcerns(change('b', 'tasks'), view), false)
  assert.equal(changeConcerns(change('a', 'project'), view), false)
  assert.equal(changeConcerns(change('b', 'tasks'), { topics: ['tasks'] }), true)
})

test('asks regularly without reports, and seldom with them', async () => {
  mock.timers.enable({ apis: ['setInterval'] })
  let reads = 0
  const stop = keepFresh(() => void reads++, { topics: ['tasks'], every: 1000 })
  await settle()
  mock.timers.tick(3000)
  await settle()
  const polled = reads
  assert.ok(polled >= 2)
  receiveChange({ live: true, projectId: '', topics: [] })
  await settle()
  assert.equal(reads, polled + 1, 'reads once when reports begin')
  mock.timers.tick(10_000)
  await settle()
  assert.equal(reads, polled + 1, 'no more polling')
  receiveChange(change('x', 'tasks'))
  await settle()
  assert.equal(reads, polled + 2)
  receiveChange({ live: false, projectId: '', topics: [] })
  mock.timers.tick(1000)
  await settle()
  assert.equal(reads, polled + 3, 'polls again when reports stop')
  stop()
  receiveChange(change('x', 'tasks'))
  mock.timers.tick(5000)
  await settle()
  assert.equal(reads, polled + 3)
  mock.timers.reset()
})

test('a change during a read is read afterwards, once', async () => {
  let release
  let reads = 0
  const stop = keepFresh(() => { reads++; return new Promise((r) => (release = r)) }, { topics: ['tasks'], every: 1e6 })
  receiveChange(change('', 'tasks'))
  receiveChange(change('', 'tasks'))
  assert.equal(reads, 1)
  release()
  await settle()
  assert.equal(reads, 2)
  release()
  await settle()
  assert.equal(reads, 2)
  stop()
})
