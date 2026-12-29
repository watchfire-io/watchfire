import { useEffect, useMemo } from 'react'
import { StatusDot } from '../../components/StatusDot'
import { WildfirePhaseBadge } from '../../components/WildfirePhaseBadge'
import type { Session } from '../../generated/watchfire_pb'
import { useAgentScreen } from '../../hooks/useAgentPreview'
import { relativeTime, timestampToMs } from '../../lib/relative-time'
import { notableState, runningByAttention, runningDetail, sessionRowKey, sessionStateLabel, sessionTitle, workspaceLabel } from '../../lib/sessions'
import { cn, formatTaskNumber } from '../../lib/utils'
import { useAgentsStore } from '../../stores/agents-store'
import { useAppStore } from '../../stores/app-store'
import { useDaemonStore, useSessionsSupported } from '../../stores/daemon-store'
import { useSessionsStore } from '../../stores/sessions-store'

/** v12 — every running agent in all projects, and the end of its screen. */
export function SessionsPage() {
  const supported = useSessionsSupported()
  const daemonKnown = useDaemonStore((s) => s.apiLevel !== null)
  const all = useSessionsStore((s) => s.all)
  const rows = useMemo(() => (supported ? runningByAttention(all) : []), [supported, all])
  const waiting = rows.filter((s) => notableState(s) !== '').length

  // Display names ("Claude Code"), same as the project view shows.
  const ensureAgentsLoaded = useAgentsStore((s) => s.ensureLoaded)
  useEffect(() => {
    if (rows.length > 0) void ensureAgentsLoaded()
  }, [rows.length, ensureAgentsLoaded])

  return (
    <div className="flex-1 min-w-0 overflow-y-auto px-6 pb-8">
      <div className="max-w-6xl mx-auto space-y-6">
        <div>
          <h2 className="font-heading text-2xl font-semibold leading-tight">Sessions</h2>
          <p role="status" className="mt-1 text-sm text-[var(--wf-text-muted)] tabular-nums">
            {daemonKnown && !supported
              ? 'The Watchfire daemon that is running is older than this app. Quit it from the menu bar and open the app again.'
              : rows.length === 0
                ? 'No agent is running. Start one from a project, or run its ready tasks from the Inbox.'
                : `${rows.length - waiting} at work${waiting > 0 ? `, ${waiting} waiting for you` : ''}`}
          </p>
        </div>
        <ul className="grid grid-cols-1 lg:grid-cols-2 gap-4">
          {rows.map((s) => (
            // An agent that was started again has a new screen to follow.
            <li key={`${s.projectId}:${sessionRowKey(s)}:${s.startedAt?.seconds ?? ''}`} className="min-w-0">
              <SessionCard session={s} />
            </li>
          ))}
        </ul>
      </div>
    </div>
  )
}

function SessionCard({ session: s }: { session: Session }) {
  const requestFocus = useAppStore((st) => st.requestFocus)
  const agents = useAgentsStore((st) => st.agents)
  const screen = useAgentScreen(s.projectId, s.sessionId)
  const since = timestampToMs(s.startedAt)
  const notable = notableState(s) !== ''
  return (
    <button
      type="button"
      title="Open this session"
      onClick={() => requestFocus({ projectId: s.projectId, target: 'main', sessionId: s.sessionId || undefined })}
      className={cn(
        'w-full overflow-hidden rounded-[var(--wf-radius-lg)] border bg-[var(--wf-bg-secondary)] text-left transition-colors hover:border-[var(--wf-fire)]',
        s.state === 'needs_input' ? 'border-[var(--wf-warning)]' : 'border-[var(--wf-border)]'
      )}
    >
      <span className="flex items-center gap-3 px-4 py-3">
        <StatusDot color={s.projectColor || '#e07040'} pulsing={!notable} size="sm" />
        <span className="flex-1 min-w-0">
          <span className="block truncate text-sm font-medium">
            {s.projectName}
            <span className="font-normal text-[var(--wf-text-secondary)]"> · {sessionTitle(s)}</span>
          </span>
          <span className="block truncate text-xs text-[var(--wf-text-muted)]">
            {[s.taskNumber > 0 ? formatTaskNumber(s.taskNumber) : '', runningDetail(s, agents), workspaceLabel(s)].filter(Boolean).join(' · ')}
          </span>
        </span>
        {s.mode === 'wildfire' && <WildfirePhaseBadge phase={s.wildfirePhase} compact />}
        <span className="shrink-0 text-right text-xs">
          <span className={cn('block', notable ? 'font-medium text-[var(--wf-warning)]' : 'text-[var(--wf-success)]')}>
            {sessionStateLabel(s.state, s.activity)}
          </span>
          {since !== null && <span className="block text-[var(--wf-text-muted)] tabular-nums">{relativeTime(since).replace(' ago', '')}</span>}
        </span>
      </span>
      <span
        aria-hidden="true"
        className="flex h-44 flex-col justify-end overflow-hidden border-t border-[var(--wf-border)] bg-[var(--wf-bg-primary)] px-4 py-2 font-mono text-[10px] leading-[13px] text-[var(--wf-text-muted)]"
      >
        <span className="block whitespace-pre">{screen || 'Nothing on its screen yet'}</span>
      </span>
    </button>
  )
}
