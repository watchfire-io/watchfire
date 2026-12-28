import { useState, useEffect } from 'react'
import { ExternalLink, GitBranch } from 'lucide-react'
import { Modal } from '../ui/Modal'
import { Button } from '../ui/Button'
import { FinishActions } from './FinishActions'
import { VerifyReport } from '../checks/VerifyReport'
import { finishedText } from '../../lib/finish-actions'
import { formatTaskNumber } from '../../lib/utils'

interface Props {
  open: boolean
  onClose: () => void
  projectId: string
  taskNumber: number
  title?: string
  branch?: string
  finishError?: string
  running?: boolean
  /** v12 — the work did not pass its checks: show why, and offer a retry. */
  checksFailed?: boolean
  onRetry?: () => void
}

/**
 * v11 — the finish menu for one task / session, opened from a "Needs finish"
 * badge or a Sessions row's "Finish…" action. Same six actions as the bar
 * above the terminal; on success it shows the PR link when there is one.
 */
export function FinishModal({ open, onClose, projectId, taskNumber, title, branch, finishError, running, checksFailed, onRetry }: Props) {
  const [done, setDone] = useState<{ action: string; prUrl: string; checking: boolean } | null>(null)

  useEffect(() => {
    if (!open) setDone(null)
  }, [open])

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={`Finish ${formatTaskNumber(taskNumber)}`}
      footer={
        <>
          <Button variant="ghost" size="sm" onClick={onClose}>
            {done ? 'Close' : 'Not now'}
          </Button>
          {checksFailed && !done && onRetry && (
            <Button size="sm" onClick={onRetry} title="Back to Ready; the next agent starts from what failed">
              Queue another try
            </Button>
          )}
        </>
      }
    >
      <div className="space-y-3">
        {title && <p className="text-sm text-[var(--wf-text-primary)]">{title}</p>}
        {branch && (
          <p className="flex items-center gap-1.5 text-xs text-[var(--wf-text-muted)]">
            <GitBranch size={12} className="shrink-0" />
            <span className="font-mono break-all">{branch}</span>
          </p>
        )}
        {done ? (
          <div className="rounded-[var(--wf-radius-md)] border border-emerald-700/40 bg-emerald-900/20 px-3 py-2 text-sm text-emerald-300">
            {finishedText(done.action, done.prUrl !== '', done.checking)}
            {done.prUrl !== '' && (
              <a
                href={done.prUrl}
                target="_blank"
                rel="noreferrer"
                className="ml-2 inline-flex items-center gap-1 underline hover:text-emerald-200 break-all"
              >
                {done.prUrl}
                <ExternalLink size={12} className="shrink-0" />
              </a>
            )}
          </div>
        ) : (
          <>
            {checksFailed && <VerifyReport projectId={projectId} taskNumber={taskNumber} />}
            <p className="text-xs text-[var(--wf-text-muted)]">
              {checksFailed
                ? 'This work did not pass. Merging, pushing or opening a pull request now takes it as it is, without checking again.'
                : running
                ? 'The agent is still running on this work; it is stopped before the action runs.'
                : 'The agent is done. Choose what happens to the branch and worktree.'}
            </p>
            <FinishActions
              projectId={projectId}
              taskNumber={taskNumber}
              finishError={finishError}
              running={running}
              onFinished={(task, action) => setDone({ action, prUrl: task.prUrl ?? '', checking: task.verifyState === 'checking' })}
            />
          </>
        )}
      </div>
    </Modal>
  )
}
