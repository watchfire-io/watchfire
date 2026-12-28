import { useEffect, useState } from 'react'
import type { VerifyResult } from '../../generated/watchfire_pb'
import { getTaskClient } from '../../lib/grpc-client'
import { checkDuration, checkStatusLabel } from '../../lib/checks'
import { cn } from '../../lib/utils'

interface Props {
  projectId: string
  taskNumber: number
}

const OUTPUT_CLASS =
  'mt-1.5 max-h-56 overflow-auto rounded-[var(--wf-radius-md)] bg-[var(--wf-bg-primary)] border border-[var(--wf-border)] p-2 text-[11px] leading-relaxed font-mono whitespace-pre-wrap break-words text-[var(--wf-text-secondary)]'

/** v12 — how a task's latest verification went, with the output of what failed. */
export function VerifyReport({ projectId, taskNumber }: Props) {
  const [result, setResult] = useState<VerifyResult | null>(null)

  useEffect(() => {
    let cancelled = false
    setResult(null)
    getTaskClient()
      .getVerifyResult({ projectId, taskNumber })
      .then((r) => {
        if (!cancelled) setResult(r)
      })
      .catch(() => {})
    return () => {
      cancelled = true
    }
  }, [projectId, taskNumber])

  if (!result || result.status === '') return null
  return (
    <div className="space-y-2">
      {result.conflicts.length > 0 && (
        <div className="text-xs text-[var(--wf-text-secondary)]">
          <span className="text-red-400">Conflicts with the target branch</span>
          <ul className="mt-1 font-mono">
            {result.conflicts.map((f) => (
              <li key={f}>{f}</li>
            ))}
          </ul>
        </div>
      )}
      {result.checks.map((c) => {
        const bad = c.status === 'failed' || c.status === 'timed_out'
        return (
          <details key={c.name} open={bad} className="text-xs">
            <summary className="cursor-pointer text-[var(--wf-text-primary)]">
              {c.name}
              <span className={cn('ml-2', bad ? 'text-red-400' : 'text-[var(--wf-text-muted)]')}>
                {checkStatusLabel(c.status)} · {checkDuration(c.durationMs)}
              </span>
            </summary>
            <pre className={OUTPUT_CLASS}>{c.output || 'No output'}</pre>
          </details>
        )
      })}
      {result.review && (
        <details open={result.review.status === 'failed'} className="text-xs">
          <summary className="cursor-pointer text-[var(--wf-text-primary)]">
            Review by {result.review.agent}
            <span
              className={cn('ml-2', result.review.status === 'failed' ? 'text-red-400' : 'text-[var(--wf-text-muted)]')}
            >
              {result.review.error ? `Not reviewed: ${result.review.error}` : checkStatusLabel(result.review.status)}
            </span>
          </summary>
          {result.review.text !== '' && <pre className={OUTPUT_CLASS}>{result.review.text}</pre>}
        </details>
      )}
    </div>
  )
}
