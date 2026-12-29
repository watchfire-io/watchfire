import { useEffect, useMemo } from 'react'
import { useFresh } from '../../hooks/useFresh'
import { useAppStore } from '../../stores/app-store'
import { useSessionsStore } from '../../stores/sessions-store'
import { useSessionsSupported } from '../../stores/daemon-store'
import { useProjectsStore } from '../../stores/projects-store'
import { StatusDot } from '../../components/StatusDot'
import { cn, formatTaskNumber } from '../../lib/utils'
import { useAgentsStore } from '../../stores/agents-store'
import { Block } from '../Home/blocks'
import {
  notableState,
  runningDetail,
  runningVisibleSessions,
  sessionRowKey,
  sessionStateLabel,
  sessionTitle
} from '../../lib/sessions'

/**
 * Every session with an agent running, in all projects, needs-you first.
 * Primary agents idling in plain chat are left out, and so is finished work
 * waiting for a finish choice: that is in the Inbox. Renders nothing when
 * nothing is running, and against a daemon from before v11. Without
 * `withAsking` it leaves out agents with a question, which the Inbox lists.
 */
export function SessionsPanel({ withAsking = true }: { withAsking?: boolean }) {
  const supported = useSessionsSupported()
  const all = useSessionsStore((s) => s.all)
  const fetchAll = useSessionsStore((s) => s.fetchAll)
  const projects = useProjectsStore((s) => s.projects)
  const requestFocus = useAppStore((s) => s.requestFocus)

  useFresh(fetchAll, { topics: ['sessions', 'tasks'], every: 5000 }, supported)

  const agents = useAgentsStore((s) => s.agents)
  const ensureAgentsLoaded = useAgentsStore((s) => s.ensureLoaded)
  const rows = useMemo(
    () => (supported ? runningVisibleSessions(all) : []).filter((s) => withAsking || s.state !== 'needs_input'),
    [supported, all, withAsking]
  )

  // Display names ("Claude Code"), same as the project view shows.
  useEffect(() => {
    if (rows.length > 0) void ensureAgentsLoaded()
  }, [rows.length, ensureAgentsLoaded])

  if (rows.length === 0) return null

  return (
    <Block title="At work now" count={rows.length}>
      <ul className="divide-y divide-[var(--wf-border)] max-h-72 overflow-y-auto">
        {rows.map((s) => {
          const project = projects.find((p) => p.projectId === s.projectId)
          return (
            <li key={`${s.projectId}:${sessionRowKey(s)}`}>
              <button
                type="button"
                onClick={() => requestFocus({ projectId: s.projectId, target: 'main', sessionId: s.sessionId || undefined })}
                className="w-full flex items-center gap-3 px-4 py-2 text-left hover:bg-[var(--wf-bg-elevated)] transition-colors"
              >
                <StatusDot color={s.projectColor || project?.color || '#e07040'} pulsing size="sm" />
                <span className="flex-1 min-w-0">
                  <span className="block truncate text-sm">{sessionTitle(s)}</span>
                  <span className="block truncate text-xs text-[var(--wf-text-muted)]">
                    {[s.projectName || project?.name, s.taskNumber > 0 ? formatTaskNumber(s.taskNumber) : '', runningDetail(s, agents)]
                      .filter(Boolean)
                      .join(' · ')}
                  </span>
                </span>
                <span
                  className={cn('shrink-0 text-xs', notableState(s) ? 'font-medium text-[var(--wf-warning)]' : 'text-[var(--wf-text-muted)]')}
                >
                  {sessionStateLabel(s.state, s.activity)}
                </span>
              </button>
            </li>
          )
        })}
      </ul>
    </Block>
  )
}
