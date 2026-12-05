import { usePanelResize } from '../../../hooks/usePanelResize'
import { ModesControl } from '../ModesControl'
import { WildfireControl } from '../WildfireControl'
import { NewSessionButton } from './NewSessionModal'
import { SessionsList } from './SessionsList'
import { SessionTerminal } from './SessionTerminal'
import { SessionTranscript } from './SessionTranscript'
import { useLogsStore } from '../../../stores/logs-store'

interface Props {
  projectId: string
}

/**
 * v11 — the project's Sessions tab. A session is an agent at work in this
 * project, and there are two kinds:
 *
 *  - Interactive — the user chats with it. Started with "New session",
 *    where the user picks the main checkout or a new worktree. The project's
 *    chat is the first of these.
 *  - Automated — it runs by itself. Wildfire, Run All, Generate and Plan
 *    each start one from the toolbar; running a task starts one too.
 *
 * Sessions that have ended stay listed under History (read from the
 * session logs, so they survive a restart).
 *
 * Layout: a toolbar that starts sessions of either kind, the list of
 * sessions on the left, and on the right the picked session's terminal — or,
 * for a past session, its transcript.
 */
export function SessionsTab({ projectId }: Props) {
  const { width, handleDragStart } = usePanelResize({
    storageKey: 'wf-sessions-list-width',
    defaultWidth: 300,
    minWidth: 220,
    maxWidth: 520,
    side: 'left'
  })
  const historyId = useLogsStore((s) => s.selectedHistory[projectId] ?? '')

  return (
    <div className="flex-1 flex flex-col overflow-hidden min-h-0">
      {/* Start a session. Interactive on the left; the automated modes —
          Wildfire leading them, fire-orange and confirm-gated — on the
          right. Live run state (phase, current task, stop) stays in the
          project header's RunStatusLine. */}
      <div className="flex items-center gap-2 px-3 py-2 border-b border-[var(--wf-border)] flex-wrap">
        <NewSessionButton projectId={projectId} variant="primary" className="shrink-0" />
        <div className="ml-auto flex items-center gap-1">
          <span className="mr-1 text-[11px] uppercase tracking-wider text-[var(--wf-text-muted)]">
            Automate
          </span>
          <WildfireControl projectId={projectId} />
          <ModesControl projectId={projectId} layout="row" />
        </div>
      </div>

      <div className="flex-1 flex overflow-hidden min-h-0">
        <div
          className="shrink-0 flex flex-col overflow-hidden border-r border-[var(--wf-border)]"
          style={{ width }}
        >
          <SessionsList projectId={projectId} />
        </div>
        <div
          onMouseDown={handleDragStart}
          title="Drag to resize"
          className="shrink-0 w-1 group relative cursor-col-resize"
        >
          <div className="absolute inset-y-0 left-1/2 -translate-x-1/2 w-0.5 opacity-0 group-hover:opacity-100 bg-[var(--wf-accent)] transition-opacity" />
        </div>
        <div className="flex-1 flex flex-col overflow-hidden min-w-0">
          {historyId ? (
            <SessionTranscript projectId={projectId} logId={historyId} />
          ) : (
            <SessionTerminal projectId={projectId} />
          )}
        </div>
      </div>
    </div>
  )
}
