// v11 — project workflow block, lanes and the run-alongside rule. Imports the
// real .ts module via node's type stripping.

import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import {
  EMPTY_WORKFLOW,
  MAX_LANES,
  BRANCH_TEMPLATE_HINT,
  workflowFields,
  buildWorkflowUpdate,
  isLegacyWorkflow,
  clampLanes,
  defaultLanes,
  shouldRunAlongside,
  canStartTask,
  createProjectExtras,
  WORK_REPO_FINISH_ACTION,
  WORK_REPO_WORKTREE_ROOT
} from './workflow.ts'

const FIELDS = [
  'finishAction', 'prDraft', 'baseRef', 'branchTemplate', 'pushRemote',
  'prBaseRepo', 'prBaseBranch', 'worktreeRoot', 'setupCommand', 'maxParallel'
]

describe('building the full workflow block', () => {
  test('a project with no workflow yields the complete empty block', () => {
    assert.deepEqual(workflowFields(undefined), EMPTY_WORKFLOW)
    assert.deepEqual(workflowFields(null), EMPTY_WORKFLOW)
    assert.deepEqual(Object.keys(buildWorkflowUpdate(undefined)).sort(), [...FIELDS].sort())
  })

  test('an update ALWAYS carries every field, with the change applied', () => {
    const current = {
      finishAction: 'pr',
      prDraft: true,
      baseRef: 'upstream/main',
      branchTemplate: 'fix/{issue}-{slug}',
      pushRemote: 'fork',
      prBaseRepo: 'acme/app',
      prBaseBranch: 'main',
      worktreeRoot: '~/.watchfire/worktrees',
      setupCommand: 'npm ci',
      maxParallel: 3
    }
    const out = buildWorkflowUpdate(current, { finishAction: 'merge' })
    assert.deepEqual(out, { ...current, finishAction: 'merge' })
    assert.deepEqual(Object.keys(out).sort(), [...FIELDS].sort())
  })

  test('protobuf bookkeeping keys never leak into the payload', () => {
    const msg = { $typeName: 'watchfire.ProjectWorkflow', finishAction: 'ask', maxParallel: 2 }
    const out = buildWorkflowUpdate(msg, { prDraft: true })
    assert.equal('$typeName' in out, false)
    assert.equal(out.finishAction, 'ask')
    assert.equal(out.prDraft, true)
    assert.equal(out.maxParallel, 2)
  })

  test('strings are trimmed; maxParallel is clamped to 0..16', () => {
    const out = buildWorkflowUpdate(
      { setupCommand: '  npm ci  ', prBaseRepo: ' acme/app ' },
      { maxParallel: 99 }
    )
    assert.equal(out.setupCommand, 'npm ci')
    assert.equal(out.prBaseRepo, 'acme/app')
    assert.equal(out.maxParallel, MAX_LANES)
    assert.equal(buildWorkflowUpdate({}, { maxParallel: -4 }).maxParallel, 0)
    assert.equal(buildWorkflowUpdate({}, { maxParallel: Number.NaN }).maxParallel, 0)
  })

  test('clearing a field back to Legacy sends an explicit empty value', () => {
    const out = buildWorkflowUpdate({ finishAction: 'pr', pushRemote: 'fork' }, { finishAction: '' })
    assert.equal(out.finishAction, '')
    assert.equal(out.pushRemote, 'fork')
  })

  test('isLegacyWorkflow', () => {
    assert.equal(isLegacyWorkflow(undefined), true)
    assert.equal(isLegacyWorkflow(EMPTY_WORKFLOW), true)
    assert.equal(isLegacyWorkflow({ finishAction: 'ask' }), false)
    assert.equal(isLegacyWorkflow({ maxParallel: 2 }), false)
  })

  test('branch template hint lists every placeholder', () => {
    for (const p of ['{number}', '{slug}', '{issue}', '{id}']) {
      assert.ok(BRANCH_TEMPLATE_HINT.includes(p), p)
    }
  })
})

describe('lanes', () => {
  test('clamped to 1..16', () => {
    assert.equal(clampLanes(0), 1)
    assert.equal(clampLanes(1), 1)
    assert.equal(clampLanes(7), 7)
    assert.equal(clampLanes(16), 16)
    assert.equal(clampLanes(17), 16)
    assert.equal(clampLanes('4'), 4)
    assert.equal(clampLanes(''), 1)
    assert.equal(clampLanes('abc'), 1)
    assert.equal(clampLanes(2.9), 2)
  })

  test('default is the project maxParallel, or 1', () => {
    assert.equal(defaultLanes(undefined), 1)
    assert.equal(defaultLanes({ maxParallel: 0 }), 1)
    assert.equal(defaultLanes({ maxParallel: 4 }), 4)
    assert.equal(defaultLanes({ maxParallel: 40 }), 16)
  })
})

describe('per-task start', () => {
  test('runs alongside only for a workflow project with an agent running', () => {
    assert.equal(shouldRunAlongside({ finishAction: 'pr' }, true, true), true)
    assert.equal(shouldRunAlongside({ finishAction: 'pr' }, false, true), false)
  })

  test('legacy projects never run alongside', () => {
    assert.equal(shouldRunAlongside(undefined, true, true), false)
    assert.equal(shouldRunAlongside({ finishAction: '' }, true, true), false)
    assert.equal(shouldRunAlongside({ finishAction: '  ' }, true, true), false)
    assert.equal(shouldRunAlongside({ maxParallel: 4 }, true, true), false)
  })

  test('an old daemon never runs alongside, whatever the project says', () => {
    assert.equal(shouldRunAlongside({ finishAction: 'pr' }, true, false), false)
  })

  test('legacy start button: ready task, and only while nothing runs (unchanged)', () => {
    const legacy = { workflow: undefined, sessionsSupported: true, taskHasAgent: false }
    assert.equal(canStartTask({ ...legacy, taskStatus: 'ready', agentRunning: false }), true)
    assert.equal(canStartTask({ ...legacy, taskStatus: 'ready', agentRunning: true }), false)
    assert.equal(canStartTask({ ...legacy, taskStatus: 'draft', agentRunning: false }), false)
    assert.equal(canStartTask({ ...legacy, taskStatus: 'done', agentRunning: false }), false)
  })

  test('workflow project: start is also offered while an agent runs', () => {
    const wf = { workflow: { finishAction: 'ask' }, sessionsSupported: true }
    assert.equal(canStartTask({ ...wf, taskStatus: 'ready', agentRunning: true, taskHasAgent: false }), true)
    // …but not for the task that already has an agent on it.
    assert.equal(canStartTask({ ...wf, taskStatus: 'ready', agentRunning: true, taskHasAgent: true }), false)
    // …and not against an old daemon.
    assert.equal(
      canStartTask({ ...wf, sessionsSupported: false, taskStatus: 'ready', agentRunning: true, taskHasAgent: false }),
      false
    )
  })
})

describe('add-project work repository preset', () => {
  test('defaults', () => {
    assert.equal(WORK_REPO_FINISH_ACTION, 'pr')
    assert.equal(WORK_REPO_WORKTREE_ROOT, '~/.watchfire/worktrees')
  })

  test('unticked: the create request gains nothing', () => {
    const choice = { workRepo: false, finishAction: 'pr', worktreeRoot: '~/.watchfire/worktrees' }
    assert.deepEqual(createProjectExtras(choice, true), {})
  })

  test('ticked: gitExclude + the (still editable) workflow pre-fill', () => {
    const choice = { workRepo: true, finishAction: 'pr', worktreeRoot: '~/.watchfire/worktrees' }
    assert.deepEqual(createProjectExtras(choice, true), {
      gitExclude: true,
      workflow: { finishAction: 'pr', worktreeRoot: '~/.watchfire/worktrees' }
    })
    const edited = { workRepo: true, finishAction: 'push', worktreeRoot: ' /tmp/wt ' }
    assert.deepEqual(createProjectExtras(edited, true).workflow, {
      finishAction: 'push',
      worktreeRoot: '/tmp/wt'
    })
  })

  test('an old daemon never receives the new fields', () => {
    const choice = { workRepo: true, finishAction: 'pr', worktreeRoot: '~/.watchfire/worktrees' }
    assert.deepEqual(createProjectExtras(choice, false), {})
  })
})
