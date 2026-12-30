const LEFT_KEY = 'wf-inbox-left-at'
const AWAY_MS = 10 * 60 * 1000

let since = 0
const listeners = new Set<() => void>()

/** When the user left, if they were away for a while; 0 otherwise. */
export function awaySince(): number {
  return since
}

export function onAwayChange(listener: () => void): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

export function hideAway(): void {
  set(0)
}

function set(value: number): void {
  since = value
  listeners.forEach((l) => l())
}

/**
 * Notes when the user leaves Watchfire and comes back. It belongs to the
 * window, not to a page: going from one page to another is not leaving. The
 * windows share the time, so going from one to another is not leaving either.
 */
export function trackAway(): void {
  const leave = (): void => {
    try {
      localStorage.setItem(LEFT_KEY, String(Date.now()))
    } catch {
      /* storage unavailable — ignore */
    }
  }
  const back = (): void => {
    try {
      const left = Number(localStorage.getItem(LEFT_KEY)) || 0
      localStorage.removeItem(LEFT_KEY)
      if (left > 0 && Date.now() - left > AWAY_MS) set(left)
    } catch {
      /* storage unavailable — ignore */
    }
  }
  back()
  window.addEventListener('blur', leave)
  window.addEventListener('pagehide', leave)
  window.addEventListener('focus', back)
}
