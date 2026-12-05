import { create } from 'zustand'
import { Code, ConnectError } from '@connectrpc/connect'
import type { AgentStatus, AgentIssue } from '../generated/watchfire_pb'
import { getAgentClient } from '../lib/grpc-client'
import { agentStatusEqual } from '../lib/agent-utils'

// True for errors that are part of normal stream lifecycle and should not be
// logged: our own AbortController tearing a subscription down surfaces as
// either a DOM AbortError or a ConnectError with code Canceled, depending on
// where in the connect-web pipeline the abort lands.
function isCanceled(err: unknown): boolean {
  if (err instanceof ConnectError) return err.code === Code.Canceled
  return err instanceof Error && err.name === 'AbortError'
}

/**
 * v11 — key for per-agent bookkeeping (abort handles, issues). The project's
 * primary agent keeps the bare projectId, exactly as before, so every
 * pre-v11 reader of `issues[projectId]` still sees the primary agent only;
 * an additional session gets its own `projectId::sessionId` slot.
 */
export function agentSlotKey(projectId: string, sessionId?: string): string {
  return sessionId ? `${projectId}::${sessionId}` : projectId
}

interface AgentState {
  statuses: Record<string, AgentStatus>
  issues: Record<string, AgentIssue | null>
  screenAborts: Record<string, AbortController>
  rawAborts: Record<string, AbortController>
  issueAborts: Record<string, AbortController>
  // Per-project guard: set while a startAgent RPC is in flight. The
  // daemon's StartAgent atomically kills the previous agent and spawns
  // the new one (manager.go:165-189), and there is a tiny window between
  // "previous removed from m.agents" and "new agent inserted" where
  // GetAgentStatus legitimately returns {isRunning:false}. A fetchStatus
  // landing in that window would flip our cached status to false,
  // SessionTerminal would auto-restart `chat`, and that racing startAgent would
  // immediately kill the just-spawned generate-tasks / start-all /
  // wildfire / generate-definition agent — the user observes "only chat
  // ever starts". The flag short-circuits fetchStatus during this window.
  startAgentInFlight: Record<string, boolean>

  fetchStatus: (projectId: string) => Promise<void>
  startAgent: (projectId: string, mode: string, opts?: {
    taskNumber?: number
    rows?: number
    cols?: number
    // v11 — mode "task": run alongside whatever is running, in a new session.
    newSession?: boolean
    // v11 — mode "start-all": lanes (0 = project max_parallel, 1 = sequential).
    parallel?: number
  }) => Promise<AgentStatus>
  stopAgent: (projectId: string) => Promise<void>
  // v11 — every per-agent call below takes an optional sessionId; omitted or
  // '' addresses the project's primary agent (the v10 request).
  resumeAgent: (projectId: string, sessionId?: string) => Promise<void>
  sendInput: (projectId: string, data: Uint8Array, sessionId?: string) => Promise<void>
  resize: (projectId: string, rows: number, cols: number, sessionId?: string) => Promise<void>

  subscribeScreen: (
    projectId: string,
    onUpdate: (ansiContent: string, cols: number, rows: number) => void,
    onEnd?: () => void
  ) => AbortController
  subscribeRawOutput: (
    projectId: string,
    onData: (data: Uint8Array) => void,
    onEnd?: () => void,
    bytesReceived?: number
  ) => AbortController
  // v11 — the same stream for one specific session ('' = the primary agent,
  // which is exactly subscribeRawOutput). The resume cursor stays the last
  // argument, as in subscribeRawOutput.
  subscribeSessionRawOutput: (
    projectId: string,
    sessionId: string,
    onData: (data: Uint8Array) => void,
    onEnd?: () => void,
    bytesReceived?: number
  ) => AbortController
  subscribeIssues: (
    projectId: string,
    onIssue: (issue: AgentIssue | null) => void,
    sessionId?: string
  ) => AbortController

  cleanupSubscriptions: (projectId: string) => void
}

export const useAgentStore = create<AgentState>((set, get) => ({
  statuses: {},
  issues: {},
  screenAborts: {},
  rawAborts: {},
  issueAborts: {},
  startAgentInFlight: {},

  fetchStatus: async (projectId) => {
    // Skip while a startAgent is in flight (#0104). The daemon's atomic
    // kill+restart has a small window where m.agents[projectId] is empty;
    // a fetchStatus landing there returns {isRunning:false}, which would
    // make SessionTerminal auto-restart `chat` and race-kill the just-spawned
    // special-mode agent. The flag is cleared by startAgent's finally,
    // so an RPC failure (e.g. the daemon's 10 s polling timeout) still
    // unblocks subsequent polls — they then drive the normal "agent is
    // gone, auto-start chat" recovery path.
    if (get().startAgentInFlight[projectId]) return
    try {
      const client = getAgentClient()
      const status = await client.getAgentStatus({ projectId })
      // Preflight issues (e.g. sandbox_denied for a project under ~/Desktop,
      // #17) ride AgentStatus.issue with isRunning=false — there is no
      // Process to stream them from, so mirror them into the issues map
      // here. Runs before the equality short-circuit (which ignores issue),
      // and only for non-running agents so it never races subscribeIssues.
      if (!status.isRunning) {
        const incoming = status.issue?.issueType ? status.issue : null
        const existing = get().issues[projectId]
        if (incoming) {
          if (existing?.issueType !== incoming.issueType || existing?.message !== incoming.message) {
            set((s) => ({ issues: { ...s.issues, [projectId]: incoming } }))
          }
        } else if (existing?.issueType === 'sandbox_denied') {
          set((s) => ({ issues: { ...s.issues, [projectId]: null } }))
        }
      }
      const existing = get().statuses[projectId]
      if (agentStatusEqual(existing, status)) return
      set((s) => ({ statuses: { ...s.statuses, [projectId]: status } }))
    } catch {
      // The daemon returns a clean {isRunning:false} via the happy path
      // (agent_service.go:247-256) when no agent is running. Reaching here
      // means a real transport error — a network blip or gRPC-Web framing
      // hiccup while the daemon is busy streaming raw output to the same
      // client. Preserve the last-known status: fabricating isRunning=false
      // is what made SessionTerminal auto-restart healthy chat agents in v7.0.0,
      // cascading into [Agent stopped] floods and line-stepping in the
      // chat xterm (#0101).
    }
  },

  startAgent: async (projectId, mode, opts = {}) => {
    // v11 — a newSession start runs ALONGSIDE the primary agent: nothing is
    // killed, so the kill+restart guard is not needed, and the returned
    // status describes the new session — it must never be cached as the
    // primary agent's status (SessionTerminal's auto-start and the terminal read
    // `statuses[projectId]` as "the primary agent").
    if (opts.newSession) {
      const client = getAgentClient()
      return await client.startAgent({
        projectId,
        mode,
        taskNumber: opts.taskNumber || 0,
        rows: opts.rows || 24,
        cols: opts.cols || 80,
        newSession: true
      })
    }
    set((s) => ({ startAgentInFlight: { ...s.startAgentInFlight, [projectId]: true } }))
    try {
      const client = getAgentClient()
      const status = await client.startAgent({
        projectId,
        mode,
        taskNumber: opts.taskNumber || 0,
        rows: opts.rows || 24,
        cols: opts.cols || 80,
        // 0 is the proto default — omitted on the wire, i.e. the v10 request.
        parallel: opts.parallel || 0
      })
      // Defensive: only the primary agent's status lives in `statuses`.
      if (!status.sessionId) {
        set((s) => ({ statuses: { ...s.statuses, [projectId]: status } }))
      }
      return status
    } finally {
      set((s) => {
        const next = { ...s.startAgentInFlight }
        delete next[projectId]
        return { startAgentInFlight: next }
      })
    }
  },

  stopAgent: async (projectId) => {
    const client = getAgentClient()
    try {
      await client.stopAgent({ projectId })
    } catch {
      // Agent may already be stopped — ignore errors
    }
    set((s) => {
      const { [projectId]: _, ...rest } = s.statuses
      return { statuses: rest }
    })
  },

  resumeAgent: async (projectId, sessionId = '') => {
    const client = getAgentClient()
    const status = await client.resumeAgent({ projectId, sessionId })
    if (sessionId) {
      // An additional session: clear its own issue slot, leave the primary
      // agent's cached status alone.
      set((s) => ({ issues: { ...s.issues, [agentSlotKey(projectId, sessionId)]: null } }))
      return
    }
    set((s) => ({
      statuses: { ...s.statuses, [projectId]: status },
      issues: { ...s.issues, [projectId]: null }
    }))
  },

  sendInput: async (projectId, data, sessionId = '') => {
    const client = getAgentClient()
    await client.sendInput({ projectId, data, sessionId })
  },

  resize: async (projectId, rows, cols, sessionId = '') => {
    const client = getAgentClient()
    await client.resize({ projectId, rows, cols, sessionId })
  },

  subscribeScreen: (projectId, onUpdate, onEnd) => {
    // Cancel existing subscription
    get().screenAborts[projectId]?.abort()

    const abort = new AbortController()
    set((s) => ({ screenAborts: { ...s.screenAborts, [projectId]: abort } }))

    const client = getAgentClient()
    ;(async () => {
      try {
        for await (const buf of client.subscribeScreen(
          { projectId },
          { signal: abort.signal }
        )) {
          onUpdate(buf.ansiContent, buf.cols, buf.rows)
        }
      } catch (err: unknown) {
        if (!isCanceled(err)) {
          console.error('Screen subscription error:', err)
        }
      } finally {
        onEnd?.()
      }
    })()

    return abort
  },

  subscribeRawOutput: (projectId, onData, onEnd, bytesReceived) =>
    get().subscribeSessionRawOutput(projectId, '', onData, onEnd, bytesReceived),

  subscribeSessionRawOutput: (projectId, sessionId, onData, onEnd, bytesReceived) => {
    // Cancel existing subscription (use rawAborts, not screenAborts). Keyed
    // per agent slot so a session stream never cancels the primary's.
    const slot = agentSlotKey(projectId, sessionId)
    get().rawAborts[slot]?.abort()

    const abort = new AbortController()
    set((s) => ({ rawAborts: { ...s.rawAborts, [slot]: abort } }))

    const client = getAgentClient()
    // bytes_received (#0100) is the resume cursor — the daemon slices its
    // catch-up snapshot so only bytes past this offset arrive. Passing the
    // count the client has already written preserves scroll position on
    // reconnect (otherwise the GUI chat terminal snaps to byte 0).
    const cursor = BigInt(bytesReceived ?? 0)
    ;(async () => {
      try {
        for await (const chunk of client.subscribeRawOutput(
          { projectId, bytesReceived: cursor, sessionId },
          { signal: abort.signal }
        )) {
          onData(chunk.data)
        }
      } catch (err: unknown) {
        if (!isCanceled(err)) {
          console.error('Raw output subscription error:', err)
        }
      } finally {
        onEnd?.()
      }
    })()

    return abort
  },

  subscribeIssues: (projectId, onIssue, sessionId = '') => {
    const slot = agentSlotKey(projectId, sessionId)
    get().issueAborts[slot]?.abort()

    const abort = new AbortController()
    set((s) => ({ issueAborts: { ...s.issueAborts, [slot]: abort } }))

    const client = getAgentClient()
    ;(async () => {
      try {
        for await (const issue of client.subscribeAgentIssues(
          { projectId, sessionId },
          { signal: abort.signal }
        )) {
          const resolved = issue.issueType === '' ? null : issue
          onIssue(resolved)
          set((s) => ({ issues: { ...s.issues, [slot]: resolved } }))
        }
      } catch (err: unknown) {
        // "no agent running" is a benign race, not a fault: callers gate
        // subscriptions on polled isRunning status, and the agent can exit
        // between that poll and the stream opening (agent_service.go:487).
        const benign =
          isCanceled(err) ||
          (err instanceof ConnectError && err.rawMessage.includes('no agent running'))
        if (!benign) {
          console.error('Issue subscription error:', err)
        }
      }
    })()

    return abort
  },

  cleanupSubscriptions: (projectId) => {
    get().screenAborts[projectId]?.abort()
    get().rawAborts[projectId]?.abort()
    get().issueAborts[projectId]?.abort()
    // v11 — also tear down any additional-session streams of this project.
    const prefix = `${projectId}::`
    for (const map of [get().rawAborts, get().issueAborts]) {
      for (const [slot, abort] of Object.entries(map)) {
        if (slot.startsWith(prefix)) abort.abort()
      }
    }
  }
}))
