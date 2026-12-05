import { useState } from 'react'
import { AlertTriangle, X } from 'lucide-react'
import { useDaemonStore } from '../stores/daemon-store'
import { daemonIsOutdated, DAEMON_OUTDATED_MESSAGE } from '../lib/api-level'

/**
 * v11 — small, non-blocking notice shown when the connected daemon is older
 * than this app (apiLevel < 11). Everything pre-v11 keeps working against
 * such a daemon; the v11 surfaces are simply hidden until it is restarted.
 * Renders nothing while the level is unknown or current.
 */
export function DaemonOutdatedBanner() {
  const apiLevel = useDaemonStore((s) => s.apiLevel)
  const version = useDaemonStore((s) => s.version)
  const [dismissed, setDismissed] = useState(false)

  if (!daemonIsOutdated(apiLevel) || dismissed) return null

  return (
    <div className="mx-4 mb-2 px-4 py-2 rounded-[var(--wf-radius-lg)] bg-amber-900/20 border border-amber-700/40 flex items-center gap-3 text-xs text-amber-200">
      <AlertTriangle size={14} className="shrink-0 text-amber-400" />
      <span className="flex-1" title={version ? `Daemon version ${version}` : undefined}>
        {DAEMON_OUTDATED_MESSAGE}
      </span>
      <button
        onClick={() => setDismissed(true)}
        title="Dismiss"
        className="text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)] transition-colors"
      >
        <X size={14} />
      </button>
    </div>
  )
}
