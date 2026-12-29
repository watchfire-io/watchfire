import type { InboxProject } from '../../generated/watchfire_pb'
import { headline, runTitle } from '../../lib/inbox-home'
import { relativeTime, timestampToMs } from '../../lib/relative-time'
import { formatTaskNumber } from '../../lib/utils'
import { useAppStore } from '../../stores/app-store'
import { Block, Dot, NextSteps, WhatArrives } from '../Home/blocks'

interface Props {
  project: InboxProject | undefined
  needsYou: number
  toReview: number
  /** Projects with an agent that waits for an answer. */
  busy: ReadonlySet<string>
  /** No result has ever come in: say what will. */
  isNew: boolean
}

/** v12 — how a project stands and what could be done next, when no result is open. */
export function InboxHome({ project, needsYou, toReview, busy, isNew }: Props) {
  const requestFocus = useAppStore((s) => s.requestFocus)
  const running = project?.running ?? []

  return (
    <div className="flex-1 min-w-0 overflow-y-auto px-6 py-5">
      <div className="max-w-2xl mx-auto space-y-8">
        <div>
          <h2 className="font-heading text-2xl font-semibold leading-tight">{headline(needsYou, toReview)}</h2>
          {needsYou + toReview === 0 && !isNew && running.length > 0 && (
            <p className="mt-1 text-sm text-[var(--wf-text-muted)]">Results arrive here as the agents finish.</p>
          )}
        </div>

        {project && running.length > 0 && (
          <Block title="At work now">
            {running.map((run) => {
              const since = timestampToMs(run.startedAt)
              return (
                <button
                  key={`${run.sessionId}/${run.taskNumber}`}
                  type="button"
                  onClick={() => requestFocus({ projectId: project.projectId, target: 'main', sessionId: run.sessionId || undefined })}
                  className="w-full text-left flex items-center gap-3 px-4 py-2.5 hover:bg-[var(--wf-bg-elevated)]"
                >
                  <Dot color={project.color} />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-sm">{runTitle(run)}</span>
                    <span className="block text-xs text-[var(--wf-text-muted)]">
                      {[run.taskNumber > 0 ? formatTaskNumber(run.taskNumber) : '', run.checking ? 'being checked' : ''].filter(Boolean).join(', ')}
                    </span>
                  </span>
                  {since !== null && (
                    <span className="shrink-0 text-xs text-[var(--wf-text-muted)] tabular-nums">{relativeTime(since).replace(' ago', '')}</span>
                  )}
                </button>
              )
            })}
          </Block>
        )}

        {project && <NextSteps projects={[project]} busy={busy} single />}
        {isNew && <WhatArrives />}
      </div>
    </div>
  )
}
