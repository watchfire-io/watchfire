import { create } from 'zustand'
import type { Session, Task } from '../generated/watchfire_pb'
import { getSessionClient } from '../lib/grpc-client'
import {
  finishTargetAfterDetach,
  resolveAttached,
  resolveFinishTarget,
  sessionListsEqual
} from '../lib/sessions'
import { sessionsSupported } from './daemon-store'
import { useTasksStore } from './tasks-store'

// v11 — sessions: every unit of work in progress (running agents, plus
// finished work waiting for a finish choice), per project and across all
// projects, plus which session each project's terminal is attached to.
//
// Nothing here ever reaches the daemon unless it reported apiLevel >= 11:
// every action short-circuits through `sessionsSupported()`, so against an
// older daemon the store simply stays empty and the GUI behaves as v10.

export interface FinishResult {
  taskNumber: number
  action: string
  prUrl: string
  /** v12 — the action follows once the checks pass. */
  checking?: boolean
}

export interface StartSessionOptions {
  prompt?: string
  title?: string
  agent?: string
  finish?: string
  /** 'main' = the project's own checkout; '' / 'worktree' = its own worktree. */
  workspace?: string
  /** Branch (or any ref) a new worktree session starts from; '' = the default. */
  baseRef?: string
  rows?: number
  cols?: number
}

interface SessionsState {
  // Sessions per project, as last listed.
  byProject: Record<string, Session[]>
  // Every project's sessions (dashboard + mini monitor).
  all: Session[]
  // The session each project's terminal is attached to; '' / absent = the
  // project's primary agent.
  attached: Record<string, string>
  // A ready-to-finish row the user selected: its finish bar shows above the
  // terminal. 0 / absent = none.
  finishTarget: Record<string, number>
  // The last successful finish per project, so the PR link can be shown.
  lastFinished: Record<string, FinishResult | undefined>
  // Bumped whenever a mutation lands; a list request that started before the
  // bump is stale and must not overwrite the store (it could, for instance,
  // miss the session that was just started and detach the terminal from it).
  epoch: Record<string, number>

  fetchProject: (projectId: string) => Promise<void>
  fetchAll: () => Promise<void>
  startSession: (projectId: string, opts?: StartSessionOptions) => Promise<Session>
  resumeSession: (projectId: string, taskNumber: number, dims?: { rows?: number; cols?: number }) => Promise<Session>
  // v11 — continue the conversation of a past session (a History row). It
  // runs where that session ran; the daemon rejects with the reason when it
  // cannot (the folder is gone, the agent cannot resume, no conversation).
  resumeFromHistory: (projectId: string, logId: string) => Promise<Session>
  stopSession: (projectId: string, sessionId: string) => Promise<void>
  finishSession: (projectId: string, taskNumber: number, action: string) => Promise<Task>
  // v11 — open a follow-up session on a task's open pull request. The daemon
  // adds the failing checks / review feedback to the prompt itself. Rejects
  // with its message (PR merged/closed, a follow-up already running, gh
  // unavailable).
  startFollowUp: (projectId: string, taskNumber: number, opts?: {
    prompt?: string
    agent?: string
    rows?: number
    cols?: number
  }) => Promise<Session>
  // v11 — "refresh now": re-read every PR of the project through gh.
  refreshPullRequests: (projectId: string) => Promise<void>
  attach: (projectId: string, sessionId: string) => void
  selectFinish: (projectId: string, taskNumber: number) => void
  clearLastFinished: (projectId: string) => void
}

const ALL = '*'

export const useSessionsStore = create<SessionsState>((set, get) => {
  const bump = (projectId: string): void => {
    set((s) => ({
      epoch: {
        ...s.epoch,
        [projectId]: (s.epoch[projectId] ?? 0) + 1,
        [ALL]: (s.epoch[ALL] ?? 0) + 1
      }
    }))
  }

  // Insert / replace a just-started session so the UI can attach to it
  // before the next poll lists it.
  const upsert = (projectId: string, session: Session): void => {
    set((s) => {
      const current = s.byProject[projectId] ?? []
      const rest = current.filter(
        (x) =>
          x.sessionId !== session.sessionId &&
          // The stopped row this session resumes is replaced by the running one.
          !(session.taskNumber > 0 && !x.isRunning && x.taskNumber === session.taskNumber)
      )
      return { byProject: { ...s.byProject, [projectId]: [...rest, session] } }
    })
  }

  return {
    byProject: {},
    all: [],
    attached: {},
    finishTarget: {},
    lastFinished: {},
    epoch: {},

    fetchProject: async (projectId) => {
      if (!projectId || !sessionsSupported()) return
      const startedAt = get().epoch[projectId] ?? 0
      try {
        const resp = await getSessionClient().listSessions({ projectId })
        if ((get().epoch[projectId] ?? 0) !== startedAt) return
        const previous = get().byProject[projectId]
        const next = resp.sessions
        const attachedId = get().attached[projectId] ?? ''
        const stillAttached = resolveAttached(attachedId, next)
        // When the attached session just ended and its work now waits for a
        // finish choice, keep that work selected so its finish bar stays up.
        const carried =
          stillAttached !== attachedId ? finishTargetAfterDetach(previous, next, attachedId) : 0
        const target = carried || resolveFinishTarget(get().finishTarget[projectId] ?? 0, next)
        set((s) => {
          const patch: Partial<SessionsState> = {}
          if (!sessionListsEqual(previous, next)) {
            patch.byProject = { ...s.byProject, [projectId]: next }
          }
          if (stillAttached !== attachedId) {
            patch.attached = { ...s.attached, [projectId]: stillAttached }
          }
          if (target !== (s.finishTarget[projectId] ?? 0)) {
            patch.finishTarget = { ...s.finishTarget, [projectId]: target }
          }
          return patch
        })
      } catch {
        // Transient list failure: keep the last-known sessions (and the
        // attachment) rather than detaching the terminal on a blip.
      }
    },

    fetchAll: async () => {
      if (!sessionsSupported()) return
      const startedAt = get().epoch[ALL] ?? 0
      try {
        const resp = await getSessionClient().listSessions({ projectId: '' })
        if ((get().epoch[ALL] ?? 0) !== startedAt) return
        if (sessionListsEqual(get().all, resp.sessions)) return
        set({ all: resp.sessions })
      } catch {
        // Keep the last-known list.
      }
    },

    startSession: async (projectId, opts = {}) => {
      if (!sessionsSupported()) throw new Error('The Watchfire daemon is too old for sessions')
      const session = await getSessionClient().startSession({
        projectId,
        prompt: opts.prompt ?? '',
        title: opts.title ?? '',
        agent: opts.agent ?? '',
        finish: opts.finish ?? '',
        workspace: opts.workspace ?? '',
        baseRef: opts.baseRef ?? '',
        rows: opts.rows ?? 0,
        cols: opts.cols ?? 0
      })
      bump(projectId)
      upsert(projectId, session)
      if (session.sessionId) get().attach(projectId, session.sessionId)
      void get().fetchProject(projectId)
      // The session is backed by a task; keep the task list in step.
      void useTasksStore.getState().fetchTasks(projectId)
      return session
    },

    resumeSession: async (projectId, taskNumber, dims = {}) => {
      if (!sessionsSupported()) throw new Error('The Watchfire daemon is too old for sessions')
      const session = await getSessionClient().startSession({
        projectId,
        taskNumber,
        rows: dims.rows ?? 0,
        cols: dims.cols ?? 0
      })
      bump(projectId)
      upsert(projectId, session)
      if (session.sessionId) get().attach(projectId, session.sessionId)
      void get().fetchProject(projectId)
      return session
    },

    resumeFromHistory: async (projectId, logId) => {
      if (!sessionsSupported()) throw new Error('The Watchfire daemon is too old for sessions')
      const session = await getSessionClient().startSession({ projectId, resumeLogId: logId })
      bump(projectId)
      upsert(projectId, session)
      if (session.sessionId) get().attach(projectId, session.sessionId)
      void get().fetchProject(projectId)
      return session
    },

    startFollowUp: async (projectId, taskNumber, opts = {}) => {
      if (!sessionsSupported()) throw new Error('The Watchfire daemon is too old for sessions')
      const session = await getSessionClient().startFollowUp({
        projectId,
        taskNumber,
        prompt: opts.prompt ?? '',
        agent: opts.agent ?? '',
        rows: opts.rows ?? 0,
        cols: opts.cols ?? 0
      })
      bump(projectId)
      upsert(projectId, session)
      if (session.sessionId) get().attach(projectId, session.sessionId)
      void get().fetchProject(projectId)
      // The follow-up is backed by a new session task (followUpOf set).
      void useTasksStore.getState().fetchTasks(projectId)
      return session
    },

    refreshPullRequests: async (projectId) => {
      if (!sessionsSupported()) throw new Error('The Watchfire daemon is too old for sessions')
      await getSessionClient().refreshPullRequests({ projectId })
      // The response lists only the PR tasks; re-read the whole list so
      // every surface sees the fresh values through the usual path.
      await useTasksStore.getState().fetchTasks(projectId)
    },

    stopSession: async (projectId, sessionId) => {
      if (!sessionsSupported()) return
      await getSessionClient().stopSession({ projectId, sessionId })
      bump(projectId)
      void get().fetchProject(projectId)
    },

    // An error here means the action was NOT carried out and the work is
    // still waiting — callers surface the daemon's message and keep the bar.
    finishSession: async (projectId, taskNumber, action) => {
      if (!sessionsSupported()) throw new Error('The Watchfire daemon is too old for sessions')
      try {
        const task = await getSessionClient().finishSession({ projectId, taskNumber, action })
        bump(projectId)
        set((s) => ({
          lastFinished: {
            ...s.lastFinished,
            [projectId]: {
              taskNumber,
              action,
              prUrl: task.prUrl ?? '',
              checking: task.verifyState === 'checking'
            }
          }
        }))
        return task
      } finally {
        // Success or failure, re-read: a failed attempt records finishError
        // on the task, which the bar shows.
        void get().fetchProject(projectId)
        void useTasksStore.getState().fetchTasks(projectId)
      }
    },

    attach: (projectId, sessionId) => {
      set((s) => {
        const patch: Partial<SessionsState> = {}
        if ((s.attached[projectId] ?? '') !== sessionId) {
          patch.attached = { ...s.attached, [projectId]: sessionId }
        }
        // Attaching to something is a new focus: drop a selected waiting row.
        if ((s.finishTarget[projectId] ?? 0) !== 0) {
          patch.finishTarget = { ...s.finishTarget, [projectId]: 0 }
        }
        return patch
      })
    },

    selectFinish: (projectId, taskNumber) => {
      set((s) =>
        (s.finishTarget[projectId] ?? 0) === taskNumber
          ? {}
          : { finishTarget: { ...s.finishTarget, [projectId]: taskNumber } }
      )
    },

    clearLastFinished: (projectId) => {
      set((s) =>
        s.lastFinished[projectId]
          ? { lastFinished: { ...s.lastFinished, [projectId]: undefined } }
          : {}
      )
    }
  }
})
