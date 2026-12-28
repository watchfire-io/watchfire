import { agentGaveUp } from '../../../lib/review'
import { useEffect, useState } from 'react'
import { Play, MoreHorizontal, ArrowUp, ArrowDown, Trash2, CheckCircle, GripVertical, GitPullRequest, CornerDownRight } from 'lucide-react'
import { useSortable } from '@dnd-kit/sortable'
import { CSS } from '@dnd-kit/utilities'
import type { Task } from '../../../generated/watchfire_pb'
import { useAppStore } from '../../../stores/app-store'
import { useTasksStore } from '../../../stores/tasks-store'
import { useAgentStore } from '../../../stores/agent-store'
import { useAgentsStore } from '../../../stores/agents-store'
import { useProjectsStore } from '../../../stores/projects-store'
import { useSessionsStore } from '../../../stores/sessions-store'
import { useChecksSupported, useSessionsSupported } from '../../../stores/daemon-store'
import { canStartTask, shouldRunAlongside } from '../../../lib/workflow'
import { FinishModal } from '../../../components/sessions/FinishModal'
import { PrBadge } from '../../../components/sessions/PrBadge'
import { FollowUpModal } from '../../../components/sessions/FollowUpModal'
import { canFollowUp, followUpProminent, prBadge } from '../../../lib/pull-requests'
import { verifyBadge } from '../../../lib/checks'
import { TaskStatusBadge } from '../../../components/TaskStatusBadge'
import { AgentOverrideBadge } from '../../../components/AgentBadge'
import { formatTaskNumber, cn } from '../../../lib/utils'
import { useToast } from '../../../components/ui/Toast'
import { TaskModal } from './TaskModal'

interface Props {
  task: Task
  projectId: string
  sortable?: boolean
}

export function TaskItem({ task, projectId, sortable }: Props) {
  const updateTask = useTasksStore((s) => s.updateTask)
  const deleteTask = useTasksStore((s) => s.deleteTask)
  const startAgent = useAgentStore((s) => s.startAgent)
  const agentStatus = useAgentStore((s) => s.statuses[projectId])
  const project = useProjectsStore((s) =>
    s.projects.find((p) => p.projectId === projectId)
  )
  const agents = useAgentsStore((s) => s.agents)
  const ensureAgentsLoaded = useAgentsStore((s) => s.ensureLoaded)
  const { toast } = useToast()
  const [showMenu, setShowMenu] = useState(false)
  const [editOpen, setEditOpen] = useState(false)
  // A finished task opens where its result is.
  const reviewable = useChecksSupported() && task.status === 'done'
  const requestFocus = useAppStore((s) => s.requestFocus)
  const open = (): void => {
    if (reviewable) requestFocus({ projectId, target: 'review', taskNumber: task.taskNumber })
    else setEditOpen(true)
  }
  const [finishOpen, setFinishOpen] = useState(false)
  const [followUpOpen, setFollowUpOpen] = useState(false)
  // v11 — false against a pre-v11 daemon, which also never sets the fields
  // the new badges read, so the row is then exactly the v10 row.
  const sessionsSupported = useSessionsSupported()
  const taskSession = useSessionsStore((s) =>
    s.byProject[projectId]?.find((x) => x.taskNumber === task.taskNumber)
  )
  const attachSession = useSessionsStore((s) => s.attach)
  const fetchSessions = useSessionsStore((s) => s.fetchProject)

  const override = (task.agent ?? '').trim()
  const projectDefault = (project?.defaultAgent ?? '').trim()
  const showBadge = override !== '' && override !== projectDefault

  useEffect(() => {
    if (showBadge) ensureAgentsLoaded()
  }, [showBadge, ensureAgentsLoaded])

  const overrideDisplayName =
    agents.find((a) => a.name === override)?.displayName || override

  const isAgentOnTask =
    (agentStatus?.isRunning && agentStatus?.taskNumber === task.taskNumber) ||
    // v11 — or an additional session is running this task alongside.
    (sessionsSupported && !!taskSession?.isRunning)

  const needsFinish = sessionsSupported && (task.finishState ?? '') === 'pending'
  const verify = verifyBadge(task)
  const checksFailed = task.verifyState === 'failed'
  const prUrl = sessionsSupported ? (task.prUrl ?? '') : ''
  // v11 — PR status badge (replaces the plain "PR" link once the daemon has
  // read the PR's state) and the Follow up action on an open/draft PR.
  const prInfo = sessionsSupported ? prBadge(task) : null
  const followUp = canFollowUp(task, sessionsSupported)
  const followUpLoud = followUpProminent(task, sessionsSupported)
  const issueSource =
    sessionsSupported && task.source && task.source.number > 0 ? task.source : undefined
  // v11 — "busy" means working on something other than chat. An idle chat
  // (auto-started by the GUI) is replaced by a task start, as it always was.
  const primaryBusy = !!agentStatus?.isRunning && agentStatus?.mode !== 'chat'
  const showStart = canStartTask({
    taskStatus: task.status,
    agentRunning: !!agentStatus?.isRunning,
    taskHasAgent: !!isAgentOnTask,
    workflow: project?.workflow,
    sessionsSupported
  })

  // `useSortable` is hooked unconditionally to keep the hook order stable.
  // When `sortable` is false (e.g. Done/Failed groups) we ignore its outputs
  // and render the row without any drag affordance.
  const {
    attributes,
    listeners,
    setNodeRef,
    transform,
    transition,
    isDragging
  } = useSortable({ id: String(task.taskNumber), disabled: !sortable })

  const sortableStyle = sortable
    ? {
        transform: CSS.Transform.toString(transform),
        transition,
        opacity: isDragging ? 0.5 : 1
      }
    : undefined

  const handleStatusChange = async (status: string) => {
    try {
      await updateTask(projectId, task.taskNumber, { status })
    } catch (err) {
      toast(String(err), 'error')
    }
  }

  const handleStart = async () => {
    try {
      // v11 — a project that opted into a finish action runs the task
      // ALONGSIDE the agent that is already running (its own session and
      // worktree). Legacy projects keep the v10 start exactly.
      if (shouldRunAlongside(project?.workflow, primaryBusy, sessionsSupported)) {
        const status = await startAgent(projectId, 'task', {
          taskNumber: task.taskNumber,
          newSession: true
        })
        await fetchSessions(projectId)
        if (status.sessionId) attachSession(projectId, status.sessionId)
        toast(`${formatTaskNumber(task.taskNumber)} started alongside in a new session`, 'success')
        return
      }
      await startAgent(projectId, 'task', { taskNumber: task.taskNumber })
      toast(`Agent started on ${formatTaskNumber(task.taskNumber)}`, 'success')
    } catch (err) {
      toast(String(err), 'error')
    }
  }

  const handleDelete = async () => {
    try {
      await deleteTask(projectId, task.taskNumber)
    } catch (err) {
      toast(String(err), 'error')
    }
    setShowMenu(false)
  }

  return (
    <>
      <div
        ref={sortable ? setNodeRef : undefined}
        style={sortableStyle}
        className={cn(
          'group flex items-center gap-2 px-3 py-2 rounded-[var(--wf-radius-md)] transition-colors cursor-pointer',
          'hover:bg-[var(--wf-bg-elevated)]',
          isAgentOnTask && 'bg-fire-500/5 border border-fire-500/20'
        )}
        role="button"
        tabIndex={0}
        onClick={open}
        onKeyDown={(e) => {
          if (e.target !== e.currentTarget || (e.key !== 'Enter' && e.key !== ' ')) return
          e.preventDefault()
          open()
        }}
      >
        {sortable && (
          <button
            {...attributes}
            {...listeners}
            onClick={(e) => e.stopPropagation()}
            title="Drag to reorder"
            aria-label="Drag to reorder"
            className="shrink-0 p-0.5 -ml-1 text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)] opacity-0 group-hover:opacity-100 transition-opacity cursor-grab active:cursor-grabbing touch-none"
          >
            <GripVertical size={14} />
          </button>
        )}
        <span className="text-xs font-mono text-[var(--wf-text-muted)] w-12 shrink-0">
          {formatTaskNumber(task.taskNumber)}
        </span>
        <span className="flex-1 text-sm truncate">{task.title}</span>
        {isAgentOnTask && (
          <span className="w-1.5 h-1.5 rounded-full bg-fire-500 animate-pulse shrink-0" />
        )}
        {showBadge && (
          <AgentOverrideBadge
            label={overrideDisplayName}
            title={`Running on ${overrideDisplayName} (override)`}
            className="shrink-0"
          />
        )}
        {issueSource && (
          <a
            href={issueSource.url || undefined}
            target="_blank"
            rel="noreferrer"
            onClick={(e) => e.stopPropagation()}
            title={`Imported from ${issueSource.repo || 'GitHub'} issue #${issueSource.number}`}
            className="shrink-0 inline-flex items-center px-1.5 py-0.5 rounded-full text-[10px] font-medium font-mono bg-[var(--wf-bg-elevated)] text-[var(--wf-text-secondary)] hover:text-[var(--wf-text-primary)] transition-colors"
          >
            #{issueSource.number}
          </a>
        )}
        {prInfo && <PrBadge task={task} />}
        {followUpLoud && (
          <button
            type="button"
            onClick={(e) => {
              e.stopPropagation()
              setFollowUpOpen(true)
            }}
            title="Start a session on the pull request's branch to fix the failing checks / review feedback"
            className="shrink-0 inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-xs font-medium bg-red-900/30 text-red-400 hover:bg-red-900/50 transition-colors"
          >
            <CornerDownRight size={10} />
            Follow up
          </button>
        )}
        {!prInfo && prUrl !== '' && (
          <a
            href={prUrl}
            target="_blank"
            rel="noreferrer"
            onClick={(e) => e.stopPropagation()}
            title={prUrl}
            className="shrink-0 inline-flex items-center gap-1 px-1.5 py-0.5 rounded-full text-[10px] font-medium uppercase tracking-wider bg-emerald-900/30 text-emerald-400 hover:text-emerald-300 transition-colors"
          >
            <GitPullRequest size={10} />
            PR
          </a>
        )}
        {task.status !== 'done' && task.dependsOn.length > 0 && (
          <span
            title="A run starts this task once the work of these tasks has landed"
            className="shrink-0 text-xs text-[var(--wf-text-muted)]"
          >
            After {task.dependsOn.map(formatTaskNumber).join(', ')}
          </span>
        )}
        {verify && !checksFailed && (
          <span
            title={verify.title}
            className={cn(
              'shrink-0 inline-flex items-center px-2 py-0.5 rounded-full text-xs font-medium',
              verify.tone === 'busy' ? 'bg-sky-900/30 text-sky-400' : 'bg-amber-900/30 text-amber-400'
            )}
          >
            {verify.label}
          </span>
        )}
        {needsFinish && (
          <button
            type="button"
            onClick={(e) => {
              e.stopPropagation()
              if (checksFailed && reviewable) open()
              else setFinishOpen(true)
            }}
            title={checksFailed ? verify?.title : task.finishError ? `Finish failed: ${task.finishError}` : 'Work is done — choose what happens to it'}
            className={cn(
              'shrink-0 inline-flex items-center px-2 py-0.5 rounded-full text-xs font-medium transition-colors',
              task.finishError
                ? 'bg-red-900/30 text-red-400 hover:bg-red-900/50'
                : 'bg-amber-900/30 text-amber-400 hover:bg-amber-900/50'
            )}
          >
            {!checksFailed ? 'Needs finish' : agentGaveUp(task) ? 'Agent gave up' : 'Checks failed'}
          </button>
        )}
        <TaskStatusBadge
          status={task.status}
          success={task.success}
          failureReason={task.failureReason}
          mergeFailureReason={task.mergeFailureReason}
        />

        {/* Action buttons — visible on hover */}
        <div className="flex items-center gap-0.5 opacity-0 group-hover:opacity-100 transition-opacity" onClick={(e) => e.stopPropagation()}>
          {task.status === 'draft' && (
            <button
              onClick={() => handleStatusChange('ready')}
              title="Move to Ready"
              className="p-1 text-[var(--wf-text-muted)] hover:text-[var(--wf-warning)] transition-colors"
            >
              <ArrowUp size={14} />
            </button>
          )}
          {showStart && (
            <button
              onClick={handleStart}
              title={
                shouldRunAlongside(project?.workflow, primaryBusy, sessionsSupported)
                  ? 'Start Agent alongside the running one (new session)'
                  : 'Start Agent'
              }
              className="p-1 text-[var(--wf-text-muted)] hover:text-fire-500 transition-colors"
            >
              <Play size={14} />
            </button>
          )}
          {followUp && !followUpLoud && (
            <button
              onClick={() => setFollowUpOpen(true)}
              title="Follow up — start a session on the pull request's branch"
              className="p-1 text-[var(--wf-text-muted)] hover:text-fire-500 transition-colors"
            >
              <CornerDownRight size={14} />
            </button>
          )}
          {task.status === 'ready' && (
            <button
              onClick={() => handleStatusChange('done')}
              title="Mark Done"
              className="p-1 text-[var(--wf-text-muted)] hover:text-[var(--wf-success)] transition-colors"
            >
              <CheckCircle size={14} />
            </button>
          )}
          <div className="relative">
            <button
              onClick={() => setShowMenu(!showMenu)}
              className="p-1 text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)] transition-colors"
            >
              <MoreHorizontal size={14} />
            </button>
            {showMenu && (
              <>
                <div className="fixed inset-0 z-10" onClick={() => setShowMenu(false)} />
                <div className="absolute right-0 top-full z-20 mt-1 py-1 w-36 bg-[var(--wf-bg-elevated)] border border-[var(--wf-border)] rounded-[var(--wf-radius-md)] shadow-wf">
                  {task.status !== 'draft' && (
                    <MenuButton onClick={() => { handleStatusChange('draft'); setShowMenu(false) }}>
                      <ArrowDown size={12} /> Move to Draft
                    </MenuButton>
                  )}
                  <MenuButton onClick={handleDelete} danger>
                    <Trash2 size={12} /> Delete
                  </MenuButton>
                </div>
              </>
            )}
          </div>
        </div>
      </div>

      <TaskModal
        open={editOpen}
        onClose={() => setEditOpen(false)}
        projectId={projectId}
        task={task}
      />

      {(followUp || followUpOpen) && (
        <FollowUpModal
          open={followUpOpen}
          onClose={() => setFollowUpOpen(false)}
          projectId={projectId}
          taskNumber={task.taskNumber}
          title={task.title}
          prLabel={prInfo?.label}
        />
      )}

      {/* Stays mounted while open so the result (PR link) is still shown
          after the finish flips the task out of the pending state. */}
      {(needsFinish || finishOpen) && (
        <FinishModal
          open={finishOpen}
          onClose={() => setFinishOpen(false)}
          projectId={projectId}
          taskNumber={task.taskNumber}
          title={task.title}
          branch={taskSession?.branch || task.branch}
          finishError={checksFailed ? undefined : task.finishError}
          checksFailed={checksFailed}
        />
      )}
    </>
  )
}

function MenuButton({ children, onClick, danger }: { children: React.ReactNode; onClick: () => void; danger?: boolean }) {
  return (
    <button
      onClick={onClick}
      className={cn(
        'flex items-center gap-2 w-full px-3 py-1.5 text-xs text-left transition-colors',
        danger
          ? 'text-red-400 hover:bg-red-900/20'
          : 'text-[var(--wf-text-secondary)] hover:bg-[var(--wf-bg-primary)]'
      )}
    >
      {children}
    </button>
  )
}
