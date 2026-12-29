// v11 — session history. Every finished session leaves a log on disk, so the
// Sessions tab can list past sessions (and show their transcripts) after the
// session ends and after the daemon or the app restarts.

export interface HistoryEntryLike {
  logId: string
  taskNumber: number
  mode: string
  agent?: string
  startedAt: string
  endedAt: string
  status: string
  tokens?: number | bigint
}

const MODE_TITLES: Record<string, string> = {
  chat: 'Chat',
  session: 'Session',
  task: 'Task run',
  'start-all': 'Run All',
  wildfire: 'Wildfire',
  'generate-definition': 'Generate definition',
  'generate-tasks': 'Plan tasks',
  'retrofit-definition': 'Retrofit definition'
}

/** historyTitle names a finished session: its task when it had one, else its mode. */
export function historyTitle(e: HistoryEntryLike): string {
  const mode = MODE_TITLES[e.mode] ?? (e.mode || 'Session')
  if (e.taskNumber > 0) {
    const task = `Task #${String(e.taskNumber).padStart(4, '0')}`
    return e.mode === 'wildfire' || e.mode === 'start-all' ? `${task} · ${mode}` : task
  }
  return mode
}

/** historyInteractive mirrors the daemon: chats and hand-started sessions. */
export function historyInteractive(e: Pick<HistoryEntryLike, 'mode'>): boolean {
  return e.mode === 'chat' || e.mode === 'session'
}

/** historyDuration renders how long a session ran ("42s", "12m", "1h 05m"),
 *  or '' when either stamp is missing or unparseable. */
export function historyDuration(e: Pick<HistoryEntryLike, 'startedAt' | 'endedAt'>): string {
  const start = Date.parse(e.startedAt)
  const end = Date.parse(e.endedAt)
  if (!Number.isFinite(start) || !Number.isFinite(end) || end <= start) return ''
  const secs = Math.round((end - start) / 1000)
  if (secs < 60) return `${secs}s`
  const mins = Math.floor(secs / 60)
  if (mins < 60) return `${mins}m`
  return `${Math.floor(mins / 60)}h ${String(mins % 60).padStart(2, '0')}m`
}

/** historyWhen renders when a session ended relative to `now`: "just now",
 *  "14m ago", "3h ago", "yesterday", then a short date. */
export function historyWhen(e: Pick<HistoryEntryLike, 'startedAt' | 'endedAt'>, now = Date.now()): string {
  const at = Date.parse(e.endedAt || e.startedAt)
  if (!Number.isFinite(at)) return ''
  const mins = Math.floor((now - at) / 60_000)
  if (mins < 1) return 'just now'
  if (mins < 60) return `${mins}m ago`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours}h ago`
  if (hours < 48) return 'yesterday'
  return new Date(at).toLocaleDateString(undefined, { day: 'numeric', month: 'short' })
}

/** historyInterrupted reports a session that was stopped or crashed rather
 *  than ending by itself. */
export function historyInterrupted(e: Pick<HistoryEntryLike, 'status'>): boolean {
  return e.status === 'interrupted'
}

/** HISTORY_PAGE is how many past sessions the list shows before "Show more". */
export const HISTORY_PAGE = 20

/** visibleHistory returns the newest `limit` entries and how many are hidden.
 *  The daemon already returns logs newest first. */
export function visibleHistory<T>(entries: readonly T[], limit: number): { shown: T[]; hidden: number } {
  const shown = entries.slice(0, Math.max(0, limit))
  return { shown, hidden: entries.length - shown.length }
}

/** Agents whose past conversations the daemon can pick back up. */
const RESUMABLE_AGENTS = new Set(['', 'claude-code', 'codex'])

/** historyResumable reports whether a past session's conversation can be
 *  continued: the agent must support it and must have left a transcript.
 *  The daemon has the last word (the folder it ran in may be gone). */
export function historyResumable(e: { agent: string; hasTranscript: boolean }): boolean {
  return e.hasTranscript && RESUMABLE_AGENTS.has(e.agent)
}

export interface BaseBranchOption {
  value: string
  label: string
}

/**
 * baseBranchOptions lists what a new worktree session can start from: the
 * default first (the project's base ref, else whatever is checked out), then
 * local branches, then remote ones — each as the daemon ordered them, most
 * recently committed first.
 */
export function baseBranchOptions(
  currentBranch: string,
  projectBaseRef: string,
  localBranches: readonly string[],
  remoteBranches: readonly string[]
): BaseBranchOption[] {
  const base = projectBaseRef.trim()
  const fallback =
    base !== ''
      ? `Project default (${base})`
      : currentBranch !== '' && currentBranch !== 'HEAD'
        ? `Current branch (${currentBranch})`
        : 'Current commit'
  const seen = new Set<string>()
  const named = [...localBranches, ...remoteBranches].filter((b) => {
    if (b === '' || seen.has(b)) return false
    seen.add(b)
    return true
  })
  return [{ value: '', label: fallback }, ...named.map((b) => ({ value: b, label: b }))]
}

/** historyEmpty reports a chat that was opened and closed without anything
 *  being said: nothing to read, nothing to resume. (An automated run with no
 *  transcript still did work, so it is never "empty".) */
export function historyEmpty(e: { mode: string; hasTranscript: boolean }): boolean {
  return !e.hasTranscript && (e.mode === 'chat' || e.mode === 'session')
}

/** conversationHistory drops the empty chats unless they are asked for (then
 *  they are listed after everything else), and says how many there are. */
export function conversationHistory<T extends { mode: string; hasTranscript: boolean }>(
  entries: readonly T[],
  showEmpty: boolean
): { entries: T[]; empty: number } {
  const empty = entries.filter(historyEmpty).length
  const talked = entries.filter((e) => !historyEmpty(e))
  // Shown, the empty ones go last: they are never what someone is looking for.
  return { entries: showEmpty ? [...talked, ...entries.filter(historyEmpty)] : talked, empty }
}
