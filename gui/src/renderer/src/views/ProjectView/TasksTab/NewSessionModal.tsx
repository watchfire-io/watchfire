import { useEffect, useState } from 'react'
import { Plus } from 'lucide-react'
import { Modal } from '../../../components/ui/Modal'
import { Button } from '../../../components/ui/Button'
import { Select, type SelectOption } from '../../../components/ui/Select'
import { useToast } from '../../../components/ui/Toast'
import { useSessionsStore } from '../../../stores/sessions-store'
import { useAgentsStore } from '../../../stores/agents-store'
import { useProjectsStore } from '../../../stores/projects-store'
import { useSessionsSupported } from '../../../stores/daemon-store'
import { daemonErrorText } from '../../../lib/finish-actions'

interface ModalProps {
  open: boolean
  onClose: () => void
  projectId: string
}

/**
 * v11 — start a session by hand: an agent in its own worktree, alongside
 * whatever the project is already running. The prompt is optional (an empty
 * one just opens the agent); the agent picker is the same list the task
 * modal uses. On submit the terminal attaches to the new session.
 */
export function NewSessionModal({ open, onClose, projectId }: ModalProps) {
  const startSession = useSessionsStore((s) => s.startSession)
  const project = useProjectsStore((s) => s.projects.find((p) => p.projectId === projectId))
  const agents = useAgentsStore((s) => s.agents)
  const agentsLoaded = useAgentsStore((s) => s.loaded)
  const ensureAgentsLoaded = useAgentsStore((s) => s.ensureLoaded)
  const { toast } = useToast()

  const [prompt, setPrompt] = useState('')
  const [agent, setAgent] = useState('')
  const [starting, setStarting] = useState(false)
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    if (open) ensureAgentsLoaded()
    else {
      setPrompt('')
      setAgent('')
      setError(null)
    }
  }, [open, ensureAgentsLoaded])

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
      await startSession(projectId, { prompt: prompt.trim(), agent })
      toast('Session started', 'success')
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
          <Button size="sm" onClick={handleStart} disabled={starting}>
            {starting ? 'Starting…' : 'Start session'}
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        <p className="text-xs text-[var(--wf-text-muted)]">
          Starts an agent in its own worktree, alongside anything already
          running. When it is done you choose what happens to the work.
        </p>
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
        <Select
          label="Agent"
          id="new-session-agent"
          value={agent}
          options={agentOptions}
          onChange={setAgent}
          disabled={!agentsLoaded}
        />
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
 * The "New session" entry point: a small button plus its modal. Renders
 * nothing against a pre-v11 daemon. Used in the Sessions group header and —
 * so it is reachable while that group is hidden — next to the mode controls.
 */
export function NewSessionButton({
  projectId,
  className,
  label = 'New session'
}: {
  projectId: string
  className?: string
  /** Shorter text for tight spots such as the mode toolbar. */
  label?: string
}) {
  const supported = useSessionsSupported()
  const [open, setOpen] = useState(false)

  if (!supported) return null

  return (
    <>
      <Button
        size="sm"
        variant="ghost"
        onClick={() => setOpen(true)}
        title="Start a session in its own worktree, alongside the running agent"
        className={className}
      >
        <Plus size={12} />
        {label}
      </Button>
      <NewSessionModal open={open} onClose={() => setOpen(false)} projectId={projectId} />
    </>
  )
}
