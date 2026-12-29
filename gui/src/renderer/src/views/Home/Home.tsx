import { useMemo } from 'react'
import { useFleetPoll } from '../../hooks/useFleetPoll'
import { useSavedInsights } from '../../hooks/useSavedInsights'
import { summaryCounts } from '../../lib/dashboard-summary'
import { headline } from '../../lib/inbox-home'
import { churnByProjectId } from '../../lib/insights-rollup'
import { cn } from '../../lib/utils'
import { useAppStore } from '../../stores/app-store'
import { useSessionsSupported } from '../../stores/daemon-store'
import { useInboxStore } from '../../stores/inbox-store'
import { useProjectsStore } from '../../stores/projects-store'
import { useSessionsStore } from '../../stores/sessions-store'
import { useTasksStore } from '../../stores/tasks-store'
import { InsightsRollupCard } from '../Dashboard/InsightsRollupCard'
import { ProjectsSection } from '../Dashboard/ProjectsSection'
import { AwayNote } from '../Inbox/AwayNote'
import { FirstRun } from '../Inbox/FirstRun'

/** v12 — where the app opens: how active the projects are, and the projects. */
export function Home() {
  const none = useProjectsStore((s) => s.projects.length === 0 && !s.loading)
  return none ? <FirstRun /> : <Overview />
}

function Overview() {
  // One query for the numbers and for what each project shipped.
  const saved = useSavedInsights()
  const churn = useMemo(() => churnByProjectId(saved.insights), [saved.insights])
  useFleetPoll()

  return (
    <div className="flex-1 min-w-0 overflow-y-auto px-6 pb-8">
      <div className="max-w-6xl mx-auto space-y-7">
        <div>
          <h2 className="font-heading text-2xl font-semibold leading-tight">Home</h2>
          <Status />
        </div>
        <AwayNote />
        <InsightsRollupCard {...saved} />
        <ProjectsSection churnByProject={churn} />
      </div>
    </div>
  )
}

/** "1 thing needs you · 2 projects at work · 5 tasks done today" */
function Status() {
  const setView = useAppStore((s) => s.setView)
  const inbox = useInboxStore((s) => s.items)
  const projects = useProjectsStore((s) => s.projects)
  const agentStatuses = useProjectsStore((s) => s.agentStatuses)
  const tasks = useTasksStore((s) => s.tasks)
  const supported = useSessionsSupported()
  const sessions = useSessionsStore((s) => s.all)
  const { working, doneToday } = useMemo(
    () => summaryCounts(projects, tasks, agentStatuses, supported ? sessions : [], []),
    [projects, tasks, agentStatuses, supported, sessions]
  )
  const needsYou = inbox.filter((it) => it.needsYou).length
  const n = (count: number, one: string): string => `${count} ${one}${count === 1 ? '' : 's'}`
  const link = 'hover:text-[var(--wf-text-primary)] hover:underline'
  return (
    <p className="mt-1 flex flex-wrap items-center gap-x-2 text-sm text-[var(--wf-text-muted)] tabular-nums">
      {inbox.length > 0 && (
        <>
          <button type="button" onClick={() => setView('inbox')} className={cn(link, needsYou > 0 && 'font-medium text-[var(--wf-warning)]')}>
            {headline(needsYou, inbox.length - needsYou)}
          </button>
          <span aria-hidden="true">·</span>
        </>
      )}
      <button type="button" onClick={() => setView('sessions')} className={link}>
        {working === 0 ? 'No agent at work' : `${n(working, 'project')} at work`}
      </button>
      <span aria-hidden="true">·</span>
      <span>{n(doneToday, 'task')} done today</span>
    </p>
  )
}
