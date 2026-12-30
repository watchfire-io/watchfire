import { useSyncExternalStore } from 'react'
import { X } from 'lucide-react'
import { awaySince, hideAway, onAwayChange } from '../../lib/away'
import { whileAwayText } from '../../lib/review'
import { useInboxStore } from '../../stores/inbox-store'

/** What finished while nobody was looking at Watchfire. */
export function AwayNote() {
  const items = useInboxStore((s) => s.items)
  const since = useSyncExternalStore(onAwayChange, awaySince)
  const text = since > 0 ? whileAwayText(items, since) : ''
  if (text === '') return null
  return (
    <div role="status" className="flex items-center gap-3 mx-4 mb-3 px-4 py-2.5 rounded-[var(--wf-radius-md)] bg-fire-500/10 text-sm">
      <span className="flex-1">
        While you were away, since {new Date(since).toLocaleString(undefined, { weekday: 'short', hour: '2-digit', minute: '2-digit' })}: {text}.
      </span>
      <button type="button" aria-label="Hide" onClick={hideAway} className="text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]">
        <X size={14} />
      </button>
    </div>
  )
}
