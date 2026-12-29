import { create } from 'zustand'
import { getAgentClient } from '../lib/grpc-client'

const THROTTLE_MS = 250
const MAX_LINE_CHARS = 500
const TAIL_LINES = 12

interface PreviewState {
  previews: Record<string, string>
  setPreview: (projectId: string, value: string) => void
  clearPreview: (projectId: string) => void
}

export const useAgentPreviewStore = create<PreviewState>((set) => ({
  previews: {},
  setPreview: (projectId, value) =>
    set((s) =>
      s.previews[projectId] === value
        ? s
        : { previews: { ...s.previews, [projectId]: value } }
    ),
  clearPreview: (projectId) =>
    set((s) => {
      if (!(projectId in s.previews)) return s
      const next = { ...s.previews }
      delete next[projectId]
      return { previews: next }
    })
}))

interface SubscriptionEntry {
  abort: AbortController
  refCount: number
  lastEmitAt: number
  pendingValue: string | null
  pendingTimer: ReturnType<typeof setTimeout> | null
}

const subscriptions = new Map<string, SubscriptionEntry>()

/** The end of the screen, without the blank lines below it. */
function screenTail(lines: string[]): string {
  let end = lines.length
  while (end > 0 && (lines[end - 1] ?? '').trim() === '') end--
  return lines
    .slice(Math.max(0, end - TAIL_LINES), end)
    .map((l) => l.trimEnd().slice(0, MAX_LINE_CHARS))
    .join('\n')
}

/** One stream per running agent; '' is the project's primary agent. */
export const previewKey = (projectId: string, sessionId = ''): string => `${projectId}/${sessionId}`

function flushEmit(key: string): void {
  const entry = subscriptions.get(key)
  if (!entry) return
  entry.pendingTimer = null
  entry.lastEmitAt = Date.now()
  const pending = entry.pendingValue
  entry.pendingValue = null
  if (pending !== null) {
    useAgentPreviewStore.getState().setPreview(key, pending)
  }
}

function scheduleEmit(key: string, value: string): void {
  const entry = subscriptions.get(key)
  if (!entry) return
  const now = Date.now()
  const elapsed = now - entry.lastEmitAt
  if (elapsed >= THROTTLE_MS) {
    entry.lastEmitAt = now
    entry.pendingValue = null
    if (entry.pendingTimer) {
      clearTimeout(entry.pendingTimer)
      entry.pendingTimer = null
    }
    useAgentPreviewStore.getState().setPreview(key, value)
    return
  }
  entry.pendingValue = value
  if (entry.pendingTimer) return
  entry.pendingTimer = setTimeout(() => flushEmit(key), THROTTLE_MS - elapsed)
}

function openStream(projectId: string, sessionId: string): SubscriptionEntry {
  const key = previewKey(projectId, sessionId)
  const abort = new AbortController()
  const entry: SubscriptionEntry = {
    abort,
    refCount: 0,
    lastEmitAt: 0,
    pendingValue: null,
    pendingTimer: null
  }
  subscriptions.set(key, entry)

  void (async () => {
    const client = getAgentClient()
    try {
      for await (const buf of client.subscribeScreen(
        { projectId, sessionId },
        { signal: abort.signal }
      )) {
        scheduleEmit(key, screenTail(buf.lines))
      }
    } catch (err: unknown) {
      if (!abort.signal.aborted) {
        console.error('Agent preview subscription error:', err)
      }
    } finally {
      if (entry.pendingTimer) clearTimeout(entry.pendingTimer)
      // A later subscriber may have opened a stream of its own meanwhile.
      if (subscriptions.get(key) === entry) {
        subscriptions.delete(key)
        useAgentPreviewStore.getState().clearPreview(key)
      }
    }
  })()

  return entry
}

/**
 * Acquires a shared, ref-counted subscription to the agent's screen buffer.
 * The first caller opens the underlying gRPC stream; subsequent callers reuse it. Returns
 * a release function — the stream is aborted only when the last consumer releases.
 *
 * Updates to `useAgentPreviewStore.previews` are throttled to <= 4 Hz.
 */
export function acquireAgentPreview(projectId: string, sessionId = ''): () => void {
  const key = previewKey(projectId, sessionId)
  const entry = subscriptions.get(key) ?? openStream(projectId, sessionId)
  entry.refCount++

  let released = false
  return () => {
    if (released) return
    released = true
    entry.refCount--
    if (entry.refCount > 0) return
    entry.abort.abort()
    if (subscriptions.get(key) === entry) {
      subscriptions.delete(key)
      useAgentPreviewStore.getState().clearPreview(key)
    }
  }
}
