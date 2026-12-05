// Conversations (v11). A session that is resumed writes a new log when it
// ends, but it is the same conversation as the session it continued — the
// daemon stamps both with one conversation ID. History lists conversations,
// not runs: one row each, and none for a conversation that is live right now
// (that one is in the list of running sessions).

export interface RunLike {
  logId: string
  conversationId?: string
  mode: string
  hasTranscript: boolean
  startedAt: string
  endedAt: string
  tokens?: number | bigint
}

export interface Conversation<T extends RunLike> {
  /** The conversation ID, or the log ID for a log that carries none. */
  id: string
  /** Its runs, newest first. */
  runs: T[]
  /** The run to open: the newest that kept a transcript (a resumed run's
   *  transcript holds the whole conversation), else the newest. */
  shown: T
  /** The run it started as — a chat that was resumed is still that chat. */
  first: T
  /** Fields the history filters read, for the conversation as a whole. */
  mode: string
  hasTranscript: boolean
  tokens: number
  durationMs: number
}

function runMs(r: RunLike): number {
  const start = Date.parse(r.startedAt)
  const end = Date.parse(r.endedAt)
  return Number.isFinite(start) && Number.isFinite(end) && end > start ? end - start : 0
}

/**
 * groupConversations folds runs (newest first, as the daemon lists them)
 * into conversations, keeping the order of each conversation's newest run.
 * Conversations in `live` are left out.
 */
export function groupConversations<T extends RunLike>(
  runs: readonly T[],
  live: ReadonlySet<string> = new Set()
): Conversation<T>[] {
  const byId = new Map<string, T[]>()
  for (const r of runs) {
    const id = r.conversationId || r.logId
    const group = byId.get(id)
    if (group) group.push(r)
    else byId.set(id, [r])
  }
  const out: Conversation<T>[] = []
  for (const [id, group] of byId) {
    if (live.has(id)) continue
    const first = group[group.length - 1]
    out.push({
      id,
      runs: group,
      shown: group.find((r) => r.hasTranscript) ?? group[0],
      first,
      mode: first.mode,
      hasTranscript: group.some((r) => r.hasTranscript),
      tokens: group.reduce((n, r) => n + Number(r.tokens ?? 0), 0),
      durationMs: group.reduce((n, r) => n + runMs(r), 0)
    })
  }
  return out
}

/** liveConversationIds collects the conversations of the running sessions. */
export function liveConversationIds(
  sessions: ReadonlyArray<{ isRunning: boolean; conversationId?: string }>
): Set<string> {
  const ids = new Set<string>()
  for (const s of sessions) {
    if (s.isRunning && s.conversationId) ids.add(s.conversationId)
  }
  return ids
}

/** formatSpan renders a duration ("42s", "12m", "1h 05m"), '' for none. */
export function formatSpan(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return ''
  const secs = Math.round(ms / 1000)
  if (secs < 60) return `${secs}s`
  const mins = Math.floor(secs / 60)
  if (mins < 60) return `${mins}m`
  return `${Math.floor(mins / 60)}h ${String(mins % 60).padStart(2, '0')}m`
}
