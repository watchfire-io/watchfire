// v11 — pull request status on tasks, and follow-up sessions on a PR.
// Pure label / tooltip / tone logic for the PR badge, the Follow up action,
// the Refresh PRs button and the needs-attention label.
//
// Every field read here is empty/0/false on a task with no PR and on any
// task served by a pre-v11 daemon, so all of it stays invisible there.

export interface PrTaskLike {
  prUrl?: string
  /** '' | 'open' | 'draft' | 'merged' | 'closed' */
  prState?: string
  /** '' | 'pending' | 'passing' | 'failing' */
  prChecks?: string
  /** '' | 'approved' | 'changes_requested' */
  prReview?: string
  prNumber?: number
  prNeedsAttention?: boolean
  prCheckedAt?: { seconds: bigint | number; nanos?: number }
  followUpOf?: number
  deletedAt?: unknown
}

export type PrTone = 'open' | 'draft' | 'merged' | 'closed'
export type IndicatorTone = 'good' | 'bad' | 'pending'

export interface PrIndicator {
  /** Compact glyph: ✓ / ✗ / ● */
  symbol: string
  /** Spelled out for the tooltip: "checks failing", "changes requested". */
  text: string
  tone: IndicatorTone
}

export interface PrBadgeInfo {
  /** "PR #77", or "PR" when the number is not known. */
  label: string
  tone: PrTone
  stateLabel: string
  checks: PrIndicator | null
  review: PrIndicator | null
  /** e.g. "Open · checks failing · changes requested · checked 3m ago" */
  tooltip: string
}

function prTone(state: string): PrTone | null {
  switch (state) {
    case 'open':
    case 'draft':
    case 'merged':
    case 'closed':
      return state
    default:
      return null
  }
}

export function prStateLabel(state: string | undefined): string {
  switch (state) {
    case 'open':
      return 'Open'
    case 'draft':
      return 'Draft'
    case 'merged':
      return 'Merged'
    case 'closed':
      return 'Closed'
    default:
      return ''
  }
}

export function prChecksIndicator(checks: string | undefined): PrIndicator | null {
  switch (checks) {
    case 'passing':
      return { symbol: '✓', text: 'checks passing', tone: 'good' }
    case 'failing':
      return { symbol: '✗', text: 'checks failing', tone: 'bad' }
    case 'pending':
      return { symbol: '●', text: 'checks pending', tone: 'pending' }
    default:
      return null
  }
}

export function prReviewIndicator(review: string | undefined): PrIndicator | null {
  switch (review) {
    case 'approved':
      return { symbol: '✓', text: 'approved', tone: 'good' }
    case 'changes_requested':
      return { symbol: '✗', text: 'changes requested', tone: 'bad' }
    default:
      return null
  }
}

/** "checked <1m ago" / "checked 3m ago" / "checked 2h ago" / "checked 4d ago". */
export function checkedAgo(
  checkedAt: { seconds: bigint | number; nanos?: number } | undefined,
  now: number = Date.now()
): string {
  if (!checkedAt) return ''
  const ms = Number(checkedAt.seconds) * 1000
  if (!Number.isFinite(ms) || ms <= 0) return ''
  const sec = Math.max(0, Math.floor((now - ms) / 1000))
  if (sec < 60) return 'checked <1m ago'
  const min = Math.floor(sec / 60)
  if (min < 60) return `checked ${min}m ago`
  const hours = Math.floor(min / 60)
  if (hours < 24) return `checked ${hours}h ago`
  return `checked ${Math.floor(hours / 24)}d ago`
}

/**
 * Everything the PR badge renders, or null when the task has no PR state
 * (then the plain "PR" link badge — or nothing — is shown, as before).
 * Checks and review only mean something while the PR is open or a draft.
 */
export function prBadge(task: PrTaskLike, now: number = Date.now()): PrBadgeInfo | null {
  const tone = prTone((task.prState ?? '').trim())
  if (!tone) return null
  const live = tone === 'open' || tone === 'draft'
  const checks = live ? prChecksIndicator(task.prChecks) : null
  const review = live ? prReviewIndicator(task.prReview) : null
  const stateLabel = prStateLabel(tone)
  const number = task.prNumber ?? 0
  const tooltip = [stateLabel, checks?.text, review?.text, checkedAgo(task.prCheckedAt, now)]
    .filter(Boolean)
    .join(' · ')
  return {
    label: number > 0 ? `PR #${number}` : 'PR',
    tone,
    stateLabel,
    checks,
    review,
    tooltip
  }
}

/** A PR that is still in play: open or draft. */
export function hasActivePr(task: PrTaskLike): boolean {
  const state = (task.prState ?? '').trim()
  return !task.deletedAt && (state === 'open' || state === 'draft')
}

/** Follow up is offered on a task whose PR is open or a draft (v11 daemon only). */
export function canFollowUp(task: PrTaskLike, sessionsSupported: boolean): boolean {
  return sessionsSupported && hasActivePr(task)
}

/** The Follow up action is prominent when the PR needs attention. */
export function followUpProminent(task: PrTaskLike, sessionsSupported: boolean): boolean {
  return canFollowUp(task, sessionsSupported) && task.prNeedsAttention === true
}

/** Refresh PRs shows only when the project has at least one open/draft PR. */
export function projectHasActivePr(tasks: PrTaskLike[] | undefined, sessionsSupported: boolean): boolean {
  return sessionsSupported && (tasks ?? []).some(hasActivePr)
}

/**
 * Needs-attention label for a PR: "Checks failing", "Changes requested", or
 * both. Falls back to a generic label if the daemon flagged the PR without
 * either detail being set.
 */
export function prAttentionLabel(task: PrTaskLike): string {
  const parts: string[] = []
  if (task.prChecks === 'failing') parts.push('Checks failing')
  if (task.prReview === 'changes_requested') parts.push('Changes requested')
  if (parts.length === 0) return 'PR needs attention'
  return parts.length === 1 ? parts[0] : `${parts[0]} · ${parts[1].toLowerCase()}`
}

/** True for a session task that follows up on another task's PR. */
export function isFollowUp(task: PrTaskLike | undefined): boolean {
  return !!task && (task.followUpOf ?? 0) > 0
}

/** "follow-up to #0007" for a Sessions row, '' when it is not a follow-up. */
export function followUpLabel(task: PrTaskLike | undefined): string {
  if (!isFollowUp(task)) return ''
  return `follow-up to #${String(task?.followUpOf).padStart(4, '0')}`
}

/** The finish action a follow-up highlights: pushing updates the PR. */
export const FOLLOW_UP_PRIMARY_ACTION = 'push'
export const FOLLOW_UP_FINISH_HINT = 'Pushing updates the pull request'
export const FOLLOW_UP_PROMPT_HINT =
  'Optional — the failing checks and review comments are added automatically'
