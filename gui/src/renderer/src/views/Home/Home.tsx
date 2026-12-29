import { useMemo, useState } from 'react'
import { CheckCheck } from 'lucide-react'
import type { InboxProject } from '../../generated/watchfire_pb'
import { useFleetPoll } from '../../hooks/useFleetPoll'
import { useGlobalInsights } from '../../hooks/useGlobalInsights'
import { summaryCounts } from '../../lib/dashboard-summary'
import { headline } from '../../lib/inbox-home'
import { churnByProjectId, readSavedWindow, saveWindow, type InsightsWindow } from '../../lib/insights-rollup'
import { useSessionsSupported } from '../../stores/daemon-store'
import { useProjectsStore } from '../../stores/projects-store'
import { useSessionsStore } from '../../stores/sessions-store'
import { useTasksStore } from '../../stores/tasks-store'
import { InsightsRollupCard } from '../Dashboard/InsightsRollupCard'
import { ProjectsSection } from '../Dashboard/ProjectsSection'
import { SessionsPanel } from '../Dashboard/SessionsPanel'
import { Block, NextSteps, WhatArrives } from './blocks'

const SHOWN = 5

interface Props {
  /** Inbox rows, ready to show: what needs the user first, then results. */
  needsYou: React.ReactNode[]
  toReview: React.ReactNode[]
  /** Opens the newest result that was dealt with; absent when there is none. */
  onEarlier?: () => void
  onReviewAll: () => void
  standing: InboxProject[]
  busy: ReadonlySet<string>
  /** Why the Inbox cannot be shown, or that it is being read. */
  inboxNote?: string
}

/** v12 — everything about all projects on one page. */
export function Home({ needsYou, toReview, onEarlier, onReviewAll, standing, busy, inboxNote }: Props) {
  const [all, setAll] = useState(false)
  const [range, setRange] = useState<InsightsWindow>(readSavedWindow)
  // One query for the numbers and for what each project shipped.
  const { insights, loading, error } = useGlobalInsights(range)
  const churn = useMemo(() => churnByProjectId(insights), [insights])
  useFleetPoll()

  const waiting = [...needsYou, ...toReview]
  const isNew = inboxNote === undefined && waiting.length === 0 && onEarlier === undefined
  const cell = 'flex-1 basis-[380px] min-w-0 empty:hidden'
  const earlier = onEarlier && (
    <button type="button" onClick={onEarlier} className="text-xs text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]">
      Earlier results
    </button>
  )

  return (
    <div className="flex-1 min-w-0 overflow-y-auto px-6 pb-8">
      <div className="max-w-6xl mx-auto space-y-7">
        <div className="flex items-end justify-between gap-4">
          <div>
            <h2 className="font-heading text-2xl font-semibold leading-tight">
              {inboxNote === undefined ? headline(needsYou.length, toReview.length) : 'Home'}
            </h2>
            <Activity />
          </div>
          {waiting.length === 0 && earlier}
        </div>

        {inboxNote !== undefined && <p className="text-sm text-[var(--wf-text-secondary)]">{inboxNote}</p>}

        <div className="flex flex-wrap items-start gap-6 empty:hidden">
          {waiting.length > 0 ? (
            <>
              <div className={cell}>
                <Block
                  title="Inbox"
                  count={waiting.length}
                  action={
                    <span className="flex items-center gap-4">
                      {toReview.length > 1 && (
                        <button
                          type="button"
                          onClick={onReviewAll}
                          className="inline-flex items-center gap-1 text-xs text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]"
                        >
                          <CheckCheck size={12} /> Mark all reviewed
                        </button>
                      )}
                      {earlier}
                    </span>
                  }
                >
                  {all ? waiting : waiting.slice(0, SHOWN)}
                  {waiting.length > SHOWN && (
                    <button
                      type="button"
                      aria-expanded={all}
                      onClick={() => setAll(!all)}
                      className="w-full px-4 py-2 text-left text-xs text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]"
                    >
                      {all ? 'Show fewer' : `Show ${waiting.length - SHOWN} more`}
                    </button>
                  )}
                </Block>
              </div>
              <div className={`${cell} space-y-6`}>
                <SessionsPanel withAsking={inboxNote !== undefined} />
                <NextSteps projects={standing} busy={busy} />
              </div>
            </>
          ) : (
            <>
              <div className={cell}>
                <SessionsPanel withAsking={inboxNote !== undefined} />
              </div>
              <div className={cell}>
                <NextSteps projects={standing} busy={busy} />
              </div>
              {isNew && (
                <div className={cell}>
                  <WhatArrives />
                </div>
              )}
            </>
          )}
        </div>

        <InsightsRollupCard
          insights={insights}
          loading={loading}
          error={error}
          window={range}
          onWindowChange={(next) => {
            setRange(next)
            saveWindow(next)
          }}
        />

        <ProjectsSection churnByProject={churn} />
      </div>
    </div>
  )
}

/** "2 projects at work, 5 tasks done today" */
function Activity() {
  const projects = useProjectsStore((s) => s.projects)
  const agentStatuses = useProjectsStore((s) => s.agentStatuses)
  const tasks = useTasksStore((s) => s.tasks)
  const supported = useSessionsSupported()
  const sessions = useSessionsStore((s) => s.all)
  const { working, doneToday } = useMemo(
    () => summaryCounts(projects, tasks, agentStatuses, supported ? sessions : [], []),
    [projects, tasks, agentStatuses, supported, sessions]
  )
  const n = (count: number, one: string): string => `${count} ${one}${count === 1 ? '' : 's'}`
  return (
    <p role="status" className="mt-1 text-sm text-[var(--wf-text-muted)] tabular-nums">
      {working === 0 ? 'No agent at work' : `${n(working, 'project')} at work`}, {n(doneToday, 'task')} done today
    </p>
  )
}
