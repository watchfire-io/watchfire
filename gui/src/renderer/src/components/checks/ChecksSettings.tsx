import { useEffect, useRef, useState } from 'react'
import { Plus, X } from 'lucide-react'
import type { Project } from '../../generated/watchfire_pb'
import { getProjectClient } from '../../lib/grpc-client'
import { daemonErrorText } from '../../lib/finish-actions'
import { buildWorkflowUpdate } from '../../lib/workflow'
import {
  DEFAULT_CHECK_TIMEOUT,
  buildChecksUpdate,
  checksFields,
  mergeChecks,
  sameChecks,
  type ChecksFields
} from '../../lib/checks'
import { useProjectsStore } from '../../stores/projects-store'
import { Button } from '../ui/Button'
import { Input } from '../ui/Input'
import { SettingsGroup, SettingsRow } from '../ui/SettingsGroup'
import { Select, type SelectOption } from '../ui/Select'
import { useToast } from '../ui/Toast'

interface Props {
  projectId: string
  project: Project
  agentOptions: SelectOption[]
}

/**
 * v12 — the project's checks. Unlike the other settings this is a form with a
 * Save button: a half-typed command must never become what work has to pass.
 */
export function ChecksSettings({ projectId, project, agentOptions }: Props) {
  const { toast } = useToast()
  const fetchProjects = useProjectsStore((s) => s.fetchProjects)
  const saved = checksFields(project.checks)
  const savedKey = JSON.stringify(saved)
  const [form, setForm] = useState<ChecksFields>(saved)
  const [setup, setSetup] = useState('') // suggested, saved along with the form
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const base = useRef(saved) // what the edits in the form were made to

  // Follow the daemon's version unless the user has edits of their own.
  useEffect(() => {
    if (!sameChecks(form, base.current)) return
    base.current = JSON.parse(savedKey) as ChecksFields
    setForm(base.current)
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only when the saved checks change
  }, [savedKey])

  // They may have changed on the command line since the projects were read.
  useEffect(() => void fetchProjects(), [projectId, fetchProjects])

  const dirty = !sameChecks(form, saved) || setup !== ''
  const patch = (p: Partial<ChecksFields>): void => setForm((f) => ({ ...f, ...p }))
  const patchCheck = (i: number, p: Partial<ChecksFields['checks'][number]>): void =>
    patch({ checks: form.checks.map((c, j) => (j === i ? { ...c, ...p } : c)) })

  const suggest = async (): Promise<void> => {
    try {
      const s = await getProjectClient().suggestChecks({ projectId })
      const suggested = checksFields(s.checks)
      if (suggested.checks.length === 0) {
        toast('Found no test, lint or build commands in this repository', 'info')
        return
      }
      const known = new Set(form.checks.map((c) => c.command.trim()))
      patch({
        checks: [
          ...form.checks.filter((c) => c.name.trim() !== '' || c.command.trim() !== ''),
          ...suggested.checks.filter((c) => !known.has(c.command))
        ],
        runCommand: form.runCommand || suggested.runCommand
      })
      if (s.setupCommand !== '' && !project.workflow?.setupCommand) setSetup(s.setupCommand)
    } catch (err) {
      toast(daemonErrorText(err), 'error')
    }
  }

  const save = async (): Promise<void> => {
    setBusy(true)
    setError('')
    try {
      const now = await getProjectClient().getProject({ projectId })
      const checks = mergeChecks(base.current, form, checksFields(now.checks))
      await getProjectClient().updateProject({
        projectId,
        checks,
        ...(setup !== '' && !now.workflow?.setupCommand
          ? { workflow: buildWorkflowUpdate(now.workflow, { setupCommand: setup }) }
          : {})
      })
      base.current = checks
      setForm(checks)
      setSetup('')
      await fetchProjects()
    } catch (err) {
      setError(daemonErrorText(err))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="space-y-8">
      <SettingsGroup
        title="Checks"
        description="Commands finished work must pass before it is merged. When one fails, the agent gets the output and up to three attempts to fix it; then the task waits for you."
      >
      <div className="px-4 py-3 space-y-2">
        {form.checks.length === 0 && (
          <p className="text-sm text-[var(--wf-text-secondary)]">None yet: finished work is merged as it is.</p>
        )}
        {form.checks.map((c, i) => (
          <div key={i} className="flex items-center gap-2">
            <Input
              aria-label="Check name"
              id={`check-name-${i}`}
              className="w-24"
              placeholder="test"
              value={c.name}
              onChange={(e) => patchCheck(i, { name: e.target.value })}
            />
            <div className="flex-1 min-w-0">
              <Input
                aria-label="Check command"
                id={`check-command-${i}`}
                className="w-full font-mono"
                placeholder="npm test"
                value={c.command}
                onChange={(e) => patchCheck(i, { command: e.target.value })}
              />
            </div>
            <button
              type="button"
              aria-label={`Remove check ${c.name || i + 1}`}
              title="Remove"
              onClick={() => patch({ checks: form.checks.filter((_, j) => j !== i) })}
              className="p-1 text-[var(--wf-text-muted)] hover:text-[var(--wf-error)] transition-colors"
            >
              <X size={14} />
            </button>
          </div>
        ))}
        <div className="flex items-center gap-2">
          <Button
            variant="secondary"
            size="sm"
            onClick={() => patch({ checks: [...form.checks, { name: '', command: '' }] })}
          >
            <Plus size={12} /> Add check
          </Button>
          <Button variant="ghost" size="sm" onClick={() => void suggest()}>
            Find them in the repository
          </Button>
        </div>
      </div>

      {setup !== '' && (
        <div className="px-4 py-3 flex items-center gap-2 text-xs text-[var(--wf-text-secondary)]">
          <span className="min-w-0">
            Also sets the setup command to <code className="font-mono">{setup}</code>, so that new
            worktrees have their dependencies.
          </span>
          <Button variant="ghost" size="sm" onClick={() => setSetup('')}>
            Don&apos;t
          </Button>
        </div>
      )}
        <SettingsRow label="Minutes per check" htmlFor="checks-timeout" description="A check that takes longer has failed.">
          <Input
            id="checks-timeout"
            type="number"
            min={1}
            step={1}
            className="w-20"
            value={form.timeoutMinutes || ''}
            placeholder={String(DEFAULT_CHECK_TIMEOUT)}
            onChange={(e) => patch({ timeoutMinutes: Number(e.target.value) || 0 })}
          />
        </SettingsRow>
      </SettingsGroup>

      <SettingsGroup title="Review">
        <SettingsRow
          label="Reviewing agent"
          htmlFor="checks-reviewer"
          description="Reads the changes once the checks pass and can ask for a fix. If it cannot answer, the work is not held back."
        >
          <Select
            id="checks-reviewer"
            value={form.reviewer}
            options={[{ value: '', label: 'Off' }, ...agentOptions]}
            onChange={(v) => patch({ reviewer: v })}
          />
        </SettingsRow>
        <SettingsRow
          label="Run command"
          htmlFor="checks-run-command"
          description="Starts your app, so that you can try finished work from its review. It has to listen on the port in PORT."
        >
          <Input
            id="checks-run-command"
            className="w-72 font-mono"
            value={form.runCommand}
            placeholder="npm run dev"
            onChange={(e) => patch({ runCommand: e.target.value })}
          />
        </SettingsRow>
      </SettingsGroup>

      {error !== '' && <p className="text-xs text-[var(--wf-error)]">{error}</p>}
      {dirty && (
        <div className="sticky bottom-0 -mx-6 px-6 py-3 flex items-center gap-2 bg-[var(--wf-bg-primary)] border-t border-[var(--wf-border)]">
          <Button size="sm" disabled={busy} onClick={() => void save()}>
            Save
          </Button>
          <Button
            variant="ghost"
            size="sm"
            disabled={busy}
            onClick={() => {
              base.current = saved
              setForm(saved)
              setSetup('')
              setError('')
            }}
          >
            Undo changes
          </Button>
        </div>
      )}
    </div>
  )
}
