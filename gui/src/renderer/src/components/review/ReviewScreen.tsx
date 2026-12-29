import { useCallback, useEffect, useRef, useState } from 'react'
import { useFresh } from '../../hooks/useFresh'
import { Check, GitMerge, Loader2, MoreHorizontal, RotateCcw, Undo2 } from 'lucide-react'
import type { Review } from '../../generated/watchfire_pb'
import { getReviewClient } from '../../lib/grpc-client'
import { daemonErrorText, finishedToastText } from '../../lib/finish-actions'
import { formatTaskNumber, cn } from '../../lib/utils'
import { relativeTime, timestampToMs } from '../../lib/relative-time'
import { changesHint, reviewState, sentText, type ReviewAction } from '../../lib/review'
import { useInboxStore } from '../../stores/inbox-store'
import { useSessionsStore } from '../../stores/sessions-store'
import { useTasksStore } from '../../stores/tasks-store'
import { EMPTY_DRAFT, draftKey, useReviewDraftStore } from '../../stores/review-draft-store'
import { VerifyReport } from '../checks/VerifyReport'
import { FinishModal } from '../sessions/FinishModal'
import { PrBadge } from '../sessions/PrBadge'
import { Button } from '../ui/Button'
import { Modal } from '../ui/Modal'
import { useToast } from '../ui/Toast'
import { DiffView } from './DiffView'
import { RunApp } from './RunApp'

interface Props {
  projectId: string
  taskNumber: number
  projectName?: string
  /** Opens the project (or its agent) elsewhere in the app. */
  onOpenProject?: () => void
  onEditTask?: () => void
}

const TONE: Record<string, string> = {
  good: 'text-[var(--wf-success)]',
  bad: 'text-[var(--wf-error)]',
  warn: 'text-[var(--wf-warning)]',
  busy: 'text-sky-400',
  plain: 'text-[var(--wf-text-secondary)]'
}

const LABELS: Record<ReviewAction, string> = {
  reviewed: 'Mark reviewed',
  dismiss: 'Dismiss',
  unreview: 'Mark not reviewed',
  retry: 'Try again',
  changes: 'Request changes',
  undo: 'Undo merge',
  merge: 'Merge',
  merge_anyway: 'Merge anyway',
  finish: 'Other ways to finish',
  discard: 'Discard'
}

const ICONS: Partial<Record<ReviewAction, typeof Check>> = {
  reviewed: Check,
  dismiss: Check,
  retry: RotateCcw,
  undo: Undo2,
  merge: GitMerge,
  merge_anyway: GitMerge
}

/** v12 — everything about one piece of finished work, and what to do with it. */
export function ReviewScreen({ projectId, taskNumber, projectName, onOpenProject, onEditTask }: Props) {
  const [review, setReview] = useState<Review | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState<ReviewAction | null>(null)
  const [confirm, setConfirm] = useState<'undo' | 'discard' | 'merge_anyway' | null>(null)
  const [finishOpen, setFinishOpen] = useState(false)
  const { toast } = useToast()
  const refreshInbox = useInboxStore((s) => s.refresh)
  const setReviewed = useInboxStore((s) => s.setReviewed)
  const finishSession = useSessionsStore((s) => s.finishSession)
  const updateTask = useTasksStore((s) => s.updateTask)
  const fetchTasks = useTasksStore((s) => s.fetchTasks)
  const key = draftKey(projectId, taskNumber)
  const draft = useReviewDraftStore((s) => s.drafts[key] ?? EMPTY_DRAFT)
  const { setMessage, setComment, clear } = useReviewDraftStore.getState()
  const messageBox = useRef<HTMLTextAreaElement | null>(null)

  const load = useCallback(async () => {
    try {
      setReview(await getReviewClient().getReview({ projectId, taskNumber }))
      setError('')
    } catch (err) {
      setError(daemonErrorText(err))
    }
  }, [projectId, taskNumber])

  const running = review?.app?.state === 'running'
  // The output of a running app, and the commits of an agent at work, are not
  // reported as changes.
  const every = running ? 1500 : 4000
  useFresh(load, { topics: ['tasks', 'sessions', 'project'], projectId, every, everyLive: running ? 1500 : 10_000 })
  useEffect(() => void load(), [load])

  const onComment = useCallback((c: Parameters<typeof setComment>[1]) => setComment(key, c), [key, setComment])

  if (!review?.task) {
    return (
      <div className="flex-1 flex items-center justify-center text-sm text-[var(--wf-text-muted)]">
        {error !== '' ? <span role="alert">{error}</span> : <Loader2 size={18} className="animate-spin" aria-label="Loading" />}
      </div>
    )
  }

  const task = review.task
  const name = formatTaskNumber(taskNumber)
  const state = reviewState(task, { merged: review.mergeCommit !== '', active: review.active, targetBranch: review.targetBranch })
  const doneAt = timestampToMs(task.completedAt)
  const canAsk = state.actions.includes('changes')
  const pieces = draft.comments.length + (draft.message.trim() !== '' ? 1 : 0)

  const act = async (action: ReviewAction, fn: () => Promise<string>): Promise<void> => {
    setBusy(action)
    setError('')
    try {
      toast(await fn(), 'success')
    } catch (err) {
      setError(daemonErrorText(err))
    } finally {
      setBusy(null)
      void load()
      void refreshInbox()
      void fetchTasks(projectId)
    }
  }

  const finish = (action: ReviewAction, how: string): Promise<void> =>
    act(action, async () => {
      const t = await finishSession(projectId, taskNumber, how)
      return finishedToastText(name, how, t.prUrl, t.verifyState === 'checking')
    })

  const send = (): Promise<void> =>
    act('changes', async () => {
      const resp = await getReviewClient().requestChanges({
        projectId,
        taskNumber,
        message: draft.message,
        comments: draft.comments
      })
      clear(key)
      return sentText(resp.how, formatTaskNumber(resp.task?.taskNumber ?? taskNumber))
    })

  const run = (action: ReviewAction): void => {
    switch (action) {
      case 'reviewed':
      case 'dismiss':
      case 'unreview':
        void act(action, async () => {
          await setReviewed(projectId, [taskNumber], action !== 'unreview')
          return action === 'unreview' ? `${name} is back in the Inbox` : action === 'dismiss' ? `${name} dismissed` : `${name} reviewed`
        })
        break
      case 'retry':
        void act(action, async () => {
          await updateTask(projectId, taskNumber, { status: 'ready' })
          return `${name} is back in the queue`
        })
        break
      case 'changes':
        messageBox.current?.scrollIntoView({ block: 'center' })
        messageBox.current?.focus()
        break
      case 'merge':
        void finish(action, 'merge')
        break
      case 'finish':
        setFinishOpen(true)
        break
      default:
        setConfirm(action)
    }
  }

  const button = (action: ReviewAction, i: number) => {
    const Icon = action === 'finish' ? MoreHorizontal : ICONS[action]
    const blocked = action === 'undo' ? review.undoBlocked : ''
    return (
      <Button
        key={action}
        size="sm"
        variant={i === 0 && action !== 'unreview' ? 'primary' : action === 'discard' ? 'danger' : 'secondary'}
        disabled={busy !== null || blocked !== ''}
        title={blocked || (action === 'reviewed' ? 'E' : undefined)}
        data-review-action={action}
        onClick={() => run(action)}
      >
        {Icon && <Icon size={13} />}
        {busy === action ? 'Working…' : LABELS[action]}
      </Button>
    )
  }

  return (
    <div className="flex-1 flex flex-col overflow-hidden min-w-0">
      <header className="px-5 py-3 border-b border-[var(--wf-border)]">
        <div className="flex items-start gap-4 flex-wrap">
          <div className="flex-1 min-w-[16rem]">
            <h2 className="font-heading text-lg font-semibold leading-snug">{task.title}</h2>
            <div className="mt-1 flex items-center gap-x-2 gap-y-1 flex-wrap text-xs text-[var(--wf-text-muted)]">
              <span className={cn('font-medium', TONE[state.tone])}>{state.headline}</span>
              <span className="font-mono">{name}</span>
              {projectName &&
                (onOpenProject ? (
                  <button type="button" onClick={onOpenProject} className="underline decoration-dotted hover:text-[var(--wf-text-primary)]">
                    {projectName}
                  </button>
                ) : (
                  <span>{projectName}</span>
                ))}
              {task.agent !== '' && <span>{task.agent}</span>}
              {doneAt !== null && <span>{relativeTime(doneAt)}</span>}
              {task.prUrl !== '' && <PrBadge task={task} />}
              {onEditTask && (
                <button type="button" onClick={onEditTask} className="underline decoration-dotted hover:text-[var(--wf-text-primary)]">
                  Open the task
                </button>
              )}
            </div>
          </div>
          <div className="flex items-center gap-1.5 flex-wrap">{state.actions.map(button)}</div>
        </div>
        {error !== '' && (
          <p role="alert" className="mt-2 text-sm text-[var(--wf-error)] whitespace-pre-wrap">
            {error}
          </p>
        )}
      </header>

      <div className="flex-1 overflow-y-auto px-5 py-4 space-y-5">
        {state.problem !== '' && (
          <p className="text-sm whitespace-pre-wrap select-text rounded-[var(--wf-radius-md)] border border-[var(--wf-error)]/40 bg-[var(--wf-error)]/[0.07] px-3 py-2">
            {state.problem}
          </p>
        )}
        <details className="text-sm">
          <summary className="cursor-pointer font-semibold">What was asked</summary>
          <div className="mt-2 space-y-3 whitespace-pre-wrap select-text text-[var(--wf-text-secondary)] max-w-[75ch]">
            <p>{task.prompt || 'No description'}</p>
            {task.acceptanceCriteria !== '' && <p>{task.acceptanceCriteria}</p>}
          </div>
        </details>
        {task.changeRequest !== '' && (
          <details className="text-sm" open={task.status !== 'done'}>
            <summary className="cursor-pointer font-semibold">Changes you asked for</summary>
            <p className="mt-2 whitespace-pre-wrap select-text text-[var(--wf-text-secondary)] max-w-[75ch]">{task.changeRequest}</p>
          </details>
        )}
        {(review.verify?.status ?? '') !== '' && (
          <section aria-label="Checks">
            <h3 className="mb-2 text-sm font-semibold">
              Checks
              {(review.verify?.attempt ?? 1) > 1 && (
                <span className="ml-2 font-normal text-xs text-[var(--wf-text-muted)]">
                  after {(review.verify?.attempt ?? 1) - 1} {(review.verify?.attempt ?? 1) === 2 ? 'fix' : 'fixes'}
                </span>
              )}
            </h3>
            <VerifyReport result={review.verify} />
          </section>
        )}
        <RunApp projectId={projectId} taskNumber={taskNumber} review={review} onChanged={() => void load()} />
        <DiffView
          projectId={projectId}
          taskNumber={taskNumber}
          version={`${task.updatedAt?.seconds ?? 0}:${review.mergeCommit}:${review.verify?.commit ?? ''}`}
          comments={draft.comments}
          onComment={canAsk ? onComment : undefined}
        />
        {canAsk && (
          <section aria-label="Request changes" className="pb-4">
            <h3 className="mb-2 text-sm font-semibold">Request changes</h3>
            <textarea
              ref={messageBox}
              value={draft.message}
              rows={3}
              aria-label="What should change"
              placeholder="What should change? Comments on lines are sent along."
              onChange={(e) => setMessage(key, e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && (e.metaKey || e.ctrlKey) && pieces > 0) void send()
              }}
              className="w-full max-w-3xl px-3 py-2 rounded-[var(--wf-radius-md)] text-sm bg-[var(--wf-bg-primary)] border border-[var(--wf-border)] focus:outline-none focus:border-fire-500"
            />
            <div className="mt-1.5 flex items-center gap-3 text-xs text-[var(--wf-text-muted)]">
              <Button size="sm" disabled={pieces === 0 || busy !== null} onClick={() => void send()}>
                {draft.comments.length > 0
                  ? `Send with ${draft.comments.length} ${draft.comments.length === 1 ? 'comment' : 'comments'}`
                  : 'Send'}
              </Button>
              <span>{changesHint(task, review.mergeCommit !== '')}</span>
            </div>
          </section>
        )}
      </div>

      <Modal
        open={confirm !== null}
        onClose={() => setConfirm(null)}
        title={confirm === 'undo' ? 'Undo this merge?' : confirm === 'discard' ? 'Discard this work?' : 'Merge without passing checks?'}
        footer={
          <>
            <Button variant="ghost" size="sm" onClick={() => setConfirm(null)}>
              Cancel
            </Button>
            <Button
              size="sm"
              variant={confirm === 'discard' ? 'danger' : 'primary'}
              onClick={() => {
                const action = confirm
                setConfirm(null)
                if (action === 'undo') {
                  void act('undo', async () => {
                    await getReviewClient().undoMerge({ projectId, taskNumber })
                    return `The merge of ${name} was undone`
                  })
                } else if (action === 'discard') void finish('discard', 'discard')
                else if (action === 'merge_anyway') void finish('merge_anyway', 'merge')
              }}
            >
              {confirm ? LABELS[confirm] : ''}
            </Button>
          </>
        }
      >
        <p className="text-sm text-[var(--wf-text-secondary)]">
          {confirm === 'undo'
            ? `A new commit on ${review.targetBranch || 'the checked-out branch'} takes the changes of ${name} back out. The history stays, and you can send the task back to an agent afterwards.`
            : confirm === 'discard'
              ? `The branch and worktree of ${name} are deleted. Work that was not merged or pushed is lost.`
              : `The work of ${name} lands on ${review.targetBranch || 'the checked-out branch'} as it is. It did not pass, and it is not checked again.`}
        </p>
      </Modal>
      <FinishModal
        open={finishOpen}
        onClose={() => {
          setFinishOpen(false)
          void load()
          void refreshInbox()
        }}
        projectId={projectId}
        taskNumber={taskNumber}
        title={task.title}
        branch={task.branch}
        checksFailed={task.verifyState === 'failed'}
      />
    </div>
  )
}
