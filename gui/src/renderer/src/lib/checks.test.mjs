import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import {
  buildChecksUpdate,
  checkDuration,
  checksFields,
  sameChecks,
  mergeChecks,
  supportsChecks,
  verifyBadge
} from './checks.ts'

describe('checks', () => {
  test('only a v12 daemon is offered checks', () => {
    assert.equal(supportsChecks(12), true)
    assert.equal(supportsChecks(11), false)
    assert.equal(supportsChecks(null), false)
  })

  test('a missing block reads as empty, and empty rows are not sent', () => {
    assert.deepEqual(checksFields(undefined), { checks: [], timeoutMinutes: 0, reviewer: '', runCommand: '' })
    const form = { checks: [{ name: ' test ', command: ' npm test ' }, { name: '', command: '' }], timeoutMinutes: 5, reviewer: '', runCommand: '' }
    assert.deepEqual(buildChecksUpdate(form).checks, [{ name: 'test', command: 'npm test' }])
    assert.equal(sameChecks(form, { ...form, checks: [{ name: 'test', command: 'npm test' }] }), true)
    assert.equal(sameChecks(form, { ...form, reviewer: 'codex' }), false)
  })

  test('a half-filled row is sent, so the daemon can say what is missing', () => {
    const form = { checks: [{ name: 'test', command: '' }], timeoutMinutes: 0, reviewer: '', runCommand: '' }
    assert.equal(buildChecksUpdate(form).checks.length, 1)
  })

  test('saving keeps checks that were added elsewhere since the form was read', () => {
    const none = checksFields(undefined)
    const test1 = { name: 'test', command: 'npm test' }
    const lint = { name: 'lint', command: 'npm run lint' }
    const latest = { ...none, checks: [test1], runCommand: 'npm start' }
    assert.deepEqual(mergeChecks(none, { ...none, reviewer: 'codex' }, latest), { ...latest, reviewer: 'codex' })
    assert.deepEqual(mergeChecks(none, { ...none, checks: [lint] }, latest).checks, [lint, test1])
    // A check the user removed stays removed.
    assert.deepEqual(mergeChecks(latest, { ...latest, checks: [] }, latest).checks, [])
  })

  test('task row chip', () => {
    assert.equal(verifyBadge({ verifyState: '' }), null)
    assert.equal(verifyBadge({ verifyState: 'passed' }), null)
    assert.equal(verifyBadge({ verifyState: 'checking' }).label, 'Checking')
    assert.equal(verifyBadge({ verifyState: 'fixing', verifyAttempts: 2 }).label, 'Fixing 2/3')
    assert.equal(verifyBadge({ verifyState: 'failed', finishError: 'checks failed: test' }).title, 'checks failed: test')
  })

  test('durations', () => {
    assert.equal(checkDuration(400n), '0.4s')
    assert.equal(checkDuration(12400), '12s')
    assert.equal(checkDuration(185000), '3m 05s')
  })
})
