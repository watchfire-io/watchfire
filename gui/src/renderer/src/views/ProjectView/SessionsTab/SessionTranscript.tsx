import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { ArrowLeft, Loader2, Play, Trash2 } from 'lucide-react'
import { useLogsStore } from '../../../stores/logs-store'
import { useSessionsStore } from '../../../stores/sessions-store'
import { useSessionsSupported } from '../../../stores/daemon-store'
import { daemonErrorText } from '../../../lib/finish-actions'
import { useToast } from '../../../components/ui/Toast'
import {
  historyDuration,
  historyEmpty,
  historyInterrupted,
  historyResumable,
  historyTitle,
  historyWhen
} from '../../../lib/session-history'
import { formatTokens } from '../../../lib/insights-rollup'
import { isTranscript } from '../../../lib/transcript'
import { formatSpan, groupConversations } from '../../../lib/conversations'
import { TranscriptView } from '../../../components/sessions/TranscriptView'

interface Props {
  projectId: string
  logId: string
}

/**
 * v11 — a finished session, read-only. Shown in place of the live terminal
 * when a row of the Sessions tab's History is picked. The transcript comes
 * from the session log on disk, so it is available after a restart.
 *
 * Resume starts a new live session that continues this conversation, in the
 * folder it ran in; the terminal then shows it in place of the transcript.
 */
export function SessionTranscript({ projectId, logId }: Props) {
  const logs = useLogsStore((s) => s.logs[projectId])
  const log = logs?.find((l) => l.logId === logId)
  // Every run of this conversation: the session shown and the ones it
  // resumed. They are deleted together and their totals are shown as one.
  const conversation = log
    ? groupConversations(logs ?? []).find((c) => c.runs.some((r) => r.logId === logId))
    : undefined
  const getLogContent = useLogsStore((s) => s.getLogContent)
  const deleteLog = useLogsStore((s) => s.deleteLog)
  const selectHistory = useLogsStore((s) => s.selectHistory)
  const { toast } = useToast()
  const [content, setContent] = useState<string | null>(null)
  const [failed, setFailed] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const resumeFromHistory = useSessionsStore((s) => s.resumeFromHistory)
  const sessionsSupported = useSessionsSupported()
  const [resuming, setResuming] = useState(false)
  // A chat nobody typed into has no conversation — only the agent's start
  // screen, captured raw from the terminal. That is noise, so it is opt-in.
  const empty = log !== undefined && historyEmpty(log)
  const [showRaw, setShowRaw] = useState(false)
  useEffect(() => setShowRaw(false), [logId])
  const canResume = sessionsSupported && log !== undefined && historyResumable(log)

  const resume = async () => {
    setResuming(true)
    try {
      await resumeFromHistory(projectId, logId)
      toast('Session resumed', 'success')
      // Back to the live terminal, which is now attached to it.
      selectHistory(projectId, '')
    } catch (err) {
      toast(daemonErrorText(err), 'error')
    } finally {
      setResuming(false)
    }
  }

  useEffect(() => {
    let cancelled = false
    setContent(null)
    setFailed(false)
    getLogContent(projectId, logId)
      .then((c) => {
        if (!cancelled) setContent(c)
      })
      .catch(() => {
        if (!cancelled) setFailed(true)
      })
    return () => {
      cancelled = true
    }
  }, [projectId, logId, getLogContent])

  // Open at the end, like a terminal: the last thing said is what a
  // returning reader wants, and where a resumed session picks up.
  const scrollRef = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    const el = scrollRef.current
    if (el && content !== null) el.scrollTop = el.scrollHeight
  }, [content, showRaw])

  const close = () => selectHistory(projectId, '')

  const remove = async () => {
    if (!window.confirm('Delete this session from history? This cannot be undone.')) return
    setDeleting(true)
    try {
      // The run on screen goes last: deleting it clears the selection.
      const ids = (conversation?.runs.map((r) => r.logId) ?? [logId]).filter((id) => id !== logId)
      for (const id of [...ids, logId]) await deleteLog(projectId, id)
      toast('Session deleted from history', 'success')
    } catch (err) {
      toast(`Failed to delete session: ${String(err)}`, 'error')
    } finally {
      setDeleting(false)
    }
  }

  const meta = log
    ? [
        historyInterrupted(log) ? 'Stopped' : 'Ended',
        historyWhen(log),
        conversation ? formatSpan(conversation.durationMs) : historyDuration(log),
        log.agent,
        (conversation?.tokens ?? Number(log.tokens)) > 0
          ? `${formatTokens(conversation?.tokens ?? log.tokens)} tokens`
          : '',
        conversation && conversation.runs.length > 1 ? `resumed ${conversation.runs.length - 1}×` : ''
      ]
        .filter(Boolean)
        .join(' · ')
    : ''

  return (
    <div className="flex flex-col h-full min-h-0">
      <div className="flex items-center gap-2 px-3 py-2 border-b border-[var(--wf-border)]">
        <button
          type="button"
          onClick={close}
          title="Back to the live terminal"
          className="text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)] transition-colors"
        >
          <ArrowLeft size={16} />
        </button>
        <div className="flex-1 min-w-0">
          <div className="text-xs font-medium truncate">
            {log ? historyTitle(conversation?.first ?? log) : 'Session'}
            <span className="ml-2 font-normal text-[var(--wf-text-muted)]">
              {empty ? 'Ended · nothing was said' : 'Finished · read-only'}
            </span>
          </div>
          <div className="text-[10px] text-[var(--wf-text-muted)] truncate">{meta}</div>
        </div>
        {canResume && (
          <button
            type="button"
            onClick={resume}
            disabled={resuming}
            title="Continue this conversation in a live session, in the folder it ran in"
            className="inline-flex items-center gap-1 px-2 py-1 text-xs font-medium rounded-[var(--wf-radius-md)] bg-fire-500 text-white hover:bg-fire-400 transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
          >
            {resuming ? <Loader2 size={12} className="animate-spin" /> : <Play size={12} />}
            Resume
          </button>
        )}
        <button
          type="button"
          onClick={remove}
          disabled={deleting}
          title="Delete this session from history"
          className="p-1 text-[var(--wf-text-muted)] hover:text-[var(--wf-error)] transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
        >
          {deleting ? <Loader2 size={14} className="animate-spin" /> : <Trash2 size={14} />}
        </button>
      </div>
      {empty && !showRaw ? (
        <div className="flex-1 flex flex-col items-center justify-center gap-2 p-6 text-center">
          <p className="text-sm text-[var(--wf-text-secondary)]">
            This chat was opened and closed without anything being said.
          </p>
          <p className="text-xs text-[var(--wf-text-muted)]">
            There is no conversation to read or resume.
          </p>
          <button
            type="button"
            onClick={() => setShowRaw(true)}
            className="mt-1 text-xs text-[var(--wf-text-muted)] underline hover:text-[var(--wf-text-primary)] transition-colors"
          >
            Show the raw terminal output
          </button>
        </div>
      ) : (
      <div ref={scrollRef} className="flex-1 min-h-0 overflow-auto">
        {content !== null && !failed && isTranscript(content) ? (
          <TranscriptView content={content} />
        ) : (
          // No conversation to draw: a raw terminal capture, or a status line.
          <pre className="p-3 text-xs font-mono text-[var(--wf-text-secondary)] whitespace-pre-wrap">
            {failed
              ? 'Could not load this session’s transcript.'
              : content === null
                ? 'Loading…'
                : content || 'This session left no output.'}
          </pre>
        )}
      </div>
      )}
    </div>
  )
}
