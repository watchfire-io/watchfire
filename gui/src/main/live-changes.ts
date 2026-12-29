import { createClient } from '@connectrpc/connect'
import { createGrpcWebTransport } from '@connectrpc/connect-web'
import { DaemonService } from '../renderer/src/generated/watchfire_pb'
import { getDaemonInfo } from './daemon'
import { broadcast } from './windows'

// v12 — the daemon says when something changed; this passes it on to every
// window. One connection for the whole app: a page may only hold six to the
// daemon at a time, shared by all windows, and terminals need theirs.

export interface DaemonChange {
  /** Whether changes are being reported. While false, windows ask by themselves. */
  live: boolean
  projectId: string
  /** 'tasks' | 'sessions' | 'project'; empty when only `live` changed. */
  topics: string[]
}

let live = false
let stopped = false
let abort: AbortController | null = null
let timer: ReturnType<typeof setTimeout> | null = null

export const isLive = (): boolean => live

function setLive(next: boolean): void {
  if (live === next) return
  live = next
  broadcast('daemon-change', { live, projectId: '', topics: [] } satisfies DaemonChange)
}

async function follow(signal: AbortSignal): Promise<void> {
  const info = getDaemonInfo()
  if (!info) return
  const token = info.token
  const client = createClient(
    DaemonService,
    createGrpcWebTransport({
      baseUrl: `http://127.0.0.1:${info.port}`,
      interceptors: token
        ? [
            (next) => (req) => {
              req.header.set('Authorization', `Bearer ${token}`)
              return next(req)
            }
          ]
        : []
    })
  )
  for await (const c of client.subscribeChanges({}, { signal })) {
    setLive(true)
    if (c.topics.length > 0) {
      broadcast('daemon-change', { live: true, projectId: c.projectId, topics: c.topics } satisfies DaemonChange)
    }
  }
}

/** Starts following the daemon, or starts over with the one running now. */
export function followDaemonChanges(): void {
  if (timer) clearTimeout(timer)
  timer = null
  abort?.abort()
  const mine = new AbortController()
  abort = mine
  follow(mine.signal)
    .catch(() => {
      // A daemon that went away, or one too old to report changes.
    })
    .finally(() => {
      if (abort !== mine) return
      setLive(false)
      if (!stopped) timer = setTimeout(followDaemonChanges, 5000)
    })
}

export function stopFollowingDaemon(): void {
  stopped = true
  if (timer) clearTimeout(timer)
  abort?.abort()
}
