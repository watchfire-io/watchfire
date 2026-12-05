import { useEffect } from 'react'
import { FolderGit2, GitBranch, GitMerge, Trash2, Scissors, RefreshCw } from 'lucide-react'
import type { Branch, Session } from '../../generated/watchfire_pb'
import { useBranchesStore } from '../../stores/branches-store'
import { useSessionsStore } from '../../stores/sessions-store'
import { Button } from '../../components/ui/Button'
import { Badge } from '../../components/ui/Badge'
import { formatTaskNumber } from '../../lib/utils'
import { useToast } from '../../components/ui/Toast'
import { splitWorktrees, worktreeFolder, worktreeInUse } from '../../lib/worktrees'

const EMPTY: never[] = []
const NO_SESSIONS: Session[] = []

interface Props {
  projectId: string
}

/**
 * v11 — the project's Worktrees tab (it replaces the Branches tab). A
 * worktree is where a session or task does its work: a folder with its own
 * branch. The tab lists every worktree Watchfire made for this project —
 * folder, branch, task, merge status, and whether a session is working in
 * it right now — and, below, the branches whose worktree is already gone
 * (kept by a finish action, or left behind), so they can still be merged
 * or deleted.
 */
export function WorktreesTab({ projectId }: Props) {
  const branches = useBranchesStore((s) => s.branches[projectId] ?? EMPTY)
  const loading = useBranchesStore((s) => s.loading)
  const fetchBranches = useBranchesStore((s) => s.fetchBranches)
  const mergeBranch = useBranchesStore((s) => s.mergeBranch)
  const deleteBranch = useBranchesStore((s) => s.deleteBranch)
  const pruneBranches = useBranchesStore((s) => s.pruneBranches)
  const sessions = useSessionsStore((s) => s.byProject[projectId] ?? NO_SESSIONS)
  const { toast } = useToast()

  useEffect(() => {
    fetchBranches(projectId)
  }, [projectId])

  const handleMerge = async (b: Branch) => {
    if (!window.confirm(`Merge "${b.name}" into the checked-out branch and remove its worktree?`)) return
    try {
      await mergeBranch(projectId, b.name, true)
      toast('Merged', 'success')
    } catch (err) {
      toast(String(err), 'error')
    }
  }

  const handleDelete = async (b: Branch) => {
    const what = b.worktreePath
      ? `Remove the worktree "${worktreeFolder(b.worktreePath)}" and delete its branch "${b.name}"?`
      : `Delete branch "${b.name}"?`
    if (!window.confirm(`${what} This cannot be undone.`)) return
    try {
      await deleteBranch(projectId, b.name)
      toast(b.worktreePath ? 'Worktree removed' : 'Branch deleted', 'success')
    } catch (err) {
      toast(String(err), 'error')
    }
  }

  const { worktrees, branchesOnly } = splitWorktrees(branches)

  if (branches.length === 0 && !loading) {
    return (
      <div className="flex flex-col items-center justify-center h-full text-[var(--wf-text-muted)] gap-2">
        <FolderGit2 size={32} strokeWidth={1.5} />
        <p className="text-sm">No worktrees</p>
        <p className="text-xs max-w-sm text-center">
          A worktree is created when a task runs or a session is started in its own worktree.
        </p>
      </div>
    )
  }

  const statusVariant = (s: string) =>
    s === 'merged' ? 'success' as const : s === 'orphaned' ? 'warning' as const : 'default' as const

  const renderRow = (b: Branch) => {
    const inUse = worktreeInUse(b, sessions)
    return (
      <div
        key={b.name}
        className="flex items-center gap-2 px-3 py-2 rounded-[var(--wf-radius-md)] hover:bg-[var(--wf-bg-elevated)] transition-colors"
      >
        {b.worktreePath ? (
          <FolderGit2 size={14} className="shrink-0 text-[var(--wf-text-muted)]" />
        ) : (
          <GitBranch size={14} className="shrink-0 text-[var(--wf-text-muted)]" />
        )}
        <div className="flex-1 min-w-0">
          {b.worktreePath ? (
            <>
              <div className="text-sm font-mono truncate" title={b.worktreePath}>
                {worktreeFolder(b.worktreePath)}
              </div>
              <div className="flex items-center gap-1.5 text-xs text-[var(--wf-text-muted)] min-w-0">
                <GitBranch size={11} className="shrink-0" />
                <span className="font-mono truncate">{b.name}</span>
                {b.taskNumber > 0 && <span className="shrink-0">· Task {formatTaskNumber(b.taskNumber)}</span>}
              </div>
            </>
          ) : (
            <>
              <div className="text-sm font-mono truncate">{b.name}</div>
              {b.taskNumber > 0 && (
                <div className="text-xs text-[var(--wf-text-muted)]">Task {formatTaskNumber(b.taskNumber)}</div>
              )}
            </>
          )}
        </div>
        {inUse && (
          <span
            title="A session is working in this worktree"
            className="shrink-0 inline-flex items-center gap-1 text-[11px] font-medium text-fire-400"
          >
            <span className="w-1.5 h-1.5 rounded-full bg-fire-500 animate-pulse" />
            In use
          </span>
        )}
        <Badge variant={statusVariant(b.status)}>{b.status}</Badge>
        {b.status === 'unmerged' && !inUse && (
          <button
            onClick={() => handleMerge(b)}
            title="Merge into the checked-out branch"
            aria-label={`Merge ${b.name}`}
            className="p-1 text-[var(--wf-text-muted)] hover:text-[var(--wf-success)] transition-colors"
          >
            <GitMerge size={14} />
          </button>
        )}
        <button
          onClick={() => handleDelete(b)}
          disabled={inUse}
          title={
            inUse
              ? 'Stop the session working here first'
              : b.worktreePath
                ? 'Remove the worktree and delete its branch'
                : 'Delete the branch'
          }
          aria-label={b.worktreePath ? `Remove worktree ${worktreeFolder(b.worktreePath)}` : `Delete ${b.name}`}
          className="p-1 text-[var(--wf-text-muted)] hover:text-[var(--wf-error)] transition-colors disabled:opacity-40 disabled:pointer-events-none"
        >
          <Trash2 size={14} />
        </button>
      </div>
    )
  }

  return (
    <div className="flex flex-col h-full">
      <div className="flex items-center justify-between px-3 py-2 border-b border-[var(--wf-border)]">
        <span className="text-xs text-[var(--wf-text-muted)]">
          {worktrees.length} {worktrees.length === 1 ? 'worktree' : 'worktrees'}
          {branchesOnly.length > 0 &&
            ` · ${branchesOnly.length} ${branchesOnly.length === 1 ? 'branch' : 'branches'} without one`}
        </span>
        <div className="flex gap-1">
          <Button size="sm" variant="ghost" onClick={() => fetchBranches(projectId)} title="Refresh">
            <RefreshCw size={12} />
          </Button>
          <Button
            size="sm"
            variant="ghost"
            onClick={() => pruneBranches(projectId)}
            title="Forget worktrees whose folder no longer exists (git worktree prune)"
          >
            <Scissors size={12} />
            Prune
          </Button>
        </div>
      </div>
      <div className="flex-1 overflow-y-auto p-2 space-y-4">
        {worktrees.length > 0 && <div className="space-y-1">{worktrees.map(renderRow)}</div>}
        {branchesOnly.length > 0 && (
          <section>
            <h3
              className="px-3 mb-1 text-xs font-semibold uppercase tracking-wider text-[var(--wf-text-muted)]"
              title="Branches Watchfire created whose worktree has been removed"
            >
              Branches without a worktree
            </h3>
            <div className="space-y-1">{branchesOnly.map(renderRow)}</div>
          </section>
        )}
      </div>
    </div>
  )
}
