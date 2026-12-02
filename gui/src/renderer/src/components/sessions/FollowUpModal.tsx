import { useEffect, useState } from 'react'
import { Modal } from '../ui/Modal'
import { Button } from '../ui/Button'
import { useToast } from '../ui/Toast'
import { useSessionsStore } from '../../stores/sessions-store'
import { daemonErrorText } from '../../lib/finish-actions'
import { FOLLOW_UP_PROMPT_HINT } from '../../lib/pull-requests'
import { formatTaskNumber } from '../../lib/utils'

interface Props {
  open: boolean
  onClose: () => void
  projectId: string
  taskNumber: number
  title?: string
  prLabel?: string
}

/**
 * v11 — open a follow-up session on a task's pull request: a hand-started
 * session on the PR's branch. The daemon puts the failing checks and review
 * feedback into the prompt itself; the textarea is for anything extra. On
 * submit the terminal attaches to the new session, as New session does.
 * A refusal (PR merged/closed, follow-up already running, gh unavailable)
 * is shown verbatim.
 */
export function FollowUpModal({ open, onClose, projectId, taskNumber, title, prLabel }: Props) {
  const startFollowUp = useSessionsStore((s) => s.startFollowUp)
  const { toast } = useToast()
  const [prompt, setPrompt] = useState('')
  const [starting, setStarting] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (!open) {
      setPrompt('')
      setError(null)
    }
  }, [open])

  const handleStart = async () => {
    setStarting(true)
    setError(null)
    try {
      await startFollowUp(projectId, taskNumber, { prompt: prompt.trim() })
      toast(`Follow-up to ${formatTaskNumber(taskNumber)} started`, 'success')
      onClose()
    } catch (err) {
      setError(daemonErrorText(err))
    } finally {
      setStarting(false)
    }
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={`Follow up on ${prLabel || formatTaskNumber(taskNumber)}`}
      footer={
        <>
          <Button variant="ghost" size="sm" onClick={onClose}>
            Cancel
          </Button>
          <Button size="sm" onClick={handleStart} disabled={starting}>
            {starting ? 'Starting…' : 'Start follow-up'}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        {title && (
          <p className="text-sm text-[var(--wf-text-primary)]">
            <span className="font-mono text-xs text-[var(--wf-text-muted)] mr-2">
              {formatTaskNumber(taskNumber)}
            </span>
            {title}
          </p>
        )}
        <p className="text-xs text-[var(--wf-text-muted)]">
          Starts a session on the pull request's branch. When it is done, pushing
          the branch updates the pull request.
        </p>
        <div>
          <label
            htmlFor="follow-up-prompt"
            className="block text-sm font-medium text-[var(--wf-text-secondary)] mb-1.5"
          >
            Instructions
          </label>
          <textarea
            id="follow-up-prompt"
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            onKeyDown={(e) => {
              if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && !starting) void handleStart()
            }}
            placeholder={FOLLOW_UP_PROMPT_HINT}
            autoFocus
            rows={4}
            className="w-full resize-y p-3 text-sm rounded-[var(--wf-radius-md)] bg-[var(--wf-bg-primary)] border border-[var(--wf-border)] text-[var(--wf-text-primary)] placeholder-[var(--wf-text-muted)] focus:outline-none focus:border-fire-500 transition-colors"
          />
          <p className="mt-1.5 text-xs text-[var(--wf-text-muted)]">{FOLLOW_UP_PROMPT_HINT}</p>
        </div>
        {error && (
          <p className="text-xs text-red-400 break-words whitespace-pre-wrap" role="alert">
            {error}
          </p>
        )}
      </div>
    </Modal>
  )
}
