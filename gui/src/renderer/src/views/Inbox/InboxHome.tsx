import { useState } from 'react'
import { AlertTriangle, Check, MessageCircleQuestion } from 'lucide-react'
import type { InboxProject } from '../../generated/watchfire_pb'
import { Button } from '../../components/ui/Button'
import { daemonErrorText } from '../../lib/finish-actions'
import { headline, nextSteps, projectLine, runTitle, type NextStep } from '../../lib/inbox-home'
import { relativeTime, timestampToMs } from '../../lib/relative-time'
import { formatTaskNumber } from '../../lib/utils'
import { useAgentStore } from '../../stores/agent-store'
import { useAppStore } from '../../stores/app-store'
import { useInboxStore } from '../../stores/inbox-store'

interface Props {
  projects: InboxProject[]
  needsYou: number
  toReview: number
  /** Projects with an agent that waits for an answer. */
  busy: ReadonlySet<string>
  /** No result has ever come in: say what will. */
  isNew: boolean
  /** Inside one project, whose name need not be said. */
  single?: boolean
}

/** v12 — how things stand and what could be done next, when no result is open. */
export function InboxHome({ projects, needsYou, toReview, busy, isNew, single }: Props) {
  const requestFocus = useAppStore((s) => s.requestFocus)
  const startAgent = useAgentStore((s) => s.startAgent)
  const refresh = useInboxStore((s) => s.refresh)
  const [starting, setStarting] = useState('')
  const [error, setError] = useState('')

  const running = projects.flatMap((p) => p.running.map((run) => ({ project: p, run })))
  const steps = nextSteps(projects, busy)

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

  return (
    <div className="flex-1 min-w-0 overflow-y-auto px-6 py-5">
      <div className="max-w-2xl mx-auto space-y-8">
        <div>
          <h2 className="font-heading text-2xl font-semibold leading-tight">{headline(needsYou, toReview)}</h2>
          {needsYou + toReview === 0 && !isNew && running.length > 0 && (
            <p className="mt-1 text-sm text-[var(--wf-text-muted)]">Results arrive here as the agents finish.</p>
          )}
        </div>

        {running.length > 0 && (
          <Block title="At work now">
            {running.map(({ project, run }) => {
              const since = timestampToMs(run.startedAt)
              return (
                <button
                  key={`${project.projectId}/${run.sessionId}/${run.taskNumber}`}
                  type="button"
                  onClick={() => requestFocus({ projectId: project.projectId, target: 'main', sessionId: run.sessionId || undefined })}
                  className="w-full text-left flex items-center gap-3 px-4 py-2.5 hover:bg-[var(--wf-bg-elevated)] first:rounded-t-[var(--wf-radius-lg)] last:rounded-b-[var(--wf-radius-lg)]"
                >
                  <Dot color={project.color} />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-sm">{runTitle(run)}</span>
                    <span className="block text-xs text-[var(--wf-text-muted)]">
                      {[single ? '' : project.name, run.taskNumber > 0 ? formatTaskNumber(run.taskNumber) : '', run.checking ? 'being checked' : '']
                        .filter(Boolean)
                        .join(', ')}
                    </span>
                  </span>
                  {since !== null && (
                    <span className="shrink-0 text-xs text-[var(--wf-text-muted)] tabular-nums">{relativeTime(since).replace(' ago', '')}</span>
                  )}
                </button>
              )
            })}
          </Block>
        )}

        {steps.length > 0 && (
          <Block title="Next">
            {steps.map((s) => (
              <div key={`${s.projectId}/${s.kind}`} className="flex items-center gap-3 px-4 py-2.5">
                <Dot color={projects.find((p) => p.projectId === s.projectId)?.color} />
                <span className="min-w-0 flex-1 text-sm">
                  {!single && <span className="font-medium">{s.project}: </span>}
                  <span className="text-[var(--wf-text-secondary)]">{s.text}</span>
                </span>
                <Button size="sm" variant={s.kind === 'run' ? 'primary' : 'secondary'} disabled={starting !== ''} onClick={() => void act(s)}>
                  {starting === s.projectId && s.kind === 'run' ? 'Starting…' : s.action}
                </Button>
              </div>
            ))}
          </Block>
        )}
        {error !== '' && <p role="alert" className="text-sm text-[var(--wf-error)]">{error}</p>}

        {isNew && (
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
        )}

        {!single && projects.length > 0 && (
          <Block title="Projects">
            {projects.map((p) => (
              <button
                key={p.projectId}
                type="button"
                onClick={() => requestFocus({ projectId: p.projectId, target: 'main' })}
                className="w-full text-left flex items-center gap-3 px-4 py-2.5 text-sm hover:bg-[var(--wf-bg-elevated)] first:rounded-t-[var(--wf-radius-lg)] last:rounded-b-[var(--wf-radius-lg)]"
              >
                <Dot color={p.color} />
                <span className="min-w-0 flex-1 truncate">{p.name}</span>
                <span className="shrink-0 text-xs text-[var(--wf-text-muted)]">{projectLine(p)}</span>
              </button>
            ))}
          </Block>
        )}
      </div>
    </div>
  )
}

function Block({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section aria-label={title}>
      <h3 className="text-sm font-semibold">{title}</h3>
      <div className="mt-2 rounded-[var(--wf-radius-lg)] border border-[var(--wf-border)] divide-y divide-[var(--wf-border)] bg-[var(--wf-bg-secondary)]">
        {children}
      </div>
    </section>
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

function Dot({ color }: { color?: string }) {
  return <span aria-hidden="true" className="w-2 h-2 rounded-full shrink-0" style={{ backgroundColor: color || '#e07040' }} />
}
