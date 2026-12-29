import { useEffect, useState } from 'react'
import { X } from 'lucide-react'
import { whileAwayText } from '../../lib/review'
import { useInboxStore } from '../../stores/inbox-store'

const AWAY_KEY = 'wf-inbox-left-at'
const AWAY_MS = 10 * 60 * 1000

function readAway(): number {
  try {
    return Number(localStorage.getItem(AWAY_KEY)) || 0
  } catch {
    return 0
  }
}

/** What finished while nobody was looking at Watchfire. */
export function AwayNote() {
  const items = useInboxStore((s) => s.items)
  const [since, setSince] = useState(() => {
    const left = readAway()
    return left > 0 && Date.now() - left > AWAY_MS ? left : 0
  })
  useEffect(() => {
    const leave = (): void => {
      try {
        localStorage.setItem(AWAY_KEY, String(Date.now()))
      } catch {
        /* storage unavailable — ignore */
      }
    }
    const back = (): void => {
      const left = readAway()
      if (left > 0 && Date.now() - left > AWAY_MS) setSince(left)
    }
    window.addEventListener('blur', leave)
    window.addEventListener('pagehide', leave)
    window.addEventListener('focus', back)
    return () => {
      leave()
      window.removeEventListener('blur', leave)
      window.removeEventListener('pagehide', leave)
      window.removeEventListener('focus', back)
    }
  }, [])
  const text = since > 0 ? whileAwayText(items, since) : ''
  if (text === '') return null
  return (
    <div role="status" className="flex items-center gap-3 mx-4 mb-3 px-4 py-2.5 rounded-[var(--wf-radius-md)] bg-fire-500/10 text-sm">
      <span className="flex-1">
        While you were away, since {new Date(since).toLocaleString(undefined, { weekday: 'short', hour: '2-digit', minute: '2-digit' })}: {text}.
      </span>
      <button type="button" aria-label="Hide" onClick={() => setSince(0)} className="text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]">
        <X size={14} />
      </button>
    </div>
  )
}
