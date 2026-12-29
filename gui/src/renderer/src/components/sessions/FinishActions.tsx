import { useEffect, useState } from 'react'
import type { Task } from '../../generated/watchfire_pb'
import { useSessionsStore } from '../../stores/sessions-store'
import { useTasksStore } from '../../stores/tasks-store'
import { FOLLOW_UP_FINISH_HINT, FOLLOW_UP_PRIMARY_ACTION } from '../../lib/pull-requests'
import { Button } from '../ui/Button'
import { Modal } from '../ui/Modal'
import { useToast } from '../ui/Toast'
import { FINISH_ACTIONS, daemonErrorText, finishedToastText } from '../../lib/finish-actions'
import { formatTaskNumber } from '../../lib/utils'

interface Props {
  projectId: string
  taskNumber: number
  /** Why an earlier finish attempt was not carried out (from the daemon). */
  finishError?: string
  /** True while an agent is still running on this work (it is stopped first). */
  running?: boolean
  onFinished?: (task: Task, action: string) => void
}

/**
 * v11 — the six finish actions for a piece of finished (or hand-started)
 * work, as buttons. Shared by the finish bar above the terminal and the
 * finish menu opened from a task / session row.
 *
 * A failed FinishSession means the action was NOT carried out and the work
 * is still waiting: the daemon's message is shown inline and the buttons
 * stay. Discard is destructive and sits behind a confirm.
 */
export function FinishActions({ projectId, taskNumber, finishError, running, onFinished }: Props) {
  const finishSession = useSessionsStore((s) => s.finishSession)
  const { toast } = useToast()
  // v11 — a follow-up session works on an existing PR's branch: pushing is
  // the natural finish (it updates the PR), so that button leads.
  const isFollowUp = useTasksStore(
    (s) => (s.tasks[projectId]?.find((t) => t.taskNumber === taskNumber)?.followUpOf ?? 0) > 0
  )
  const [busy, setBusy] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [confirmDiscard, setConfirmDiscard] = useState(false)

  // A different piece of work: forget the previous attempt's local error.
  useEffect(() => {
    setError(null)
    setConfirmDiscard(false)
  }, [projectId, taskNumber])

  const run = async (action: string) => {
    setBusy(action)
    setError(null)
    try {
      const task = await finishSession(projectId, taskNumber, action)
      toast(finishedToastText(formatTaskNumber(taskNumber), action, task.prUrl, task.verifyState === 'checking'), 'success')
      onFinished?.(task, action)
    } catch (err) {
      setError(daemonErrorText(err))
    } finally {
      setBusy(null)
    }
  }

  const shownError = error ?? ((finishError ?? '') !== '' ? finishError : null)

  return (
    <div className="flex flex-col gap-1.5 min-w-0">
      <div className="flex items-center gap-1 flex-wrap">
        {FINISH_ACTIONS.map(({ action, label, destructive, title }) => (
          <Button
            key={action}
            size="sm"
            variant={
              destructive
                ? 'danger'
                : isFollowUp && action === FOLLOW_UP_PRIMARY_ACTION
                  ? 'primary'
                  : 'secondary'
            }
            disabled={busy !== null}
            title={title}
            onClick={() => (destructive ? setConfirmDiscard(true) : run(action))}
          >
            {busy === action ? 'Working…' : label}
          </Button>
        ))}
      </div>
      {isFollowUp && (
        <p className="text-xs text-[var(--wf-text-muted)]">{FOLLOW_UP_FINISH_HINT}</p>
      )}
      {shownError && (
        <p className="text-xs text-red-400 break-words" role="alert">
          {shownError}
        </p>
      )}

      <Modal
        open={confirmDiscard}
        onClose={() => setConfirmDiscard(false)}
        title="Discard this work?"
        footer={
          <>
            <Button variant="ghost" size="sm" onClick={() => setConfirmDiscard(false)}>
              Cancel
            </Button>
            <Button
              variant="danger"
              size="sm"
              onClick={() => {
                setConfirmDiscard(false)
                void run('discard')
              }}
            >
              Discard
            </Button>
          </>
        }
      >
        <p className="text-sm text-[var(--wf-text-secondary)]">
          This deletes the worktree and the branch for{' '}
          <strong>{formatTaskNumber(taskNumber)}</strong>. Any work that was not
          pushed or merged is <strong>lost</strong>.
          {running ? ' The agent still running on it is stopped first.' : ''}
        </p>
      </Modal>
    </div>
  )
}
