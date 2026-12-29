import { useState } from 'react'
import { AlertTriangle, Check, MessageCircleQuestion } from 'lucide-react'
import type { InboxProject } from '../../generated/watchfire_pb'
import { Button } from '../../components/ui/Button'
import { daemonErrorText } from '../../lib/finish-actions'
import { nextSteps, type NextStep } from '../../lib/inbox-home'
import { useAgentStore } from '../../stores/agent-store'
import { useAppStore } from '../../stores/app-store'
import { useInboxStore } from '../../stores/inbox-store'

/** A titled list, as Home and a project's overview are made of. */
export function Block({ title, count, action, children }: { title: string; count?: number; action?: React.ReactNode; children: React.ReactNode }) {
  return (
    <section aria-label={title}>
      <div className="flex items-baseline gap-2 min-h-5">
        <h3 className="text-sm font-semibold">{title}</h3>
        {count !== undefined && <span className="text-xs text-[var(--wf-text-muted)] tabular-nums">{count}</span>}
        <div className="flex-1" />
        {action}
      </div>
      <div className="mt-2 rounded-[var(--wf-radius-lg)] border border-[var(--wf-border)] divide-y divide-[var(--wf-border)] bg-[var(--wf-bg-secondary)] overflow-hidden">
        {children}
      </div>
    </section>
  )
}

export function Dot({ color }: { color?: string }) {
  return <span aria-hidden="true" className="w-2 h-2 rounded-full shrink-0" style={{ backgroundColor: color || '#e07040' }} />
}

interface NextProps {
  projects: InboxProject[]
  /** Projects with an agent that waits for an answer. */
  busy: ReadonlySet<string>
  /** Inside one project, whose name need not be said. */
  single?: boolean
}

/** What could be done now. Nothing when there is nothing to suggest. */
export function NextSteps({ projects, busy, single }: NextProps) {
  const requestFocus = useAppStore((s) => s.requestFocus)
  const startAgent = useAgentStore((s) => s.startAgent)
  const refresh = useInboxStore((s) => s.refresh)
  const [starting, setStarting] = useState('')
  const [error, setError] = useState('')
  const steps = nextSteps(projects, busy, single ? undefined : 4)

  const act = async (s: NextStep): Promise<void> => {
    if (s.kind !== 'run') {
      requestFocus({ projectId: s.projectId, target: s.kind === 'write' ? 'new-task' : s.kind === 'checks' ? 'checks' : 'tasks' })
      return
    }
    setStarting(s.projectId)
    setError('')
    try {
      await startAgent(s.projectId, 'start-all')
      await refresh()
    } catch (err) {
      setError(`${s.project}: ${daemonErrorText(err)}`)
    } finally {
      setStarting('')
    }
  }

  if (steps.length === 0 && error === '') return null
  return (
    <Block title="Next">
      {steps.map((s) => (
        <div key={`${s.projectId}/${s.kind}`} className="flex items-center gap-3 px-4 py-2">
          <Dot color={projects.find((p) => p.projectId === s.projectId)?.color} />
          <span className="min-w-0 flex-1 text-sm">
            {!single && <span className="font-medium">{s.project}: </span>}
            <span className="text-[var(--wf-text-secondary)]">{s.text}</span>
          </span>
          <Button size="sm" className="shrink-0" variant={s.kind === 'run' ? 'primary' : 'secondary'} disabled={starting !== ''} onClick={() => void act(s)}>
            {starting === s.projectId && s.kind === 'run' ? 'Starting…' : s.action}
          </Button>
        </div>
      ))}
      {error !== '' && <p role="alert" className="px-4 py-2 text-sm text-[var(--wf-error)]">{error}</p>}
    </Block>
  )
}

/** Shown until the first result has come in. */
export function WhatArrives() {
  return (
    <Block title="What arrives here">
      <Explain icon={<MessageCircleQuestion size={16} className="text-[var(--wf-warning)]" />} title="Questions">
        An agent that needs an answer or a permission to go on.
      </Explain>
      <Explain icon={<AlertTriangle size={16} className="text-[var(--wf-error)]" />} title="Work that did not make it">
        Its checks still fail after three attempts to fix it, or it conflicts with your branch. The other tasks go on.
      </Explain>
      <Explain icon={<Check size={16} className="text-[var(--wf-success)]" />} title="Results">
        What a finished task changed, what it was checked with, and a way to undo it or ask for more.
      </Explain>
    </Block>
  )
}

function Explain({ icon, title, children }: { icon: React.ReactNode; title: string; children: React.ReactNode }) {
  return (
    <div className="flex items-start gap-3 px-4 py-3">
      <span aria-hidden="true" className="mt-0.5 shrink-0">
        {icon}
      </span>
      <div>
        <p className="text-sm font-medium">{title}</p>
        <p className="mt-0.5 text-xs text-[var(--wf-text-muted)]">{children}</p>
      </div>
    </div>
  )
}
