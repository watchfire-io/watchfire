// v11 — Worktrees tab helpers. Imports the real .ts module via node's type stripping.

import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import { splitWorktrees, worktreeFolder, worktreeInUse } from './worktrees.ts'

const wt = { name: 'watchfire/12-fix-login', worktreePath: '/p/.watchfire/worktrees/0012-fix-login' }
const kept = { name: 'watchfire/9-explore', worktreePath: '' }

describe('Worktrees tab', () => {
  test('folder name is the last path segment', () => {
    assert.equal(worktreeFolder(wt.worktreePath), '0012-fix-login')
    assert.equal(worktreeFolder('/p/worktrees/0012/'), '0012')
    assert.equal(worktreeFolder('C:\\p\\worktrees\\0003'), '0003')
    assert.equal(worktreeFolder(''), '')
  })

  test('worktrees first; branches whose worktree is gone are separate', () => {
    assert.deepEqual(splitWorktrees([kept, wt]), { worktrees: [wt], branchesOnly: [kept] })
    assert.deepEqual(splitWorktrees([]), { worktrees: [], branchesOnly: [] })
  })

  test('in use while a running session works there', () => {
    const running = { isRunning: true, worktreePath: wt.worktreePath, branch: wt.name }
    assert.equal(worktreeInUse(wt, [running]), true)
    assert.equal(worktreeInUse(wt, [{ ...running, isRunning: false }]), false)
    assert.equal(worktreeInUse(kept, [running]), false)
    // The main-checkout chat (no worktree, no branch) uses nothing.
    assert.equal(worktreeInUse(wt, [{ isRunning: true, worktreePath: '', branch: '' }]), false)
    assert.equal(worktreeInUse(kept, [{ isRunning: true, worktreePath: '', branch: '' }]), false)
    // Matched by branch when the path is not reported.
    assert.equal(worktreeInUse(wt, [{ isRunning: true, branch: wt.name }]), true)
    assert.equal(worktreeInUse(wt, undefined), false)
  })
})
