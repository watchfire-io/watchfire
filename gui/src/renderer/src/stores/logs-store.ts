import { create } from 'zustand'
import type { LogEntry } from '../generated/watchfire_pb'
import { getLogClient } from '../lib/grpc-client'

interface LogsState {
  logs: Record<string, LogEntry[]>
  selectedLogContent: string | null
  loading: boolean
  error: Record<string, string | null>
  // v11 — the finished session picked in the Sessions tab's history, per
  // project. '' / absent = none (the tab shows the live terminal).
  selectedHistory: Record<string, string>

  selectHistory: (projectId: string, logId: string) => void
  fetchLogs: (projectId: string) => Promise<void>
  getLogContent: (projectId: string, logId: string) => Promise<string>
  deleteLog: (projectId: string, logId: string) => Promise<void>
}

export const useLogsStore = create<LogsState>((set) => ({
  logs: {},
  selectedLogContent: null,
  loading: false,
  error: {},
  selectedHistory: {},

  selectHistory: (projectId, logId) => {
    set((s) =>
      (s.selectedHistory[projectId] ?? '') === logId
        ? {}
        : { selectedHistory: { ...s.selectedHistory, [projectId]: logId } }
    )
  },

  fetchLogs: async (projectId) => {
    set({ loading: true })
    try {
      const client = getLogClient()
      const resp = await client.listLogs({ projectId })
      set((s) => ({
        logs: { ...s.logs, [projectId]: resp.logs },
        error: { ...s.error, [projectId]: null },
        loading: false
      }))
    } catch (err) {
      console.error(`[logs-store] fetchLogs failed for project ${projectId}:`, err)
      set((s) => ({
        loading: false,
        error: { ...s.error, [projectId]: String(err) }
      }))
    }
  },

  getLogContent: async (projectId, logId) => {
    try {
      const client = getLogClient()
      const resp = await client.getLog({ projectId, logId })
      const content = resp.content
      set({ selectedLogContent: content })
      return content
    } catch (err) {
      console.error(`[logs-store] getLogContent failed for ${projectId}/${logId}:`, err)
      throw err
    }
  },

  deleteLog: async (projectId, logId) => {
    try {
      const client = getLogClient()
      await client.deleteLog({ projectId, logId })
      set((s) => ({
        logs: {
          ...s.logs,
          [projectId]: (s.logs[projectId] ?? []).filter((l) => l.logId !== logId)
        },
        selectedHistory:
          s.selectedHistory[projectId] === logId
            ? { ...s.selectedHistory, [projectId]: '' }
            : s.selectedHistory,
        error: { ...s.error, [projectId]: null }
      }))
    } catch (err) {
      console.error(`[logs-store] deleteLog failed for ${projectId}/${logId}:`, err)
      set((s) => ({
        error: { ...s.error, [projectId]: String(err) }
      }))
      throw err
    }
  }
}))
