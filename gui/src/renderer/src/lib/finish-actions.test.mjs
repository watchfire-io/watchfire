// v11 — finish-action labels and option lists. Imports the real .ts module
// via node's type stripping.

import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import {
  FINISH_ACTIONS,
  CONFIGURABLE_FINISH_VALUES,
  finishActionLabel,
  projectFinishOptions,
  projectFinishValue,
  finishSettings,
  taskFinishOptions,
  normalizeTaskFinish,
  waitingFinishText,
  finishedText,
  daemonErrorText
} from './finish-actions.ts'

describe('finish actions', () => {
  test('the six explicit actions, in display order, only discard destructive', () => {
    assert.deepEqual(
      FINISH_ACTIONS.map((a) => a.action),
      ['pr', 'push', 'merge', 'keep_branch', 'keep_worktree', 'discard']
    )
    assert.deepEqual(
      FINISH_ACTIONS.map((a) => a.label),
      ['Open PR', 'Push branch', 'Merge locally', 'Keep branch', 'Keep worktree', 'Discard']
    )
    assert.deepEqual(
      FINISH_ACTIONS.filter((a) => a.destructive).map((a) => a.action),
      ['discard']
    )
  })

  test('discard is never a configurable default', () => {
    assert.equal(CONFIGURABLE_FINISH_VALUES.includes('discard'), false)
    assert.deepEqual(CONFIGURABLE_FINISH_VALUES, [
      'ask', 'pr', 'push', 'merge', 'keep_branch', 'keep_worktree'
    ])
  })

  test('labels', () => {
    assert.equal(finishActionLabel(''), 'Merge it')
    assert.equal(finishActionLabel(undefined, false), 'Leave its branch and worktree')
    assert.equal(finishActionLabel('ask'), 'Ask me')
    assert.equal(finishActionLabel('pr'), 'Open PR')
    assert.equal(finishActionLabel('keep_worktree'), 'Keep worktree')
    // Unknown values pass through rather than rendering blank.
    assert.equal(finishActionLabel('teleport'), 'teleport')
  })

  test('project select: two settings, one choice, and back', () => {
    assert.equal(projectFinishValue('', true), 'auto')
    assert.equal(projectFinishValue(undefined, false), 'none')
    assert.equal(projectFinishValue('pr', false), 'pr')
    assert.deepEqual(finishSettings('auto'), { finishAction: '', autoMerge: true })
    assert.deepEqual(finishSettings('none'), { finishAction: '', autoMerge: false })
    assert.deepEqual(finishSettings('push'), { finishAction: 'push' })
    const values = projectFinishOptions().map((o) => o.value)
    assert.deepEqual([...values].sort(), ['auto', 'none', ...CONFIGURABLE_FINISH_VALUES].sort())
  })

  test('task select names what the project default resolves to', () => {
    assert.equal(taskFinishOptions('pr')[0].label, 'Project default (Open PR)')
    assert.equal(taskFinishOptions('ask')[0].label, 'Project default (Ask me)')
    assert.equal(taskFinishOptions('')[0].label, 'Project default (Merge it)')
    assert.equal(taskFinishOptions(undefined)[0].value, '')
    assert.deepEqual(
      taskFinishOptions('pr').slice(1).map((o) => o.value),
      CONFIGURABLE_FINISH_VALUES
    )
  })

  test('normalizeTaskFinish keeps known overrides, drops the rest to default', () => {
    assert.equal(normalizeTaskFinish('merge'), 'merge')
    assert.equal(normalizeTaskFinish(' pr '), 'pr')
    assert.equal(normalizeTaskFinish(''), '')
    assert.equal(normalizeTaskFinish(undefined), '')
    assert.equal(normalizeTaskFinish('discard'), '')
  })

  test('waiting text', () => {
    assert.equal(waitingFinishText(''), 'Waiting for your finish choice')
    assert.equal(waitingFinishText('ask'), 'Waiting for your finish choice')
    assert.equal(waitingFinishText('pr'), 'Waiting to finish · Open PR')
  })

  test('finished text', () => {
    assert.equal(finishedText('pr', true), 'Pull request opened')
    assert.equal(finishedText('pr', false), 'Branch pushed for a pull request')
    assert.equal(finishedText('merge', false), 'Merged locally')
    assert.equal(finishedText('discard', false), 'Work discarded')
    assert.equal(finishedText('???', false), 'Finished')
  })

  test('daemonErrorText prefers the raw daemon message', () => {
    assert.equal(
      daemonErrorText({ rawMessage: 'gh: not logged in', message: '[unknown] gh: not logged in' }),
      'gh: not logged in'
    )
    assert.equal(daemonErrorText(new Error('[unknown] push rejected')), 'push rejected')
    assert.equal(daemonErrorText(new Error('plain')), 'plain')
    assert.equal(daemonErrorText('boom'), 'boom')
  })
})
