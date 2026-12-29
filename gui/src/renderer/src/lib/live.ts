import type { DaemonChange } from '../../../main/live-changes'

// v12 — changes reported by the daemon, handed to this window by the main
// process. Views read again when something they show changed. When nobody
// reports (an older daemon, a lost connection) they ask regularly instead.

export type Topic = 'tasks' | 'sessions' | 'project'

export interface LiveOptions {
  topics: Topic[]
  /** Only changes of this project; absent = of any. */
  projectId?: string
  /** How often to ask while nobody reports changes. */
  every: number
  /** How often to ask all the same, for what is not reported. */
  everyLive?: number
}

export const LIVE_INTERVAL = 60_000

type Listener = (c: DaemonChange) => void
const listeners = new Set<Listener>()
let live = false

export function receiveChange(c: DaemonChange): void {
  live = c.live
  for (const l of [...listeners]) l(c)
}

export function changeConcerns(c: DaemonChange, o: Pick<LiveOptions, 'topics' | 'projectId'>): boolean {
  if (c.projectId !== '' && o.projectId !== undefined && c.projectId !== o.projectId) return false
  return c.topics.some((t) => (o.topics as string[]).includes(t))
}

/**
 * Reads now, and again whenever it may have changed. A change that arrives
 * during a read makes it read once more, so the last read is never stale.
 */
export function keepFresh(read: () => unknown, o: LiveOptions): () => void {
  let stopped = false
  let busy = false
  let again = false
  let timer: ReturnType<typeof setInterval> | undefined
  const run = async (): Promise<void> => {
    if (stopped) return
    if (busy) {
      again = true
      return
    }
    busy = true
    try {
      await read()
    } catch {
      // The reader shows its own errors; the next read may work.
    }
    busy = false
    if (again) {
      again = false
      void run()
    }
  }
  const schedule = (): void => {
    clearInterval(timer)
    timer = setInterval(() => void run(), live ? (o.everyLive ?? LIVE_INTERVAL) : o.every)
  }
  let wasLive = live
  const listener: Listener = (c) => {
    if (c.live !== wasLive) {
      wasLive = c.live
      schedule()
      if (c.live) void run()
    } else if (changeConcerns(c, o)) {
      void run()
    }
  }
  listeners.add(listener)
  schedule()
  void run()
  return () => {
    stopped = true
    listeners.delete(listener)
    clearInterval(timer)
  }
}

/** Connects this window to the main process. Call once at start. */
export function connectLive(): void {
  const bridge = window.watchfire
  if (!bridge?.onDaemonChange) return
  bridge.onDaemonChange(receiveChange)
  void bridge.isDaemonLive().then((now) => {
    if (now !== live) receiveChange({ live: now, projectId: '', topics: [] })
  })
}
