import { useRef, useEffect } from 'react'
import { ArrowLeft, ExternalLink, Play, X } from 'lucide-react'
import type { Session } from '../../../generated/watchfire_pb'
import { useAgentStore } from '../../../stores/agent-store'
import { useSessionsStore } from '../../../stores/sessions-store'
import { useSessionsSupported } from '../../../stores/daemon-store'
import { useAgentsStore } from '../../../stores/agents-store'
import { useAgentTerminal } from '../../../hooks/useAgentTerminal'
import { IssueBanner } from '../../../components/IssueBanner'
import { Button } from '../../../components/ui/Button'
import { useToast } from '../../../components/ui/Toast'
import { ModesControl } from '../ModesControl'
import { WildfireControl } from '../WildfireControl'
import { NewSessionButton } from '../TasksTab/NewSessionModal'
import { FinishBar } from '../../../components/sessions/FinishBar'
import { canFinishSession, sessionStateLabel, sessionTitle, visibleSessions } from '../../../lib/sessions'
import { finishedText } from '../../../lib/finish-actions'
import { formatTaskNumber } from '../../../lib/utils'

const NO_SESSIONS: Session[] = []

interface Props {
  projectId: string
}

export function ChatTab({ projectId }: Props) {
  const containerRef = useRef<HTMLDivElement>(null)
  // `agentStatus` is ALWAYS the project's PRIMARY agent (GetAgentStatus with
  // no session). Everything about auto-starting chat below reads only this —
  // additional sessions (v11) starting or ending never touch it.
  const agentStatus = useAgentStore((s) => s.statuses[projectId])
  const primaryIssue = useAgentStore((s) => s.issues[projectId])
  const startAgent = useAgentStore((s) => s.startAgent)

  const resumeAgent = useAgentStore((s) => s.resumeAgent)
  const fetchStatus = useAgentStore((s) => s.fetchStatus)
  const { toast } = useToast()

  const isRunning = agentStatus?.isRunning

  // v11 — the session this terminal is attached to ('' = the primary agent).
  // Against a pre-v11 daemon the store is never populated and the attachment
  // is forced to the primary agent, i.e. the v10 terminal.
  const sessionsSupported = useSessionsSupported()
  const sessions = useSessionsStore((s) => s.byProject[projectId] ?? NO_SESSIONS)
  const storedAttachedId = useSessionsStore((s) => s.attached[projectId] ?? '')
  const finishTarget = useSessionsStore((s) => s.finishTarget[projectId] ?? 0)
  const lastFinished = useSessionsStore((s) => s.lastFinished[projectId])
  const attach = useSessionsStore((s) => s.attach)
  const selectFinish = useSessionsStore((s) => s.selectFinish)
  const clearLastFinished = useSessionsStore((s) => s.clearLastFinished)
  const fetchSessions = useSessionsStore((s) => s.fetchProject)
  const agents = useAgentsStore((s) => s.agents)

  const attachedId = sessionsSupported ? storedAttachedId : ''
  const attachedSession = attachedId
    ? sessions.find((s) => s.sessionId === attachedId)
    : undefined
  // What the terminal streams: the attached session while it runs, else the
  // primary agent. (When an attached session stops, the sessions store
  // detaches — see resolveAttached — and this falls back to the primary.)
  const terminalActive = attachedId ? !!attachedSession?.isRunning : !!isRunning
  const issue = attachedId
    ? attachedSession?.issue?.issueType
      ? attachedSession.issue
      : null
    : primaryIssue

  // The finish bar: the attached session when it can be finished, otherwise
  // a ready-to-finish row the user selected in the Sessions list.
  const selectedSession =
    sessionsSupported && finishTarget > 0
      ? sessions.find((s) => s.taskNumber === finishTarget)
      : undefined
  const finishSessionRow = canFinishSession(attachedSession)
    ? attachedSession
    : canFinishSession(selectedSession)
      ? selectedSession
      : undefined

  // The Tasks tab's Sessions group shows exactly when there are rows.
  const sessionsGroupVisible = sessionsSupported && visibleSessions(sessions).length > 0

  const autoStarted = useRef(false)
  const wasRunning = useRef(false)

  // Reset auto-start flag when switching projects
  useEffect(() => {
    autoStarted.current = false
  }, [projectId])

  // Reset auto-start when agent stops (so chat restarts after wildfire/task ends)
  useEffect(() => {
    if (wasRunning.current && !isRunning) {
      autoStarted.current = false
    }
    wasRunning.current = !!isRunning
  }, [isRunning])

  const { getDimensions } = useAgentTerminal({
    projectId,
    containerRef,
    active: terminalActive,
    sessionId: attachedId
  })

  useEffect(() => {
    fetchStatus(projectId)
  }, [projectId])

  // Auto-start chat agent on first status fetch (mirrors TUI behavior).
  // Silent: the daemon refuses chat starts that would displace a working
  // agent or a run-all/wildfire chain mid-transition ("agent busy") — for
  // this opportunistic path that refusal is expected and not worth a toast;
  // the next status poll shows what is actually running.
  useEffect(() => {
    if (agentStatus && !isRunning && !autoStarted.current) {
      autoStarted.current = true
      handleStart({ silent: true })
    }
  }, [agentStatus])

  // Poll agent status so ChatTab reacts to agents started externally (e.g. header buttons)
  useEffect(() => {
    const interval = setInterval(() => fetchStatus(projectId), 2000)
    return () => clearInterval(interval)
  }, [projectId])

  const handleStart = async (opts?: { silent?: boolean }) => {
    try {
      const dims = getDimensions()
      await startAgent(projectId, 'chat', { rows: dims.rows, cols: dims.cols })
    } catch (err) {
      if (!opts?.silent) toast(String(err), 'error')
    }
  }

  return (
    <div className="flex flex-col h-full">
      {/* Modes toolbar. Wildfire leads the mode cluster (v10 Torch, task
          0148) with fire-orange emphasis — it's the flagship action; its
          confirm gate is unchanged. Live run state (badge, phase, current
          task, stop) lives in the project header's RunStatusLine, not here —
          duplicated in this toolbar it wrapped into a two-row jumble. */}
      <div className="flex items-center gap-2 px-3 py-2 border-b border-[var(--wf-border)]">
        <div className="flex items-center gap-1">
          <WildfireControl projectId={projectId} />
          <ModesControl projectId={projectId} layout="row" />
        </div>
        {/* v11 — discreet entry point for hand-started sessions, only while
            the Sessions group (which carries its own) is hidden; renders
            nothing against a pre-v11 daemon. */}
        {!sessionsGroupVisible && (
          <NewSessionButton projectId={projectId} className="ml-auto shrink-0" label="Session" />
        )}
      </div>

      {/* v11 — which session the terminal shows, with the way back. Only
          while attached to an additional session. */}
      {attachedId && (
        <div className="flex items-center gap-2 px-3 py-1.5 border-b border-fire-500/20 bg-fire-500/5 text-xs min-w-0">
          <span className="w-1.5 h-1.5 rounded-full bg-fire-500 animate-pulse shrink-0" />
          <span className="shrink-0 font-medium text-fire-400">Session</span>
          {attachedSession && attachedSession.taskNumber > 0 && (
            <span className="shrink-0 font-mono text-[var(--wf-text-muted)]">
              {formatTaskNumber(attachedSession.taskNumber)}
            </span>
          )}
          <span className="truncate text-[var(--wf-text-primary)]">
            {attachedSession ? sessionTitle(attachedSession) : 'Attaching…'}
          </span>
          {attachedSession && (
            <span className="shrink-0 text-[var(--wf-text-muted)]">
              {[
                attachedSession.state === 'needs_input' ? sessionStateLabel(attachedSession.state) : '',
                agents.find((a) => a.name === attachedSession.agent)?.displayName || attachedSession.agent,
                attachedSession.slot > 0 ? `slot ${attachedSession.slot}` : ''
              ]
                .filter(Boolean)
                .join(' · ')}
            </span>
          )}
          <Button
            size="sm"
            variant="ghost"
            onClick={() => attach(projectId, '')}
            title="Show the project's main agent in the terminal"
            className="ml-auto shrink-0"
          >
            <ArrowLeft size={12} />
            Back to main agent
          </Button>
        </div>
      )}

      {/* v11 — finish bar for the attached session / selected waiting row */}
      {finishSessionRow && (
        <FinishBar
          projectId={projectId}
          session={finishSessionRow}
          onDismiss={
            finishSessionRow === attachedSession ? undefined : () => selectFinish(projectId, 0)
          }
        />
      )}

      {/* v11 — result of the last finish action, with the PR link if any */}
      {sessionsSupported && lastFinished && (
        <div className="flex items-center gap-2 px-3 py-1.5 border-b border-emerald-700/30 bg-emerald-900/15 text-xs text-emerald-300 min-w-0">
          <span className="shrink-0 font-mono">{formatTaskNumber(lastFinished.taskNumber)}</span>
          <span className="shrink-0">{finishedText(lastFinished.action, lastFinished.prUrl !== '')}</span>
          {lastFinished.prUrl !== '' && (
            <a
              href={lastFinished.prUrl}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 min-w-0 underline hover:text-emerald-200"
            >
              <span className="truncate">{lastFinished.prUrl}</span>
              <ExternalLink size={12} className="shrink-0" />
            </a>
          )}
          <button
            onClick={() => clearLastFinished(projectId)}
            title="Dismiss"
            className="ml-auto shrink-0 text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)] transition-colors"
          >
            <X size={14} />
          </button>
        </div>
      )}

      {/* Issue banner */}
      {issue && (
        <IssueBanner
          issue={issue}
          onResume={async () => {
            await resumeAgent(projectId, attachedId)
            if (attachedId) void fetchSessions(projectId)
          }}
        />
      )}

      {/* Terminal — always mounted for dimension measurement */}
      <div className="flex-1 min-w-0 min-h-0 relative">
        <div ref={containerRef} className="absolute inset-0 overflow-hidden bg-charcoal-300 p-1" />

        {/* Overlay when not running — the primary agent only. While attached
            to an additional session the terminal belongs to that session. */}
        {attachedId && !terminalActive && (
          <div className="absolute inset-0 flex items-center justify-center text-sm text-[var(--wf-text-muted)] bg-charcoal-300/90 z-10">
            Attaching to session…
          </div>
        )}
        {!attachedId && !isRunning && (
          <div className="absolute inset-0 flex flex-col items-center justify-center gap-4 text-[var(--wf-text-muted)] bg-charcoal-300/90 z-10">
            <p className="text-sm">No agent running</p>
            <Button size="sm" onClick={() => handleStart()}>
              <Play size={14} />
              Start Chat
            </Button>
          </div>
        )}
      </div>
    </div>
  )
}
