import { useEffect, useState } from 'react'
import type { Session } from '../../../generated/watchfire_pb'
import { useSessionsStore } from '../../../stores/sessions-store'
import { useAgentsStore } from '../../../stores/agents-store'
import { useSessionsSupported } from '../../../stores/daemon-store'
import { useTasksStore } from '../../../stores/tasks-store'
import { followUpLabel } from '../../../lib/pull-requests'
import { useToast } from '../../../components/ui/Toast'
import { FinishModal } from '../../../components/sessions/FinishModal'
import { NewSessionButton } from './NewSessionModal'
import { cn, formatTaskNumber } from '../../../lib/utils'
import {
  sessionActions,
  sessionRowKey,
  sessionStateLabel,
  sessionTitle,
  visibleSessions
} from '../../../lib/sessions'
import { daemonErrorText, waitingFinishText } from '../../../lib/finish-actions'

const EMPTY: Session[] = []

interface Props {
  projectId: string
}

function stateDot(state: string): { color: string; pulsing: boolean } {
  switch (state) {
    case 'needs_input':
      return { color: 'var(--wf-warning)', pulsing: true }
    case 'running':
      return { color: 'var(--color-fire-500)', pulsing: true }
    default:
      return { color: 'var(--wf-success)', pulsing: false }
  }
}

/**
 * v11 — the "Sessions" group at the top of the Tasks tab: every unit of work
 * in progress in this project (running agents, and finished work waiting for
 * a finish choice). The primary agent is omitted while it idles in plain
 * chat. Renders nothing when there are no rows — the "New session" entry
 * point then lives next to the mode controls only.
 */
export function SessionsGroup({ projectId }: Props) {
  const supported = useSessionsSupported()
  const sessions = useSessionsStore((s) => s.byProject[projectId] ?? EMPTY)
  const attachedId = useSessionsStore((s) => s.attached[projectId] ?? '')
  const finishTarget = useSessionsStore((s) => s.finishTarget[projectId] ?? 0)
  const attach = useSessionsStore((s) => s.attach)
  const selectFinish = useSessionsStore((s) => s.selectFinish)
  const stopSession = useSessionsStore((s) => s.stopSession)
  const resumeSession = useSessionsStore((s) => s.resumeSession)
  // The tasks behind the rows — a follow-up session's task names the task
  // (and so the pull request) it follows up on.
  const tasks = useTasksStore((s) => s.tasks[projectId])
  const agents = useAgentsStore((s) => s.agents)
  const ensureAgentsLoaded = useAgentsStore((s) => s.ensureLoaded)
  const { toast } = useToast()
  const [finishing, setFinishing] = useState<Session | null>(null)
  const [busyKey, setBusyKey] = useState<string | null>(null)

  const rows = supported ? visibleSessions(sessions) : EMPTY

  useEffect(() => {
    if (rows.length > 0) ensureAgentsLoaded()
  }, [rows.length, ensureAgentsLoaded])

  // Kept mounted even when the group itself is hidden: finishing the last
  // row empties the list, and the modal is where the result (PR link) shows.
  const finishModal = finishing && (
    <FinishModal
      open
      onClose={() => setFinishing(null)}
      projectId={projectId}
      taskNumber={finishing.taskNumber}
      title={sessionTitle(finishing)}
      branch={finishing.branch}
      finishError={
        sessions.find((x) => x.taskNumber === finishing.taskNumber)?.finishError ??
        finishing.finishError
      }
      running={finishing.isRunning}
    />
  )

  if (rows.length === 0) return finishModal || null

  const agentLabel = (name: string): string =>
    agents.find((a) => a.name === name)?.displayName || name

  const guarded = async (key: string, fn: () => Promise<unknown>) => {
    setBusyKey(key)
    try {
      await fn()
    } catch (err) {
      toast(daemonErrorText(err), 'error')
    } finally {
      setBusyKey(null)
    }
  }

  return (
    <div>
      <div className="flex items-center gap-2 mb-2">
        <span className="w-2 h-2 rounded-full bg-fire-500" />
        <span className="text-xs font-semibold uppercase tracking-wider text-[var(--wf-text-muted)]">
          Sessions
        </span>
        <span className="text-xs text-[var(--wf-text-muted)]">{rows.length}</span>
        <NewSessionButton projectId={projectId} className="ml-auto" />
      </div>
      <div className="space-y-1">
        {rows.map((s) => {
          const key = sessionRowKey(s)
          const actions = sessionActions(s)
          const dot = stateDot(s.state)
          const isAttached = s.isRunning && s.sessionId === attachedId
          const isSelected = !s.isRunning && s.taskNumber > 0 && s.taskNumber === finishTarget
          const busy = busyKey === key
          const followUp =
            s.taskNumber > 0
              ? followUpLabel(tasks?.find((t) => t.taskNumber === s.taskNumber))
              : ''
          const detail = s.isRunning
            ? [
                s.state === 'needs_input' ? sessionStateLabel(s.state) : '',
                s.agent ? agentLabel(s.agent) : '',
                s.slot > 0 ? `slot ${s.slot}` : ''
              ]
                .filter(Boolean)
                .join(' · ')
            : waitingFinishText(s.finishAction)
          return (
            <div
              key={key}
              onClick={() => {
                if (s.isRunning) attach(projectId, s.sessionId)
                else if (s.taskNumber > 0) selectFinish(projectId, s.taskNumber)
              }}
              title={
                s.isRunning
                  ? 'Show this session in the terminal'
                  : 'Show the finish actions for this work'
              }
              className={cn(
                'group flex items-center gap-2 px-3 py-2 rounded-[var(--wf-radius-md)] transition-colors cursor-pointer',
                'hover:bg-[var(--wf-bg-elevated)]',
                (isAttached || isSelected) && 'bg-fire-500/5 border border-fire-500/20'
              )}
            >
              <span
                title={sessionStateLabel(s.state)}
                aria-label={sessionStateLabel(s.state)}
                className={cn('w-2 h-2 rounded-full shrink-0', dot.pulsing && 'animate-pulse')}
                style={{ backgroundColor: dot.color }}
              />
              {s.taskNumber > 0 && (
                <span className="text-xs font-mono text-[var(--wf-text-muted)] shrink-0">
                  {formatTaskNumber(s.taskNumber)}
                </span>
              )}
              <span className="flex-1 min-w-0 text-sm truncate">
                {sessionTitle(s)}
                {followUp !== '' && (
                  <span className="ml-2 text-[11px] text-[var(--wf-text-muted)]">{followUp}</span>
                )}
              </span>
              <span
                className={cn(
                  'shrink-0 max-w-[40%] truncate text-[11px]',
                  s.state === 'needs_input' ? 'text-[var(--wf-warning)]' : 'text-[var(--wf-text-muted)]'
                )}
                title={s.finishError || detail}
              >
                {s.finishError ? <span className="text-red-400">Finish failed</span> : detail}
              </span>
              <div className="flex items-center gap-0.5 shrink-0" onClick={(e) => e.stopPropagation()}>
                {actions.attach && !isAttached && (
                  <RowButton onClick={() => attach(projectId, s.sessionId)} title="Show this session in the terminal">
                    Attach
                  </RowButton>
                )}
                {actions.attach && isAttached && (
                  <span className="px-1.5 py-0.5 text-[11px] font-medium text-fire-400">Attached</span>
                )}
                {actions.resume && (
                  <RowButton
                    disabled={busy}
                    onClick={() => guarded(key, () => resumeSession(projectId, s.taskNumber))}
                    title="Start the agent again in this session's worktree"
                  >
                    Resume
                  </RowButton>
                )}
                {actions.finish && (
                  <RowButton onClick={() => setFinishing(s)} title="Choose what happens to this work">
                    Finish…
                  </RowButton>
                )}
                {actions.stop && (
                  <RowButton
                    danger
                    disabled={busy}
                    onClick={() => guarded(key, () => stopSession(projectId, s.sessionId))}
                    title="Stop this session's agent (its worktree and branch are kept)"
                  >
                    Stop
                  </RowButton>
                )}
              </div>
            </div>
          )
        })}
      </div>

      {finishModal}
    </div>
  )
}

function RowButton({
  children,
  onClick,
  title,
  danger,
  disabled
}: {
  children: React.ReactNode
  onClick: () => void
  title?: string
  danger?: boolean
  disabled?: boolean
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      title={title}
      disabled={disabled}
      className={cn(
        'px-1.5 py-0.5 text-[11px] font-medium rounded-[var(--wf-radius-sm)] transition-colors disabled:opacity-50 disabled:pointer-events-none',
        danger
          ? 'text-red-400 hover:bg-red-900/20'
          : 'text-[var(--wf-text-secondary)] hover:bg-[var(--wf-bg-primary)] hover:text-[var(--wf-text-primary)]'
      )}
    >
      {children}
    </button>
  )
}
