// v12 — the Inbox and the Review screen. Pure helpers.

export interface InboxItemLike {
  kind: string
  needsYou: boolean
  projectId: string
  sessionId: string
  task?: { taskNumber: number; failureReason?: string; finishError?: string }
  at?: { seconds: bigint }
}

/** Identifies an inbox row across refreshes. */
export function inboxKey(it: InboxItemLike): string {
  return it.kind === 'agent'
    ? `${it.projectId}/agent/${it.sessionId}/${it.task?.taskNumber ?? 0}`
    : `${it.projectId}/${it.task?.taskNumber ?? 0}`
}

const KIND_LABELS: Record<string, string> = {
  agent: 'Agent waiting',
  checks_failed: 'Checks failed',
  merge_failed: 'Merge failed',
  task_failed: 'Task failed',
  finish: 'Finished',
  pull_request: 'Pull request',
  review: 'To review'
}

export function inboxKindLabel(it: InboxItemLike): string {
  // Kept work of an agent that gave up; there may not even be checks.
  if (it.kind === 'checks_failed' && it.task && agentGaveUp(it.task)) return KIND_LABELS.task_failed
  return KIND_LABELS[it.kind] ?? it.kind
}

/** The row to select once `key` is gone: the one that took its place. */
export function nextSelection(before: string[], after: string[], key: string): string {
  if (after.includes(key)) return key
  const at = before.indexOf(key)
  if (at < 0) return after[0] ?? ''
  for (const k of before.slice(at + 1)) if (after.includes(k)) return k
  for (const k of before.slice(0, at).reverse()) if (after.includes(k)) return k
  return after[0] ?? ''
}

// The row that shows where everything stands rather than one result.
export const HOME_ROW = 'home'

/**
 * The row to show when the lists change: one that is still there stays; one
 * that was dealt with gives way to the next that waits, or to the overview.
 */
export function nextRow(waitingBefore: string[], waiting: string[], all: string[], key: string): string {
  if (key !== '' && all.includes(key) && !(waitingBefore.includes(key) && !waiting.includes(key))) return key
  if (key === '' || waitingBefore.includes(key)) return nextSelection(waitingBefore, waiting, key) || HOME_ROW
  return HOME_ROW
}

/** Moves the selection through the rows, stopping at either end. */
export function stepSelection(keys: string[], key: string, delta: number): string {
  if (keys.length === 0) return ''
  const at = keys.indexOf(key)
  if (at < 0) return keys[0]
  return keys[Math.min(keys.length - 1, Math.max(0, at + delta))]
}

function plural(n: number, one: string): string {
  return `${n} ${n === 1 ? one : `${one}s`}`
}

/** "12 tasks landed in 3 projects and 2 need you", or '' when nothing did. */
export function whileAwayText(items: InboxItemLike[], since: number): string {
  const fresh = items.filter((it) => Number(it.at?.seconds ?? 0) * 1000 > since)
  const landed = fresh.filter((it) => it.kind === 'review')
  const waiting = fresh.length - landed.length
  const projects = new Set(landed.map((it) => it.projectId)).size
  const parts: string[] = []
  if (landed.length > 0) {
    parts.push(`${plural(landed.length, 'task')} finished${projects > 1 ? ` in ${projects} projects` : ''}`)
  }
  if (waiting > 0) {
    parts.push(landed.length > 0 ? `${waiting} ${waiting === 1 ? 'needs' : 'need'} you` : `${plural(waiting, 'item')} ${waiting === 1 ? 'needs' : 'need'} you`)
  }
  return parts.join(' and ')
}

export interface ReviewTask {
  status: string
  success?: boolean
  failureReason?: string
  mergeFailureReason?: string
  finishState: string
  finishedWith: string
  finishError: string
  verifyState: string
  prUrl: string
  prState: string
  prNeedsAttention: boolean
  undoneCommit: string
  reviewedAt?: unknown
}

export type ReviewAction =
  | 'reviewed'
  | 'dismiss'
  | 'unreview'
  | 'retry'
  | 'changes'
  | 'undo'
  | 'merge'
  | 'merge_anyway'
  | 'finish'
  | 'discard'

export interface ReviewState {
  headline: string
  /** Why it is not simply done; '' when it is. */
  problem: string
  tone: 'good' | 'bad' | 'warn' | 'busy' | 'plain'
  /** The first is the suggested one. */
  actions: ReviewAction[]
}

/** Daemon errors start in lower case, as Go errors do. */
export function sentence(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1)
}

const FINISHED_HEADLINES: Record<string, string> = {
  push: 'Pushed',
  keep_branch: 'Kept on its branch',
  keep_worktree: 'Kept in its worktree',
  discard: 'Discarded'
}

/**
 * Tells work whose agent reported a failure from work that did not pass its
 * checks: the daemon records that as the failure reason too.
 */
export function agentGaveUp(t: { failureReason?: string; finishError?: string }): boolean {
  return (t.failureReason ?? '') !== '' && t.failureReason !== t.finishError
}

/** What the Review screen says about a task, and what it offers. */
export function reviewState(t: ReviewTask, opts: { merged: boolean; active: boolean; targetBranch: string }): ReviewState {
  const target = opts.targetBranch || 'the checked-out branch'
  if (opts.active || t.verifyState === 'checking') {
    return {
      headline: t.verifyState === 'checking' ? 'Being checked' : 'Still being worked on',
      problem: '',
      tone: 'busy',
      actions: []
    }
  }
  if (t.status !== 'done') {
    return {
      headline: t.finishState === 'pending' ? 'Finished' : t.verifyState === 'fixing' ? 'Queued for another try' : 'Not finished yet',
      problem: '',
      tone: 'plain',
      actions: t.finishState === 'pending' ? ['merge', 'finish', 'discard'] : []
    }
  }
  if (t.undoneCommit !== '') {
    return { headline: `Merge undone on ${target}`, problem: '', tone: 'plain', actions: ['changes', 'retry'] }
  }
  if (t.verifyState === 'failed') {
    const reason = agentGaveUp(t) ? (t.failureReason ?? '') : ''
    return {
      headline: reason !== '' ? 'The agent reported a failure' : 'Did not pass its checks',
      problem: reason !== '' ? reason : sentence(t.finishError),
      tone: 'bad',
      actions: ['retry', 'changes', 'merge_anyway', 'finish', 'discard']
    }
  }
  if ((t.mergeFailureReason ?? '') !== '') {
    return {
      headline: 'Could not be merged',
      problem: t.mergeFailureReason ?? '',
      tone: 'bad',
      actions: ['merge', 'retry', 'changes', 'finish', 'discard']
    }
  }
  if (t.finishState === 'pending') {
    return {
      headline: 'Finished; choose what happens to it',
      problem: sentence(t.finishError),
      tone: t.finishError ? 'bad' : 'warn',
      actions: ['merge', 'changes', 'finish', 'discard']
    }
  }
  const seen: ReviewAction = t.reviewedAt ? 'unreview' : 'reviewed'
  if (t.success === false) {
    return {
      headline: 'The agent reported a failure',
      problem: t.failureReason ?? '',
      tone: 'bad',
      actions: ['retry', 'changes', t.reviewedAt ? 'unreview' : 'dismiss']
    }
  }
  if (opts.merged) {
    return { headline: `Merged into ${target}`, problem: '', tone: 'good', actions: [seen, 'changes', 'undo'] }
  }
  if (t.prUrl !== '') {
    const state = t.prState === 'merged' ? 'merged' : t.prState === 'closed' ? 'closed' : 'open'
    return {
      headline: `Pull request ${state}`,
      problem: '',
      tone: t.prNeedsAttention ? 'warn' : 'good',
      actions: t.prState === 'merged' || t.prState === 'closed' ? [seen] : [seen, 'changes']
    }
  }
  return { headline: FINISHED_HEADLINES[t.finishedWith] ?? 'Finished', problem: '', tone: 'good', actions: [seen, 'changes'] }
}

/** What happens to a request for changes, for the hint under the box. */
export function changesHint(t: ReviewTask, merged: boolean): string {
  if (t.prState === 'open' || t.prState === 'draft') return 'A follow-up session starts on the pull request’s branch.'
  if (merged && t.undoneCommit === '') return 'This work is merged, so a new task is queued for the changes.'
  if (t.undoneCommit !== '') return 'The task is queued again, starting from the current branch.'
  return 'The task is queued again and continues on its own branch.'
}

export function sentText(how: string, taskNumber: string): string {
  switch (how) {
    case 'new_task':
      return `Queued as ${taskNumber}`
    case 'follow_up':
      return `Follow-up ${taskNumber} started`
    default:
      return `${taskNumber} is back in the queue`
  }
}
