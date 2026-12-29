import { CheckCheck } from 'lucide-react'
import type { InboxProject } from '../../generated/watchfire_pb'
import { headline } from '../../lib/inbox-home'
import { Block, NextSteps, WhatArrives } from '../Home/blocks'

interface Props {
  /** Rows, ready to show: what needs the user, and results to look at. */
  needsYou: React.ReactNode[]
  toReview: React.ReactNode[]
  /** Opens the newest result that was dealt with; absent when there is none. */
  onEarlier?: () => void
  onReviewAll: () => void
  standing: InboxProject[]
  busy: ReadonlySet<string>
  /** Why the Inbox cannot be shown, or that it is being read. */
  note?: string
}

/** v12 — what asks for the user's attention in all projects, when no result is open. */
export function InboxPage({ needsYou, toReview, onEarlier, onReviewAll, standing, busy, note }: Props) {
  const empty = needsYou.length + toReview.length === 0
  const action = 'inline-flex items-center gap-1 text-xs text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]'
  return (
    <div className="flex-1 min-w-0 overflow-y-auto px-6 pb-8">
      <div className="max-w-3xl mx-auto space-y-7">
        <div className="flex items-end justify-between gap-4">
          <h2 className="font-heading text-2xl font-semibold leading-tight">
            {note === undefined ? headline(needsYou.length, toReview.length) : 'Inbox'}
          </h2>
          {onEarlier && (
            <button type="button" onClick={onEarlier} className={action}>
              Earlier results
            </button>
          )}
        </div>
        {note !== undefined && <p className="text-sm text-[var(--wf-text-secondary)]">{note}</p>}
        {needsYou.length > 0 && (
          <Block title="Needs you" count={needsYou.length}>
            {needsYou}
          </Block>
        )}
        {toReview.length > 0 && (
          <Block
            title="To review"
            count={toReview.length}
            action={
              toReview.length > 1 && (
                <button type="button" onClick={onReviewAll} className={action}>
                  <CheckCheck size={12} /> Mark all reviewed
                </button>
              )
            }
          >
            {toReview}
          </Block>
        )}
        <NextSteps projects={standing} busy={busy} />
        {note === undefined && empty && !onEarlier && <WhatArrives />}
      </div>
    </div>
  )
}
