import { useState, useCallback, useEffect } from 'react'
import { Github, ListPlus, Plus, RefreshCw, Search } from 'lucide-react'
import { useAppStore } from '../../../stores/app-store'
import { useTasksStore } from '../../../stores/tasks-store'
import { useSessionsSupported } from '../../../stores/daemon-store'
import { hiddenFromTaskGroups } from '../../../lib/sessions'
import { useSessionsStore } from '../../../stores/sessions-store'
import { useToast } from '../../../components/ui/Toast'
import { projectHasActivePr } from '../../../lib/pull-requests'
import { daemonErrorText } from '../../../lib/finish-actions'
import { cn } from '../../../lib/utils'
import { Button } from '../../../components/ui/Button'
import { TaskGroup } from './TaskGroup'
import { TaskModal } from './TaskModal'
import { QuickAddModal } from './QuickAddModal'
import { ImportIssuesModal } from './ImportIssuesModal'

const EMPTY: never[] = []

// The last request handled; module scope, so coming back does not replay it.
let lastFocusId = 0

interface Props {
  projectId: string
}

export function TasksTab({ projectId }: Props) {
  const tasks = useTasksStore((s) => s.tasks[projectId] ?? EMPTY)
  const reorderTasks = useTasksStore((s) => s.reorderTasks)
  const [modalOpen, setModalOpen] = useState(false)
  const [openTask, setOpenTask] = useState(0)
  const focusRequest = useAppStore((s) => s.focusRequest)
  useEffect(() => {
    if (!focusRequest || focusRequest.projectId !== projectId || focusRequest.id <= lastFocusId) return
    lastFocusId = focusRequest.id
    if (focusRequest.target === 'new-task') setModalOpen(true)
    else if (focusRequest.target === 'tasks') setOpenTask(focusRequest.taskNumber ?? 0)
  }, [focusRequest, projectId])
  const [quickAddOpen, setQuickAddOpen] = useState(false)
  // v11 — GitHub issue import; hidden on an older daemon.
  const sessionsSupported = useSessionsSupported()
  const [importOpen, setImportOpen] = useState(false)
  // v11 — "Refresh PRs": only for a project that has an open/draft PR.
  const refreshPullRequests = useSessionsStore((s) => s.refreshPullRequests)
  const { toast } = useToast()
  const [refreshingPrs, setRefreshingPrs] = useState(false)
  const showRefreshPrs = projectHasActivePr(tasks, sessionsSupported)
  const handleRefreshPrs = async () => {
    setRefreshingPrs(true)
    try {
      await refreshPullRequests(projectId)
    } catch (err) {
      toast(`Could not refresh pull requests: ${daemonErrorText(err)}`, 'error')
    } finally {
      setRefreshingPrs(false)
    }
  }
  const [search, setSearch] = useState('')

  const handleReorder = useCallback(
    (taskNumbers: number[]) => reorderTasks(projectId, taskNumbers),
    [reorderTasks, projectId]
  )

  // Hand-started session tasks (v11, kind "session") live in the Sessions
  // tab, not in the Todo / In Development / Done groups — except a
  // finished one that left a pull request, which shows under Done.
  const activeTasks = tasks.filter((t) => !t.deletedAt && !hiddenFromTaskGroups(t))
  const filtered = search
    ? activeTasks.filter(
        (t) =>
          t.title.toLowerCase().includes(search.toLowerCase()) ||
          String(t.taskNumber).includes(search)
      )
    : activeTasks

  const failed = filtered.filter((t) => t.status === 'done' && t.success !== true)
  const done = filtered.filter((t) => t.status === 'done' && t.success === true)
  const ready = filtered.filter((t) => t.status === 'ready')
  const draft = filtered.filter((t) => t.status === 'draft')

  return (
    <div className="flex-1 flex flex-col overflow-hidden">
      {/* Toolbar */}
      <div className="flex items-center gap-2 px-4 py-2">
        <div className="relative flex-1">
          <Search size={14} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-[var(--wf-text-muted)]" />
          <input
            type="text"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Search tasks..."
            className="w-full pl-8 pr-3 py-1.5 text-xs rounded-[var(--wf-radius-md)] bg-[var(--wf-bg-primary)] border border-[var(--wf-border)] text-[var(--wf-text-primary)] placeholder-[var(--wf-text-muted)] focus:outline-none focus:border-fire-500 transition-colors"
          />
        </div>
        {showRefreshPrs && (
          <button
            type="button"
            onClick={handleRefreshPrs}
            disabled={refreshingPrs}
            title="Refresh pull request status now"
            aria-label="Refresh pull request status"
            className="shrink-0 p-1.5 rounded-[var(--wf-radius-md)] text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)] hover:bg-[var(--wf-bg-elevated)] transition-colors disabled:pointer-events-none"
          >
            <RefreshCw size={14} className={cn(refreshingPrs && 'animate-spin')} />
          </button>
        )}
        <Button size="sm" variant="ghost" onClick={() => setQuickAddOpen(true)} title="Create several tasks from a bullet list">
          <ListPlus size={14} />
          Quick Add
        </Button>
        {sessionsSupported && (
          <Button size="sm" variant="ghost" onClick={() => setImportOpen(true)} title="Import GitHub issues as tasks">
            <Github size={14} />
            Import
          </Button>
        )}
        <Button size="sm" onClick={() => setModalOpen(true)}>
          <Plus size={14} />
          New Task
        </Button>
      </div>

      {/* Task groups */}
      <div className="flex-1 overflow-y-auto px-4 pb-4 space-y-4">
        {ready.length > 0 && (
          <TaskGroup
            title="In Development"
            tasks={ready}
            projectId={projectId}
            color="var(--wf-warning)"
            sortable
            onReorder={handleReorder}
            allTasks={activeTasks}
            moveTargets={[
              { status: 'draft', label: 'Todo' },
              { status: 'done', label: 'Done' }
            ]}
          />
        )}
        {draft.length > 0 && (
          <TaskGroup
            title="Todo"
            tasks={draft}
            projectId={projectId}
            color="var(--wf-text-muted)"
            sortable
            onReorder={handleReorder}
            allTasks={activeTasks}
            moveTargets={[
              { status: 'ready', label: 'In Development' },
              { status: 'done', label: 'Done' }
            ]}
          />
        )}
        {failed.length > 0 && (
          <TaskGroup
            title="Failed"
            tasks={failed}
            projectId={projectId}
            color="var(--wf-error)"
            collapsible
            moveTargets={[
              { status: 'draft', label: 'Todo' },
              { status: 'ready', label: 'In Development' }
            ]}
          />
        )}
        {done.length > 0 && (
          <TaskGroup
            title="Done"
            tasks={done}
            projectId={projectId}
            color="var(--wf-success)"
            collapsible
            defaultCollapsed
            moveTargets={[
              { status: 'draft', label: 'Todo' },
              { status: 'ready', label: 'In Development' }
            ]}
          />
        )}
        {activeTasks.length === 0 && (
          <div className="flex flex-col items-center justify-center py-16 text-[var(--wf-text-muted)]">
            <p className="text-sm mb-3">No tasks yet</p>
            <Button size="sm" onClick={() => setModalOpen(true)}>
              <Plus size={14} />
              Create First Task
            </Button>
          </div>
        )}
      </div>

      <TaskModal
        open={modalOpen}
        onClose={() => setModalOpen(false)}
        projectId={projectId}
      />

      <TaskModal
        open={tasks.some((t) => t.taskNumber === openTask)}
        onClose={() => setOpenTask(0)}
        projectId={projectId}
        task={tasks.find((t) => t.taskNumber === openTask)}
      />

      <QuickAddModal
        open={quickAddOpen}
        onClose={() => setQuickAddOpen(false)}
        projectId={projectId}
      />

      {sessionsSupported && (
        <ImportIssuesModal
          open={importOpen}
          onClose={() => setImportOpen(false)}
          projectId={projectId}
        />
      )}
    </div>
  )
}
