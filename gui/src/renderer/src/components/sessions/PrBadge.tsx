import { GitMerge, GitPullRequest, GitPullRequestClosed, GitPullRequestDraft } from 'lucide-react'
import type { Task } from '../../generated/watchfire_pb'
import { cn } from '../../lib/utils'
import { prBadge, type IndicatorTone, type PrTone } from '../../lib/pull-requests'

const TONE_CLASS: Record<PrTone, string> = {
  open: 'bg-emerald-900/30 text-emerald-400 hover:text-emerald-300',
  draft: 'bg-[var(--wf-bg-elevated)] text-[var(--wf-text-secondary)] hover:text-[var(--wf-text-primary)]',
  merged: 'bg-purple-900/40 text-purple-300 hover:text-purple-200',
  closed: 'bg-[var(--wf-bg-elevated)] text-[var(--wf-text-muted)] hover:text-[var(--wf-text-secondary)]'
}

const TONE_ICON: Record<PrTone, typeof GitPullRequest> = {
  open: GitPullRequest,
  draft: GitPullRequestDraft,
  merged: GitMerge,
  closed: GitPullRequestClosed
}

const INDICATOR_CLASS: Record<IndicatorTone, string> = {
  good: 'text-emerald-400',
  bad: 'text-red-400',
  pending: 'text-amber-400'
}

/**
 * v11 — pull request status for a task: "PR #77" linking to the PR, coloured
 * by state, with a compact checks glyph (✓ / ✗ / ●) and a review marker. The
 * tooltip spells all of it out. Renders nothing for a task without a PR
 * state — the caller then keeps the plain "PR" link badge.
 */
export function PrBadge({ task, className }: { task: Task; className?: string }) {
  const info = prBadge(task)
  if (!info) return null
  const Icon = TONE_ICON[info.tone]
  const body = (
    <>
      <Icon size={10} className="shrink-0" />
      <span>{info.label}</span>
      {info.checks && (
        <span className={cn('font-bold leading-none', INDICATOR_CLASS[info.checks.tone])} aria-label={info.checks.text}>
          {info.checks.symbol}
        </span>
      )}
      {info.review && (
        <span
          className={cn('normal-case tracking-normal font-medium', INDICATOR_CLASS[info.review.tone])}
          aria-label={info.review.text}
        >
          {info.review.tone === 'good' ? 'approved' : 'changes'}
        </span>
      )}
    </>
  )
  const classes = cn(
    'shrink-0 inline-flex items-center gap-1 px-1.5 py-0.5 rounded-full text-[10px] font-medium uppercase tracking-wider transition-colors',
    TONE_CLASS[info.tone],
    className
  )
  if (!task.prUrl) {
    return (
      <span title={info.tooltip} className={classes}>
        {body}
      </span>
    )
  }
  return (
    <a
      href={task.prUrl}
      target="_blank"
      rel="noreferrer"
      onClick={(e) => e.stopPropagation()}
      title={info.tooltip}
      className={classes}
    >
      {body}
    </a>
  )
}
