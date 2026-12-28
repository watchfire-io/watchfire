import { useState } from 'react'
import { ExternalLink, Play, Square } from 'lucide-react'
import type { AppRun, Review } from '../../generated/watchfire_pb'
import { getReviewClient } from '../../lib/grpc-client'
import { daemonErrorText } from '../../lib/finish-actions'
import { sentence } from '../../lib/review'
import { Button } from '../ui/Button'

interface Props {
  projectId: string
  taskNumber: number
  review: Review
  onChanged: () => void
}

/** v12 — runs the project's app on this task's work, to try it. */
export function RunApp({ projectId, taskNumber, review, onChanged }: Props) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const app = review.app
  const running = app?.state === 'running'

  if (review.runCommand === '') {
    return (
      <p className="text-xs text-[var(--wf-text-muted)]">
        To try work from here, set the command that starts your app in the project’s Settings, under Checks.
      </p>
    )
  }

  const call = async (fn: () => Promise<AppRun>): Promise<void> => {
    setBusy(true)
    setError('')
    try {
      await fn()
      onChanged()
    } catch (err) {
      setError(daemonErrorText(err))
    } finally {
      setBusy(false)
    }
  }
  const id = { projectId, taskNumber }

  return (
    <section aria-label="Try it" className="text-xs">
      <div className="flex items-center gap-2 flex-wrap">
        {running ? (
          <Button size="sm" variant="secondary" disabled={busy} onClick={() => void call(() => getReviewClient().stopApp(id))}>
            <Square size={12} /> Stop the app
          </Button>
        ) : (
          <Button
            size="sm"
            variant="secondary"
            disabled={busy || review.runBlocked !== ''}
            onClick={() => void call(() => getReviewClient().startApp(id))}
          >
            <Play size={12} /> Run the app
          </Button>
        )}
        {running && app.url !== '' && (
          <a href={app.url} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1 text-fire-400 underline">
            {app.url} <ExternalLink size={11} />
          </a>
        )}
        <span className="text-[var(--wf-text-muted)]">
          {review.runBlocked !== '' ? (
            sentence(review.runBlocked)
          ) : running ? (
            app.url === '' ? 'Starting…' : ''
          ) : app?.state === 'failed' ? (
            <span className="text-[var(--wf-error)]">It ended with exit code {app.exitCode}</span>
          ) : (
            <code className="text-[11px]">{review.runCommand}</code>
          )}
        </span>
      </div>
      {error !== '' && (
        <p role="alert" className="mt-1 text-[var(--wf-error)]">
          {error}
        </p>
      )}
      {app && app.output !== '' && (
        <details open={app.state === 'failed'} className="mt-2">
          <summary className="cursor-pointer text-[var(--wf-text-muted)]">Output</summary>
          <pre className="mt-1 max-h-48 overflow-auto p-2 rounded-[var(--wf-radius-md)] border border-[var(--wf-border)] bg-[var(--wf-bg-primary)] font-mono text-[11px] whitespace-pre-wrap break-words select-text">
            {app.output}
          </pre>
        </details>
      )}
    </section>
  )
}
