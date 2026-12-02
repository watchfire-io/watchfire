// v11 — sessions: pure ordering / filtering / row-action logic shared by the
// project Sessions group, the dashboard Sessions list and the mini monitor.
//
// A Session is one unit of work in progress: a running agent, or finished
// work waiting for a finish choice. The project's ordinary agent is the
// "primary" session and has an empty sessionId.

export interface SessionLike {
  sessionId: string
  projectId: string
  taskNumber: number
  title: string
  mode: string
  /** '' = queue task, 'session' = started by hand. */
  kind: string
  /** 'running' | 'needs_input' | 'ready_to_finish'. */
  state: string
  slot: number
  agent: string
  finishAction: string
  isRunning: boolean
}

export const SESSION_KIND_HAND_STARTED = 'session'

/** The primary agent idling in plain chat — not worth a row anywhere. */
export function isPlainPrimaryChat(s: SessionLike): boolean {
  return s.sessionId === '' && s.isRunning && s.mode === 'chat' && s.taskNumber === 0
}

function stateRank(state: string): number {
  switch (state) {
    case 'needs_input':
      return 0
    case 'running':
      return 1
    case 'ready_to_finish':
      return 2
    default:
      return 3
  }
}

/** Needs-you first, then running, then ready to finish. Stable within a rank. */
export function sortSessions<T extends SessionLike>(sessions: T[]): T[] {
  return sessions
    .map((s, i) => ({ s, i }))
    .sort((a, b) => stateRank(a.s.state) - stateRank(b.s.state) || a.i - b.i)
    .map((x) => x.s)
}

/**
 * Rows for a Sessions list: everything the daemon reported except the primary
 * agent while it is in plain chat with no task, in attention order.
 */
export function visibleSessions<T extends SessionLike>(sessions: T[] | undefined): T[] {
  if (!sessions) return []
  return sortSessions(sessions.filter((s) => !isPlainPrimaryChat(s)))
}

/**
 * Rows for the dashboard Sessions panel: only sessions with an agent running
 * (running / needs you). Finished work waiting for a finish choice is listed
 * by the Needs attention panel instead — never in both.
 */
export function runningVisibleSessions<T extends SessionLike>(sessions: T[] | undefined): T[] {
  return visibleSessions(sessions).filter((s) => s.isRunning)
}

/** Display name for an agent backend id ("claude-code" → "Claude Code"). */
export function agentDisplayName(
  agents: { name: string; displayName: string }[] | undefined,
  name: string | undefined | null
): string {
  const id = (name ?? '').trim()
  if (id === '') return ''
  return (agents ?? []).find((a) => a.name === id)?.displayName || id
}

/** "Claude Code · slot 2" — the running-session detail shown on every surface. */
export function runningDetail(
  s: SessionLike,
  agents: { name: string; displayName: string }[] | undefined
): string {
  return [agentDisplayName(agents, s.agent), s.slot > 0 ? `slot ${s.slot}` : '']
    .filter(Boolean)
    .join(' · ')
}

/** Stable React key: a running session by id, waiting work by its task. */
export function sessionRowKey(s: SessionLike): string {
  if (s.sessionId) return `s:${s.sessionId}`
  if (s.taskNumber > 0) return `t:${s.projectId}:${s.taskNumber}:${s.isRunning ? 'r' : 'w'}`
  return `p:${s.projectId}`
}

export function sessionStateLabel(state: string): string {
  switch (state) {
    case 'needs_input':
      return 'Needs you'
    case 'running':
      return 'Running'
    case 'ready_to_finish':
      return 'Ready to finish'
    default:
      return state
  }
}

export interface SessionActions {
  attach: boolean
  stop: boolean
  resume: boolean
  finish: boolean
}

/**
 * Which row actions apply:
 *  - running            → Attach, Stop (+ Finish… for a hand-started session)
 *  - ready to finish    → Finish… (+ Resume for a stopped hand-started session)
 * Finish needs a task to finish, so task-less rows never offer it.
 */
export function sessionActions(s: SessionLike): SessionActions {
  const handStarted = s.kind === SESSION_KIND_HAND_STARTED
  const hasTask = s.taskNumber > 0
  if (s.isRunning) {
    return { attach: true, stop: true, resume: false, finish: handStarted && hasTask }
  }
  return { attach: false, stop: false, resume: handStarted && hasTask, finish: hasTask }
}

/** True when the finish bar may be shown for this session. */
export function canFinishSession(s: SessionLike | undefined): boolean {
  return !!s && sessionActions(s).finish
}

/**
 * The session the terminal should stay attached to given the latest list.
 * An attached session that is no longer running (stopped, finished, gone)
 * falls back to the primary agent (''). The primary is always valid.
 */
export function resolveAttached(attachedId: string, sessions: SessionLike[] | undefined): string {
  if (!attachedId) return ''
  const live = (sessions ?? []).some((s) => s.isRunning && s.sessionId === attachedId)
  return live ? attachedId : ''
}

/**
 * When the attached session just ended and its work is now waiting for a
 * finish choice, the task to keep selected so the finish bar stays up.
 * 0 = nothing to select.
 */
export function finishTargetAfterDetach(
  previous: SessionLike[] | undefined,
  next: SessionLike[] | undefined,
  detachedId: string
): number {
  if (!detachedId) return 0
  const was = (previous ?? []).find((s) => s.sessionId === detachedId)
  if (!was || was.taskNumber <= 0) return 0
  const waiting = (next ?? []).some(
    (s) => !s.isRunning && s.state === 'ready_to_finish' && s.taskNumber === was.taskNumber
  )
  return waiting ? was.taskNumber : 0
}

/** A selected finish target survives only while its work is still waiting. */
export function resolveFinishTarget(taskNumber: number, sessions: SessionLike[] | undefined): number {
  if (taskNumber <= 0) return 0
  const waiting = (sessions ?? []).some(
    (s) => s.taskNumber === taskNumber && (s.state === 'ready_to_finish' || sessionActions(s).finish)
  )
  return waiting ? taskNumber : 0
}

/** Hand-started session tasks live in the Sessions group, not the task groups. */
export function isSessionTask(task: { kind?: string }): boolean {
  return (task.kind ?? '') === SESSION_KIND_HAND_STARTED
}

/**
 * Whether a task is kept out of the Todo / In Development / Done groups.
 * Hand-started session tasks are — they live in the Sessions group — with
 * one exception: a FINISHED session that left a pull request behind is no
 * longer in the Sessions group, and its PR status / Follow up need a home,
 * so it shows under Done like any other finished work.
 */
export function hiddenFromTaskGroups(task: {
  kind?: string
  status?: string
  prUrl?: string
  prState?: string
}): boolean {
  if (!isSessionTask(task)) return false
  const hasPr = (task.prUrl ?? '') !== '' || (task.prState ?? '') !== ''
  return !(task.status === 'done' && hasPr)
}

/** Task numbers that currently have an agent on them, in any session. */
export function runningTaskNumbers(sessions: SessionLike[] | undefined): Set<number> {
  const out = new Set<number>()
  for (const s of sessions ?? []) {
    if (s.isRunning && s.taskNumber > 0) out.add(s.taskNumber)
  }
  return out
}

/**
 * Mini monitor: the per-session lines for one project. A project with zero or
 * one running session keeps its single classic row (empty result); a project
 * with more than one gets one line per running session.
 */
export function monitorSessionLines<T extends SessionLike>(
  sessions: T[] | undefined,
  projectId: string
): T[] {
  const running = (sessions ?? []).filter((s) => s.projectId === projectId && s.isRunning)
  return running.length > 1 ? sortSessions(running) : []
}

/** One-line label for a session row's title slot. */
export function sessionTitle(s: SessionLike): string {
  if (s.title) return s.title
  if (s.taskNumber > 0) return `Task #${String(s.taskNumber).padStart(4, '0')}`
  return s.mode || 'Session'
}

/** Content equality for poll results, so an unchanged list keeps its identity. */
export function sessionListsEqual(
  a: (SessionLike & { branch?: string; finishError?: string; wildfirePhase?: string; issue?: { issueType?: string; message?: string } })[] | undefined,
  b: (SessionLike & { branch?: string; finishError?: string; wildfirePhase?: string; issue?: { issueType?: string; message?: string } })[]
): boolean {
  if (!a || a.length !== b.length) return false
  for (let i = 0; i < a.length; i++) {
    const x = a[i]
    const y = b[i]
    if (
      x.sessionId !== y.sessionId ||
      x.projectId !== y.projectId ||
      x.taskNumber !== y.taskNumber ||
      x.title !== y.title ||
      x.mode !== y.mode ||
      x.kind !== y.kind ||
      x.state !== y.state ||
      x.slot !== y.slot ||
      x.agent !== y.agent ||
      x.finishAction !== y.finishAction ||
      x.isRunning !== y.isRunning ||
      (x.branch ?? '') !== (y.branch ?? '') ||
      (x.finishError ?? '') !== (y.finishError ?? '') ||
      (x.wildfirePhase ?? '') !== (y.wildfirePhase ?? '') ||
      (x.issue?.issueType ?? '') !== (y.issue?.issueType ?? '') ||
      (x.issue?.message ?? '') !== (y.issue?.message ?? '')
    ) {
      return false
    }
  }
  return true
}
