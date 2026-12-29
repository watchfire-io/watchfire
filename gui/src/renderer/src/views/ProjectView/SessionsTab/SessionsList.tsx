import { QueueGroup } from './QueueGroup'
import { useEffect, useState } from 'react'
import { Bot, FolderGit2, GitBranch, History, MessageSquare, Play } from 'lucide-react'
import type { Session } from '../../../generated/watchfire_pb'
import { useSessionsStore } from '../../../stores/sessions-store'
import { useLogsStore } from '../../../stores/logs-store'
import type { LogEntry } from '../../../generated/watchfire_pb'
import {
  HISTORY_PAGE,
  historyDuration,
  historyInteractive,
  historyInterrupted,
  historyTitle,
  historyWhen,
  visibleHistory,
  conversationHistory,
  historyResumable
} from '../../../lib/session-history'
import { formatTokens } from '../../../lib/insights-rollup'
import { formatSpan, groupConversations, liveConversationIds } from '../../../lib/conversations'
import { useAgentsStore } from '../../../stores/agents-store'
import { useSessionsSupported } from '../../../stores/daemon-store'
import { useTasksStore } from '../../../stores/tasks-store'
import { useGitStore } from '../../../stores/git-store'
import { followUpLabel } from '../../../lib/pull-requests'
import { useToast } from '../../../components/ui/Toast'
import { FinishModal } from '../../../components/sessions/FinishModal'
import { cn, formatTaskNumber } from '../../../lib/utils'
import {
  WORKSPACE_MAIN,
  groupSessions,
  waitsInReview,
  isSelectedSessionRow,
  sessionRowActions,
  sessionRowKey,
  notableState,
  sessionStateLabel,
  sessionTitle,
  sessionWorkspace,
  workspaceLabel
} from '../../../lib/sessions'
import { daemonErrorText, waitingFinishText } from '../../../lib/finish-actions'

const EMPTY: Session[] = []
const NO_LOGS: LogEntry[] = []

interface Props {
  projectId: string
}

function stateDot(state: string, activity = ''): { color: string; pulsing: boolean } {
  switch (state) {
    case 'needs_input':
      return { color: 'var(--wf-warning)', pulsing: true }
    case 'running':
      // Its turn is over: nothing is happening until the user writes.
      return { color: 'var(--color-fire-500)', pulsing: activity !== 'waiting' }
    default:
      return { color: 'var(--wf-success)', pulsing: false }
  }
}

/**
 * v11 — the session list of the project's Sessions tab: every session of
 * this project, in two groups.
 *
 *  - Interactive: sessions a person chats with — the project's chat, and
 *    sessions started by hand in the main checkout or in a worktree.
 *  - Automated: sessions that run by themselves — wildfire, Run All lanes,
 *    task runs, the generate modes. Once ended, their work is in Review.
 *
 *  - History: sessions that have ended. They are read from the session logs
 *    on disk, so they are still listed after the daemon or the app restarts.
 *
 * Clicking a running row shows that session in the terminal next to the
 * list; clicking waiting work shows its finish actions there; clicking a
 * past session shows its transcript.
 */
export function SessionsList({ projectId }: Props) {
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
  const checkoutBranch = useGitStore((s) => s.gitInfo[projectId]?.currentBranch ?? '')
  const agents = useAgentsStore((s) => s.agents)
  const ensureAgentsLoaded = useAgentsStore((s) => s.ensureLoaded)
  const { toast } = useToast()
  const [finishing, setFinishing] = useState<Session | null>(null)
  const [busyKey, setBusyKey] = useState<string | null>(null)

  const all = groupSessions(supported ? sessions : EMPTY)
  const groups = { ...all, automated: all.automated.filter((s) => !waitsInReview(s)) }
  const rowCount = groups.interactive.length + groups.automated.length

  // History — finished sessions, newest first. Refetched whenever the set of
  // running sessions changes, since a session that just ended has a new log.
  const logs = useLogsStore((s) => s.logs[projectId] ?? NO_LOGS)
  const fetchLogs = useLogsStore((s) => s.fetchLogs)
  const historyId = useLogsStore((s) => s.selectedHistory[projectId] ?? '')
  const selectHistory = useLogsStore((s) => s.selectHistory)
  const [historyLimit, setHistoryLimit] = useState(HISTORY_PAGE)
  const runningKey = sessions
    .filter((s) => s.isRunning)
    .map((s) => s.sessionId || 'main')
    .join(',')
  useEffect(() => {
    // The daemon writes the log just after the process exits; the second
    // fetch catches a log that was not on disk yet for the first.
    fetchLogs(projectId)
    const t = setTimeout(() => fetchLogs(projectId), 2500)
    return () => clearTimeout(t)
  }, [projectId, runningKey, fetchLogs])
  // Chats that were opened and closed without a word are noise: the app
  // opens one whenever a project is viewed. They stay one click away.
  const [showEmpty, setShowEmpty] = useState(false)
  // One row per conversation, not per run: a resumed session and the one it
  // continued are the same conversation — and while it is live it is listed
  // above, not here.
  const grouped = groupConversations(logs, liveConversationIds(sessions))
  const conversations = conversationHistory(grouped, showEmpty)
  const history = visibleHistory(conversations.entries, historyLimit)
  const resumeFromHistory = useSessionsStore((s) => s.resumeFromHistory)

  useEffect(() => {
    if (rowCount > 0) ensureAgentsLoaded()
  }, [rowCount, ensureAgentsLoaded])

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

  const renderRow = (s: Session) => {
    const key = sessionRowKey(s)
    const actions = sessionRowActions(s)
    const dot = stateDot(s.state, s.activity)
    const selected = !historyId && isSelectedSessionRow(s, attachedId, finishTarget)
    const busy = busyKey === key
    const onMain = sessionWorkspace(s) === WORKSPACE_MAIN
    const WorkspaceIcon = onMain ? FolderGit2 : GitBranch
    const followUp =
      s.taskNumber > 0 ? followUpLabel(tasks?.find((t) => t.taskNumber === s.taskNumber)) : ''
    const detail = s.isRunning
      ? [
          notableState(s),
          s.agent ? agentLabel(s.agent) : '',
          s.slot > 0 ? `slot ${s.slot}` : ''
        ]
          .filter(Boolean)
          .join(' · ')
      : waitingFinishText(s.finishAction)
    return (
      <div
        key={key}
        role="button"
        tabIndex={0}
        aria-current={selected ? 'true' : undefined}
        onClick={() => {
          selectHistory(projectId, '')
          if (s.isRunning) attach(projectId, s.sessionId)
          else if (s.taskNumber > 0) selectFinish(projectId, s.taskNumber)
        }}
        onKeyDown={(e) => {
          if (e.key !== 'Enter' && e.key !== ' ') return
          e.preventDefault()
          selectHistory(projectId, '')
          if (s.isRunning) attach(projectId, s.sessionId)
          else if (s.taskNumber > 0) selectFinish(projectId, s.taskNumber)
        }}
        title={s.isRunning ? 'Show this session in the terminal' : 'Show the finish actions for this work'}
        className={cn(
          'group px-3 py-2 rounded-[var(--wf-radius-md)] border border-transparent transition-colors cursor-pointer',
          'hover:bg-[var(--wf-bg-elevated)] focus:outline-none focus-visible:border-fire-500/60',
          selected && 'bg-fire-500/5 border-fire-500/20'
        )}
      >
        <div className="flex items-center gap-2 min-w-0">
          <span
            title={sessionStateLabel(s.state, s.activity)}
            aria-label={sessionStateLabel(s.state, s.activity)}
            className={cn('w-2 h-2 rounded-full shrink-0', dot.pulsing && 'animate-pulse')}
            style={{ backgroundColor: dot.color }}
          />
          {s.taskNumber > 0 && (
            <span className="text-xs font-mono text-[var(--wf-text-muted)] shrink-0">
              {formatTaskNumber(s.taskNumber)}
            </span>
          )}
          <span className="flex-1 min-w-0 text-sm truncate">{sessionTitle(s)}</span>
        </div>
        <div className="mt-1 pl-4 flex items-center gap-1.5 min-w-0 text-[11px] text-[var(--wf-text-muted)]">
          <span
            className="inline-flex items-center gap-1 min-w-0 shrink"
            title={
              onMain
                ? `Works in the project's main checkout${checkoutBranch ? `, on ${checkoutBranch}` : ''}`
                : `Works in its own worktree, on ${workspaceLabel(s)}`
            }
          >
            <WorkspaceIcon size={11} className="shrink-0" />
            <span className="truncate">{workspaceLabel(s, checkoutBranch)}</span>
          </span>
          {followUp !== '' && <span className="shrink-0">· {followUp}</span>}
          <span
            className={cn(
              'ml-auto shrink-0 max-w-[55%] truncate',
              s.state === 'needs_input' && 'text-[var(--wf-warning)]'
            )}
            title={s.finishError || detail}
          >
            {s.finishError ? <span className="text-red-400">Finish failed</span> : detail}
          </span>
        </div>
        {(actions.resume || actions.finish || actions.stop) && (
          <div
            className="mt-1 pl-3 flex items-center gap-0.5"
            onClick={(e) => e.stopPropagation()}
            onKeyDown={(e) => e.stopPropagation()}
          >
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
                title={
                  s.sessionId === ''
                    ? 'Stop this run'
                    : onMain
                      ? 'Stop this session\'s agent'
                      : 'Stop this session\'s agent (its worktree and branch are kept)'
                }
              >
                Stop
              </RowButton>
            )}
          </div>
        )}
      </div>
    )
  }

  return (
    <div className="flex-1 overflow-y-auto px-2 py-3 space-y-4">
      <Group
        icon={MessageSquare}
        title="Interactive"
        hint="Sessions you chat with"
        count={groups.interactive.length}
        empty="No chat running. Start one with New session."
      >
        {groups.interactive.map(renderRow)}
      </Group>
      <Group
        icon={Bot}
        title="Automated"
        hint="Sessions that run by themselves: wildfire, Run All, task runs"
        count={groups.automated.length}
        empty="Nothing running by itself. Wildfire and Run All start sessions here."
      >
        {groups.automated.map(renderRow)}
      </Group>

      <QueueGroup projectId={projectId} />

      <Group
        icon={History}
        title="History"
        hint="Sessions that have ended. Kept on disk, so they survive restarts."
        count={conversations.entries.length}
        empty={conversations.empty > 0 ? 'No finished conversations yet.' : 'No finished sessions yet.'}
      >
        {history.shown.map((conv) => {
          const log = conv.shown
          const newest = conv.runs[0]
          const selected = conv.runs.some((r) => r.logId === historyId)
          const Icon = historyInteractive(conv.first) ? MessageSquare : Bot
          const detail = [
            historyWhen(newest),
            formatSpan(conv.durationMs),
            log.agent ? agentLabel(log.agent) : '',
            conv.tokens > 0 ? `${formatTokens(conv.tokens)} tokens` : '',
            conv.runs.length > 1 ? `resumed ${conv.runs.length - 1}×` : ''
          ]
            .filter(Boolean)
            .join(' · ')
          return (
            <div
              key={conv.id}
              role="button"
              tabIndex={0}
              aria-current={selected ? 'true' : undefined}
              onClick={() => selectHistory(projectId, log.logId)}
              onKeyDown={(e) => {
                if (e.key !== 'Enter' && e.key !== ' ') return
                e.preventDefault()
                selectHistory(projectId, log.logId)
              }}
              title="Show this session's transcript"
              className={cn(
                'group px-3 py-1.5 rounded-[var(--wf-radius-md)] border border-transparent transition-colors cursor-pointer',
                'hover:bg-[var(--wf-bg-elevated)] focus:outline-none focus-visible:border-fire-500/60',
                selected && 'bg-fire-500/5 border-fire-500/20'
              )}
            >
              <div className="flex items-center gap-2 min-w-0">
                <Icon size={12} className="shrink-0 text-[var(--wf-text-muted)]" />
                <span className="text-sm truncate text-[var(--wf-text-secondary)]">
                  {historyTitle(conv.first)}
                </span>
                {historyInterrupted(newest) && (
                  <span className="shrink-0 text-[10px] text-[var(--wf-text-muted)]">stopped</span>
                )}
                {supported && historyResumable(log) && (
                  <button
                    type="button"
                    disabled={busyKey === `resume:${log.logId}`}
                    onClick={(e) => {
                      e.stopPropagation()
                      void guarded(`resume:${log.logId}`, async () => {
                        await resumeFromHistory(projectId, log.logId)
                        selectHistory(projectId, '')
                      })
                    }}
                    onKeyDown={(e) => e.stopPropagation()}
                    title="Continue this conversation in a live session"
                    className={cn(
                      'ml-auto shrink-0 inline-flex items-center gap-1 px-1.5 py-0.5 text-[10px] font-medium rounded',
                      'text-fire-400 hover:bg-fire-500/15 transition-opacity disabled:opacity-50',
                      selected ? 'opacity-100' : 'opacity-0 group-hover:opacity-100 focus-visible:opacity-100'
                    )}
                  >
                    <Play size={10} />
                    Resume
                  </button>
                )}
              </div>
              <div className="pl-5 text-[11px] text-[var(--wf-text-muted)] truncate">{detail}</div>
            </div>
          )
        })}
        {history.hidden > 0 && (
          <button
            type="button"
            onClick={() => setHistoryLimit((n) => n + HISTORY_PAGE)}
            className="w-full px-3 py-1 text-left text-[11px] text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)] transition-colors"
          >
            Show {Math.min(HISTORY_PAGE, history.hidden)} more · {history.hidden} older
          </button>
        )}
        {conversations.empty > 0 && (
          <button
            type="button"
            onClick={() => setShowEmpty((v) => !v)}
            title="Chats that were opened and closed without anything being said"
            className="w-full px-3 py-1 text-left text-[11px] text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)] transition-colors"
          >
            {showEmpty ? 'Hide' : 'Show'} {conversations.empty} empty{' '}
            {conversations.empty === 1 ? 'chat' : 'chats'}
          </button>
        )}
      </Group>

      {/* Mounted here rather than per row: finishing the last waiting row
          removes it, and the modal is where the result (PR link) shows. */}
      {finishing && (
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
      )}
    </div>
  )
}

function Group({
  icon: Icon,
  title,
  hint,
  count,
  empty,
  children
}: {
  icon: typeof Bot
  title: string
  hint: string
  count: number
  empty: string
  children: React.ReactNode
}) {
  return (
    <section>
      <div className="flex items-center gap-1.5 px-3 mb-1" title={hint}>
        <Icon size={12} className="text-[var(--wf-text-muted)]" />
        <h3 className="text-xs font-semibold uppercase tracking-wider text-[var(--wf-text-muted)]">
          {title}
        </h3>
        <span className="text-xs text-[var(--wf-text-muted)]">{count}</span>
      </div>
      {count > 0 ? (
        <div className="space-y-0.5">{children}</div>
      ) : (
        <p className="px-3 py-1 text-xs text-[var(--wf-text-muted)]">{empty}</p>
      )}
    </section>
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
