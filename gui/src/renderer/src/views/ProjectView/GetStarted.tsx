import { useState } from 'react'
import { Check, Circle, X } from 'lucide-react'
import type { Project, Task } from '../../generated/watchfire_pb'
import { getProjectClient } from '../../lib/grpc-client'
import { daemonErrorText } from '../../lib/finish-actions'
import { checksFields, mergeChecks } from '../../lib/checks'
import { buildWorkflowUpdate } from '../../lib/workflow'
import { useProjectsStore } from '../../stores/projects-store'
import { useAgentStore } from '../../stores/agent-store'
import { useChecksSupported } from '../../stores/daemon-store'
import { Button } from '../../components/ui/Button'
import type { CheckSuggestion } from '../../generated/watchfire_pb'
import type { FocusRequestTarget } from '../../lib/project-nav'

interface Props {
  project: Project
  tasks: Task[]
  loaded: boolean
  onGo: (target: FocusRequestTarget) => void
}

const hiddenKey = (id: string): string => `wf-get-started-hidden:${id}`

/** v12 — the first steps in a new project; gone once a task is done. */
export function GetStarted({ project, tasks, loaded, onGo }: Props) {
  const supported = useChecksSupported()
  const fetchProjects = useProjectsStore((s) => s.fetchProjects)
  const startAgent = useAgentStore((s) => s.startAgent)
  const [hidden, setHidden] = useState(() => localStorage.getItem(hiddenKey(project.projectId)) === 'true')
  const [found, setFound] = useState<CheckSuggestion | null>(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  if (hidden || !loaded || !supported || tasks.some((t) => t.status === 'done')) return null

  const guard = async (fn: () => Promise<void>): Promise<void> => {
    setBusy(true)
    setError('')
    try {
      await fn()
    } catch (err) {
      setError(daemonErrorText(err))
    } finally {
      setBusy(false)
    }
  }
  const find = (): Promise<void> =>
    guard(async () => setFound(await getProjectClient().suggestChecks({ projectId: project.projectId })))
  const use = (): Promise<void> =>
    guard(async () => {
      if (!found?.checks) return
      // Set meanwhile, on the command line or in another window: keep those.
      const now = await getProjectClient().getProject({ projectId: project.projectId })
      if ((now.checks?.checks.length ?? 0) === 0) {
        await getProjectClient().updateProject({
          projectId: project.projectId,
          checks: mergeChecks(checksFields(null), checksFields(found.checks), checksFields(now.checks)),
          ...(found.setupCommand !== '' && !now.workflow?.setupCommand
            ? { workflow: buildWorkflowUpdate(now.workflow, { setupCommand: found.setupCommand }) }
            : {})
        })
      }
      await fetchProjects()
    })

  const describe = (): Promise<void> =>
    guard(async () => {
      await startAgent(project.projectId, 'generate-definition')
      onGo('main')
    })

  const suggested = found?.checks?.checks ?? []
  const steps = [
    {
      done: project.definition.trim() !== '',
      title: 'Describe the project',
      text: 'Every agent reads it before it starts.',
      action: (
        <span className="flex gap-2">
          <Button size="sm" disabled={busy} onClick={() => void describe()}>Let an agent write it</Button>
          <Button size="sm" variant="secondary" onClick={() => onGo('definition')}>Write it</Button>
        </span>
      )
    },
    {
      done: (project.checks?.checks.length ?? 0) > 0,
      title: 'Choose what work has to pass',
      text:
        found === null
          ? 'Commands such as your tests. Without any, finished work is merged as it is.'
          : suggested.length > 0
            ? `Found: ${suggested.map((c) => c.command).join(', ')}`
            : 'No commands were found. You can enter your own.',
      action:
        suggested.length > 0 ? (
          <Button size="sm" disabled={busy} onClick={() => void use()}>Use these</Button>
        ) : found === null ? (
          <Button size="sm" variant="secondary" disabled={busy} onClick={() => void find()}>Find them</Button>
        ) : (
          <Button size="sm" variant="secondary" onClick={() => onGo('checks')}>Enter them</Button>
        )
    },
    {
      done: tasks.length > 0,
      title: 'Write the first task',
      text: 'Something small shows you how it goes.',
      action: <Button size="sm" variant="secondary" onClick={() => onGo('new-task')}>New task</Button>
    },
    {
      done: tasks.some((t) => t.startedAt !== undefined),
      title: 'Run it',
      text: 'Start the task from the list, or all of them with Run All.',
      action: tasks.length > 0 ? <Button size="sm" variant="secondary" onClick={() => onGo('tasks')}>Open tasks</Button> : null
    }
  ]
  const next = steps.findIndex((s) => !s.done)

  return (
    <section aria-label="Get started" className="mx-4 mt-3 px-4 py-3 rounded-[var(--wf-radius-md)] bg-[var(--wf-bg-secondary)] border border-[var(--wf-border)]">
      <div className="flex items-center justify-between">
        <h3 className="text-sm font-semibold">Get started</h3>
        <button
          type="button"
          aria-label="Hide these steps"
          onClick={() => {
            localStorage.setItem(hiddenKey(project.projectId), 'true')
            setHidden(true)
          }}
          className="text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]"
        >
          <X size={14} />
        </button>
      </div>
      <ol className="mt-2 space-y-1.5">
        {steps.map((s, i) => (
          <li key={s.title} className="flex items-center gap-3 text-sm min-h-7">
            {s.done ? <Check size={14} className="shrink-0 text-[var(--wf-success)]" aria-label="Done" /> : <Circle size={14} className="shrink-0 text-[var(--wf-text-muted)]" aria-label="To do" />}
            <span className={s.done ? 'text-[var(--wf-text-muted)]' : ''}>{s.title}</span>
            {i === next && <span className="flex-1 min-w-0 truncate text-xs text-[var(--wf-text-muted)]" title={s.text}>{s.text}</span>}
            {i === next && s.action}
          </li>
        ))}
      </ol>
      {error !== '' && <p role="alert" className="mt-2 text-xs text-[var(--wf-error)]">{error}</p>}
    </section>
  )
}
