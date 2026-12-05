import { useEffect, useMemo, useState } from 'react'
import { FolderGit2, GitBranch, History, Plus } from 'lucide-react'
import { Modal } from '../../../components/ui/Modal'
import { Button } from '../../../components/ui/Button'
import { Select, type SelectOption } from '../../../components/ui/Select'
import { useToast } from '../../../components/ui/Toast'
import { useSessionsStore } from '../../../stores/sessions-store'
import { useAgentsStore } from '../../../stores/agents-store'
import { useProjectsStore } from '../../../stores/projects-store'
import { useSessionsSupported } from '../../../stores/daemon-store'
import { daemonErrorText } from '../../../lib/finish-actions'
import { WORKSPACE_MAIN, WORKSPACE_WORKTREE, sessionActions, sessionTitle } from '../../../lib/sessions'
import { baseBranchOptions } from '../../../lib/session-history'
import { useGitStore } from '../../../stores/git-store'
import type { Session } from '../../../generated/watchfire_pb'
import { cn } from '../../../lib/utils'

interface ModalProps {
  open: boolean
  onClose: () => void
  projectId: string
}

// Not a workspace the daemon knows: picking it resumes a stopped session in
// the worktree it already has.
const WORKSPACE_EXISTING = 'existing'
const NO_SESSIONS: Session[] = []

const WORKSPACES: { value: string; label: string; icon: typeof GitBranch; hint: string }[] = [
  {
    value: WORKSPACE_WORKTREE,
    label: 'New worktree',
    icon: GitBranch,
    hint: 'Its own branch and folder. Nothing touches your checkout; when it is done you choose what happens to the work.'
  },
  {
    value: WORKSPACE_EXISTING,
    label: 'Existing worktree',
    icon: History,
    hint: 'Pick up a stopped session where it left off: same branch, same folder, and its last conversation when the agent can continue it.'
  },
  {
    value: WORKSPACE_MAIN,
    label: 'Main checkout',
    icon: FolderGit2,
    hint: 'Works directly in the project folder, on the branch checked out there. No branch to finish — its edits are simply there, next to anything else working in the checkout.'
  }
]

/**
 * v11 — start a session by hand: an agent you chat with, alongside whatever
 * the project is already running. The user picks where it works — a new
 * worktree (branched from a branch of their choice), the worktree of a
 * stopped session, or the project's main checkout. The prompt is optional
 * (an empty one just opens the agent); the agent picker is the same list the
 * task modal uses. On submit the terminal attaches to the session.
 */
export function NewSessionModal({ open, onClose, projectId }: ModalProps) {
  const startSession = useSessionsStore((s) => s.startSession)
  const resumeSession = useSessionsStore((s) => s.resumeSession)
  const sessions = useSessionsStore((s) => s.byProject[projectId] ?? NO_SESSIONS)
  const gitInfo = useGitStore((s) => s.gitInfo[projectId])
  const fetchGitInfo = useGitStore((s) => s.fetchGitInfo)
  const project = useProjectsStore((s) => s.projects.find((p) => p.projectId === projectId))
  const agents = useAgentsStore((s) => s.agents)
  const agentsLoaded = useAgentsStore((s) => s.loaded)
  const ensureAgentsLoaded = useAgentsStore((s) => s.ensureLoaded)
  const { toast } = useToast()

  const [prompt, setPrompt] = useState('')
  const [agent, setAgent] = useState('')
  const [workspace, setWorkspace] = useState(WORKSPACE_WORKTREE)
  const [baseRef, setBaseRef] = useState('')
  const [existing, setExisting] = useState('')
  const [starting, setStarting] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (open) {
      ensureAgentsLoaded()
      // The branch list rides the project's git info; make sure it is fresh.
      void fetchGitInfo(projectId)
    } else {
      setPrompt('')
      setAgent('')
      setWorkspace(WORKSPACE_WORKTREE)
      setBaseRef('')
      setExisting('')
      setError(null)
    }
  }, [open, ensureAgentsLoaded, fetchGitInfo, projectId])

  const branchOptions: SelectOption[] = useMemo(
    () =>
      baseBranchOptions(
        gitInfo?.currentBranch ?? '',
        project?.workflow?.baseRef ?? '',
        gitInfo?.localBranches ?? [],
        gitInfo?.remoteBranches ?? []
      ),
    [gitInfo, project]
  )

  // Stopped sessions that still have their worktree and can be resumed.
  const resumable = useMemo(() => sessions.filter((s) => sessionActions(s).resume), [sessions])
  const existingOptions: SelectOption[] = resumable.map((s) => ({
    value: String(s.taskNumber),
    label: `${sessionTitle(s)}${s.branch ? ` — ${s.branch}` : ''}`
  }))
  const existingValue = existing !== '' ? existing : (existingOptions[0]?.value ?? '')
  const onExisting = workspace === WORKSPACE_EXISTING

  const projectDefault = (project?.defaultAgent ?? '').trim()
  const projectDefaultLabel =
    agents.find((a) => a.name === projectDefault)?.displayName || projectDefault || 'unspecified'
  const agentOptions: SelectOption[] = [
    { value: '', label: `Project default (${projectDefaultLabel})` },
    ...agents.map((a) => ({ value: a.name, label: a.displayName }))
  ]

  const handleStart = async () => {
    setStarting(true)
    setError(null)
    try {
      if (onExisting) {
        await resumeSession(projectId, Number(existingValue))
        toast('Session resumed', 'success')
      } else {
        await startSession(projectId, {
          prompt: prompt.trim(),
          agent,
          workspace,
          baseRef: workspace === WORKSPACE_WORKTREE ? baseRef : ''
        })
        toast('Session started', 'success')
      }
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
      title="New session"
      footer={
        <>
          <Button variant="ghost" size="sm" onClick={onClose}>
            Cancel
          </Button>
          <Button size="sm" onClick={handleStart} disabled={starting || (onExisting && existingValue === '')}>
            {starting ? 'Starting…' : onExisting ? 'Resume session' : 'Start session'}
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        <div>
          <span className="block text-sm font-medium text-[var(--wf-text-secondary)] mb-1.5">
            Where it works
          </span>
          <div role="radiogroup" aria-label="Where the session works" className="grid grid-cols-3 gap-2">
            {WORKSPACES.map((w) => {
              const Icon = w.icon
              const selected = workspace === w.value
              const unavailable = w.value === WORKSPACE_EXISTING && resumable.length === 0
              return (
                <button
                  key={w.value}
                  type="button"
                  role="radio"
                  aria-checked={selected}
                  disabled={unavailable}
                  title={unavailable ? 'No stopped session is waiting in a worktree' : undefined}
                  onClick={() => setWorkspace(w.value)}
                  className={cn(
                    'flex items-center gap-2 px-3 py-2 text-sm rounded-[var(--wf-radius-md)] border transition-colors',
                    'disabled:opacity-40 disabled:cursor-not-allowed disabled:hover:text-[var(--wf-text-secondary)]',
                    selected
                      ? 'border-fire-500 bg-fire-500/10 text-[var(--wf-text-primary)]'
                      : 'border-[var(--wf-border)] text-[var(--wf-text-secondary)] hover:text-[var(--wf-text-primary)]'
                  )}
                >
                  <Icon size={14} className="shrink-0" />
                  {w.label}
                </button>
              )
            })}
          </div>
          <p className="mt-1.5 text-xs text-[var(--wf-text-muted)]">
            {WORKSPACES.find((w) => w.value === workspace)?.hint}
          </p>
        </div>
        {workspace === WORKSPACE_WORKTREE && (
          <div>
            <Select
              label="Start from"
              id="new-session-base"
              value={baseRef}
              options={branchOptions}
              onChange={setBaseRef}
            />
            <p className="mt-1.5 text-xs text-[var(--wf-text-muted)]">
              The session gets a new branch that starts here. The branch you pick is not changed.
            </p>
          </div>
        )}
        {onExisting && (
          <Select
            label="Session"
            id="new-session-existing"
            value={existingValue}
            options={existingOptions}
            onChange={setExisting}
          />
        )}
        {!onExisting && (
        <div>
          <label
            htmlFor="new-session-prompt"
            className="block text-sm font-medium text-[var(--wf-text-secondary)] mb-1.5"
          >
            Prompt <span className="font-normal text-[var(--wf-text-muted)]">(optional)</span>
          </label>
          <textarea
            id="new-session-prompt"
            value={prompt}
            onChange={(e) => setPrompt(e.target.value)}
            onKeyDown={(e) => {
              if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && !starting) void handleStart()
            }}
            placeholder="What should the agent work on? Leave empty to just open it."
            autoFocus
            rows={5}
            className="w-full resize-y p-3 text-sm rounded-[var(--wf-radius-md)] bg-[var(--wf-bg-primary)] border border-[var(--wf-border)] text-[var(--wf-text-primary)] placeholder-[var(--wf-text-muted)] focus:outline-none focus:border-fire-500 transition-colors"
          />
        </div>
        )}
        {!onExisting && (
          <Select
            label="Agent"
            id="new-session-agent"
            value={agent}
            options={agentOptions}
            onChange={setAgent}
            disabled={!agentsLoaded}
          />
        )}
        {error && (
          <p className="text-xs text-red-400 break-words" role="alert">
            {error}
          </p>
        )}
      </div>
    </Modal>
  )
}

/**
 * The "New session" entry point: a button plus its modal. Renders nothing
 * against a pre-v11 daemon. Lives in the Sessions tab toolbar.
 */
export function NewSessionButton({
  projectId,
  className,
  label = 'New session',
  variant = 'ghost'
}: {
  projectId: string
  className?: string
  label?: string
  variant?: 'primary' | 'ghost'
}) {
  const supported = useSessionsSupported()
  const [open, setOpen] = useState(false)

  if (!supported) return null

  return (
    <>
      <Button
        size="sm"
        variant={variant}
        onClick={() => setOpen(true)}
        title="Start a session you chat with — in its own worktree or in the main checkout"
        className={className}
      >
        <Plus size={12} />
        {label}
      </Button>
      <NewSessionModal open={open} onClose={() => setOpen(false)} projectId={projectId} />
    </>
  )
}
