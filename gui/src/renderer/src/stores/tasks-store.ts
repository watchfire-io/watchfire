import { create } from 'zustand'
import type { GitHubIssueList, ImportGitHubIssuesResponse, Task } from '../generated/watchfire_pb'
import { getTaskClient } from '../lib/grpc-client'
import { sessionsSupported } from './daemon-store'

interface TasksState {
  tasks: Record<string, Task[]>
  loading: boolean
  error: string | null

  fetchTasks: (projectId: string, includeDeleted?: boolean) => Promise<void>
  createTask: (projectId: string, title: string, prompt: string, opts?: {
    acceptanceCriteria?: string
    status?: string
    position?: number
    agent?: string
    // v11 — per-task finish action override; '' / omitted = project default.
    finish?: string
  }) => Promise<Task>
  createTasksBatch: (projectId: string, text: string, status: string) => Promise<Task[]>
  updateTask: (projectId: string, taskNumber: number, updates: {
    title?: string
    prompt?: string
    acceptanceCriteria?: string
    status?: string
    position?: number
    agent?: string
    // v11 — per-task finish action override; '' clears it.
    finish?: string
  }) => Promise<void>
  deleteTask: (projectId: string, taskNumber: number) => Promise<void>
  restoreTask: (projectId: string, taskNumber: number) => Promise<void>
  emptyTrash: (projectId: string) => Promise<void>
  reorderTasks: (projectId: string, taskNumbers: number[]) => Promise<void>
  bulkUpdateStatus: (projectId: string, taskNumbers: number[], newStatus: string) => Promise<void>
  // v11 — GitHub issue import. Both shell out to the `gh` CLI in the daemon
  // and reject with its error text; never called against a pre-v11 daemon.
  listGitHubIssues: (projectId: string, opts?: {
    // owner/name; '' = the project's PR base repo, else its push remote
    repo?: string
    query?: string
    labels?: string[]
    assignee?: string
    state?: string
    limit?: number
  }) => Promise<GitHubIssueList>
  importGitHubIssues: (projectId: string, numbers: number[], opts?: {
    repo?: string
    status?: 'draft' | 'ready'
    includeComments?: boolean
  }) => Promise<ImportGitHubIssuesResponse>
}

export const useTasksStore = create<TasksState>((set, get) => ({
  tasks: {},
  loading: false,
  error: null,

  fetchTasks: async (projectId, includeDeleted = false) => {
    set({ loading: true, error: null })
    try {
      const client = getTaskClient()
      const resp = await client.listTasks({ projectId, includeDeleted })
      set((s) => ({
        tasks: { ...s.tasks, [projectId]: resp.tasks },
        loading: false
      }))
    } catch (err) {
      set({ error: String(err), loading: false })
    }
  },

  createTask: async (projectId, title, prompt, opts = {}) => {
    const client = getTaskClient()
    const task = await client.createTask({
      projectId,
      title,
      prompt,
      status: opts.status || 'draft',
      acceptanceCriteria: opts.acceptanceCriteria,
      position: opts.position,
      agent: opts.agent,
      // Only a real override goes on the wire, and only to a v11 daemon.
      ...(opts.finish && sessionsSupported() ? { finish: opts.finish } : {})
    })
    get().fetchTasks(projectId)
    return task
  },

  // Quick add (v10 Torch): the daemon parses the free-text blob — each
  // top-level bullet becomes one task — through the same validated path
  // as createTask. Returns the created tasks in input order.
  createTasksBatch: async (projectId, text, status) => {
    const client = getTaskClient()
    const resp = await client.createTasksBatch({ projectId, text, status })
    get().fetchTasks(projectId)
    return resp.tasks
  },

  updateTask: async (projectId, taskNumber, updates) => {
    const client = getTaskClient()
    const { finish, ...rest } = updates
    await client.updateTask({
      projectId,
      taskNumber,
      ...rest,
      // `finish` is optional on the wire ('' clears the override); it is
      // only ever sent to a v11 daemon.
      ...(finish !== undefined && sessionsSupported() ? { finish } : {})
    })
    get().fetchTasks(projectId)
  },

  deleteTask: async (projectId, taskNumber) => {
    const client = getTaskClient()
    await client.deleteTask({ projectId, taskNumber })
    get().fetchTasks(projectId, true)
  },

  restoreTask: async (projectId, taskNumber) => {
    const client = getTaskClient()
    await client.restoreTask({ projectId, taskNumber })
    get().fetchTasks(projectId, true)
  },

  emptyTrash: async (projectId) => {
    const client = getTaskClient()
    await client.emptyTrash({ projectId })
    get().fetchTasks(projectId, true)
  },

  reorderTasks: async (projectId, taskNumbers) => {
    const previous = get().tasks[projectId] ?? []
    // Optimistic local reorder: tasks named in taskNumbers come first in that
    // order; any task not in the list (e.g. deleted, racing status change)
    // keeps its current relative position at the tail.
    const byNumber = new Map(previous.map((t) => [t.taskNumber, t]))
    const optimistic = [
      ...taskNumbers.map((n) => byNumber.get(n)).filter((t): t is Task => !!t),
      ...previous.filter((t) => !taskNumbers.includes(t.taskNumber))
    ]
    set((s) => ({ tasks: { ...s.tasks, [projectId]: optimistic } }))

    try {
      const client = getTaskClient()
      const resp = await client.reorderTasks({ projectId, taskNumbers })
      set((s) => ({ tasks: { ...s.tasks, [projectId]: resp.tasks } }))
    } catch (err) {
      set((s) => ({ tasks: { ...s.tasks, [projectId]: previous } }))
      throw err
    }
  },

  bulkUpdateStatus: async (projectId, taskNumbers, newStatus) => {
    if (taskNumbers.length === 0) return
    const client = getTaskClient()
    await client.bulkUpdateStatus({ projectId, taskNumbers, newStatus })
    get().fetchTasks(projectId)
  },

  listGitHubIssues: async (projectId, opts = {}) => {
    if (!sessionsSupported()) throw new Error('The Watchfire daemon is too old for issue import')
    const client = getTaskClient()
    return await client.listGitHubIssues({
      projectId,
      repo: opts.repo ?? '',
      query: opts.query ?? '',
      labels: opts.labels ?? [],
      assignee: opts.assignee ?? '',
      state: opts.state ?? '',
      limit: opts.limit ?? 0
    })
  },

  importGitHubIssues: async (projectId, numbers, opts = {}) => {
    if (!sessionsSupported()) throw new Error('The Watchfire daemon is too old for issue import')
    const client = getTaskClient()
    const resp = await client.importGitHubIssues({
      projectId,
      repo: opts.repo ?? '',
      numbers,
      status: opts.status ?? 'draft',
      includeComments: opts.includeComments ?? false
    })
    get().fetchTasks(projectId)
    return resp
  }
}))
