// v11 — pull request status badge, and
// Follow up gating. Imports the real .ts modules via node's type
// stripping.

import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import {
  prBadge,
  prStateLabel,
  prChecksIndicator,
  prReviewIndicator,
  checkedAgo,
  hasActivePr,
  canFollowUp,
  followUpProminent,
  projectHasActivePr,
  isFollowUp,
  followUpLabel,
  FOLLOW_UP_PRIMARY_ACTION,
  FOLLOW_UP_FINISH_HINT,
  FOLLOW_UP_PROMPT_HINT
} from './pull-requests.ts'
import { hiddenFromTaskGroups } from './sessions.ts'

const NOW = 1_800_000_000_000
const at = (msAgo) => ({ seconds: BigInt(Math.floor((NOW - msAgo) / 1000)), nanos: 0 })
const pr = (over = {}) => ({
  prUrl: 'https://github.com/acme/app/pull/77',
  prState: 'open',
  prChecks: '',
  prReview: '',
  prNumber: 77,
  prNeedsAttention: false,
  followUpOf: 0,
  ...over
})

describe('PR badge', () => {
  test('no PR state → no badge (v10 tasks, tasks without a PR)', () => {
    assert.equal(prBadge({}), null)
    assert.equal(prBadge({ prUrl: 'https://x/pull/1', prState: '' }), null)
    assert.equal(prBadge({ prState: 'weird' }), null)
  })

  test('label is "PR #n", or "PR" when the number is unknown', () => {
    assert.equal(prBadge(pr(), NOW).label, 'PR #77')
    assert.equal(prBadge(pr({ prNumber: 0 }), NOW).label, 'PR')
  })

  test('tone follows the state', () => {
    for (const state of ['open', 'draft', 'merged', 'closed']) {
      assert.equal(prBadge(pr({ prState: state }), NOW).tone, state)
    }
    assert.equal(prStateLabel('merged'), 'Merged')
    assert.equal(prStateLabel(''), '')
  })

  test('checks indicator: passing ✓ / failing ✗ / pending ●', () => {
    assert.deepEqual(prChecksIndicator('passing'), { symbol: '✓', text: 'checks passing', tone: 'good' })
    assert.deepEqual(prChecksIndicator('failing'), { symbol: '✗', text: 'checks failing', tone: 'bad' })
    assert.deepEqual(prChecksIndicator('pending'), { symbol: '●', text: 'checks pending', tone: 'pending' })
    assert.equal(prChecksIndicator(''), null)
  })

  test('review indicator', () => {
    assert.equal(prReviewIndicator('approved').text, 'approved')
    assert.equal(prReviewIndicator('approved').tone, 'good')
    assert.equal(prReviewIndicator('changes_requested').text, 'changes requested')
    assert.equal(prReviewIndicator('changes_requested').tone, 'bad')
    assert.equal(prReviewIndicator(''), null)
  })

  test('tooltip spells it all out', () => {
    const info = prBadge(
      pr({ prChecks: 'failing', prReview: 'changes_requested', prCheckedAt: at(3 * 60_000) }),
      NOW
    )
    assert.equal(info.tooltip, 'Open · checks failing · changes requested · checked 3m ago')
    assert.equal(prBadge(pr({ prState: 'draft', prChecks: 'pending' }), NOW).tooltip, 'Draft · checks pending')
    assert.equal(prBadge(pr(), NOW).tooltip, 'Open')
  })

  test('a merged / closed PR drops the checks and review markers', () => {
    const merged = prBadge(pr({ prState: 'merged', prChecks: 'failing', prReview: 'approved', prCheckedAt: at(7_200_000) }), NOW)
    assert.equal(merged.checks, null)
    assert.equal(merged.review, null)
    assert.equal(merged.tooltip, 'Merged · checked 2h ago')
  })

  test('checkedAgo', () => {
    assert.equal(checkedAgo(undefined, NOW), '')
    assert.equal(checkedAgo(at(5_000), NOW), 'checked <1m ago')
    assert.equal(checkedAgo(at(59 * 60_000), NOW), 'checked 59m ago')
    assert.equal(checkedAgo(at(5 * 3_600_000), NOW), 'checked 5h ago')
    assert.equal(checkedAgo(at(3 * 86_400_000), NOW), 'checked 3d ago')
    assert.equal(checkedAgo(at(-60_000), NOW), 'checked <1m ago') // clock skew
    assert.equal(checkedAgo({ seconds: 0n }, NOW), '')
  })
})

describe('Follow up + Refresh PRs gating', () => {
  test('offered only while the PR is open or a draft', () => {
    assert.equal(canFollowUp(pr({ prState: 'open' }), true), true)
    assert.equal(canFollowUp(pr({ prState: 'draft' }), true), true)
    assert.equal(canFollowUp(pr({ prState: 'merged' }), true), false)
    assert.equal(canFollowUp(pr({ prState: 'closed' }), true), false)
    assert.equal(canFollowUp({}, true), false)
  })

  test('prominent only when the PR needs attention', () => {
    assert.equal(followUpProminent(pr({ prNeedsAttention: true }), true), true)
    assert.equal(followUpProminent(pr(), true), false)
    assert.equal(followUpProminent(pr({ prState: 'merged', prNeedsAttention: true }), true), false)
  })

  test('never against an old daemon', () => {
    assert.equal(canFollowUp(pr(), false), false)
    assert.equal(followUpProminent(pr({ prNeedsAttention: true }), false), false)
    assert.equal(projectHasActivePr([pr()], false), false)
  })

  test('Refresh PRs needs at least one open/draft PR on a live task', () => {
    assert.equal(projectHasActivePr([], true), false)
    assert.equal(projectHasActivePr(undefined, true), false)
    assert.equal(projectHasActivePr([{}, pr({ prState: 'merged' })], true), false)
    assert.equal(projectHasActivePr([{}, pr({ prState: 'draft' })], true), true)
    assert.equal(projectHasActivePr([pr({ deletedAt: { seconds: 1n } })], true), false)
    assert.equal(hasActivePr(pr()), true)
  })

  test('follow-up sessions', () => {
    assert.equal(isFollowUp({ followUpOf: 7 }), true)
    assert.equal(isFollowUp({ followUpOf: 0 }), false)
    assert.equal(isFollowUp(undefined), false)
    assert.equal(followUpLabel({ followUpOf: 7 }), 'follow-up to #0007')
    assert.equal(followUpLabel({}), '')
    assert.equal(followUpLabel(undefined), '')
    assert.equal(FOLLOW_UP_PRIMARY_ACTION, 'push')
    assert.equal(FOLLOW_UP_FINISH_HINT, 'Pushing updates the pull request')
    assert.equal(
      FOLLOW_UP_PROMPT_HINT,
      'Optional — the failing checks and review comments are added automatically'
    )
  })

  test('a finished session that left a PR shows under Done; other sessions stay hidden', () => {
    assert.equal(hiddenFromTaskGroups({ kind: '' }), false)
    assert.equal(hiddenFromTaskGroups({ kind: 'session', status: 'ready' }), true)
    assert.equal(hiddenFromTaskGroups({ kind: 'session', status: 'done' }), true)
    assert.equal(hiddenFromTaskGroups({ kind: 'session', status: 'done', prState: 'open' }), false)
    assert.equal(hiddenFromTaskGroups({ kind: 'session', status: 'done', prUrl: 'https://x/pull/1' }), false)
    assert.equal(hiddenFromTaskGroups({ kind: 'session', status: 'ready', prState: 'open' }), true)
  })
})
