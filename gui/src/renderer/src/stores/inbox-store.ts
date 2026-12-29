import { useMemo } from 'react'
import { create } from 'zustand'
import type { InboxItem, InboxProject } from '../generated/watchfire_pb'
import { getReviewClient } from '../lib/grpc-client'
import { checksSupported } from './daemon-store'

// v12 — what waits for the user, in every project. One poll per window, kept
// by App; everything that shows a part of it reads it from here.
interface InboxState {
  items: InboxItem[]
  /** Dealt with in the last days, newest first. */
  recent: InboxItem[]
  /** Where every project stands. */
  projects: InboxProject[]
  loaded: boolean
  error: string
  refresh: () => Promise<void>
  setReviewed: (projectId: string, taskNumbers: number[], reviewed: boolean) => Promise<void>
}

let latest = 0

export const useInboxStore = create<InboxState>((set, get) => ({
  items: [],
  recent: [],
  projects: [],
  loaded: false,
  error: '',

  refresh: async () => {
    if (!checksSupported()) return
    const mine = ++latest
    try {
      const inbox = await getReviewClient().listInbox({})
      // An answer from before a change would bring back what it removed.
      if (mine === latest) set({ items: inbox.items, recent: inbox.recent, projects: inbox.projects, loaded: true, error: '' })
    } catch (err) {
      if (mine === latest) set({ error: String(err) })
    }
  },

  setReviewed: async (projectId, taskNumbers, reviewed) => {
    await getReviewClient().setReviewed({ projectId, taskNumbers, reviewed })
    await get().refresh()
  }
}))

/** IDs of the projects with something that needs the user. */
export function useAttention(): ReadonlySet<string> {
  const items = useInboxStore((s) => s.items)
  return useMemo(() => new Set(items.filter((it) => it.needsYou).map((it) => it.projectId)), [items])
}
