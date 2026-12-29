import { useEffect, useRef } from 'react'
import { FolderOpen } from 'lucide-react'
import type { AgentInfo } from '../../generated/watchfire_pb'
import { Button } from '../../components/ui/Button'
import { Input } from '../../components/ui/Input'
import { Select } from '../../components/ui/Select'
import { useSessionsSupported } from '../../stores/daemon-store'
import { CONFIGURABLE_FINISH_VALUES, finishActionLabel } from '../../lib/finish-actions'
import type { WizardData } from './AddProjectWizard'

interface Props {
  data: WizardData
  agents: AgentInfo[]
  agentsLoaded: boolean
  onChange: (partial: Partial<WizardData>) => void
  onFolderSelected: (path: string) => void
  /** Why the folder cannot be used. */
  pathError: string
}

export function StepProjectInfo({ data, agents, agentsLoaded, onChange, onFolderSelected, pathError }: Props) {
  const sessionsSupported = useSessionsSupported()
  const opened = useRef(false)

  const selectFolder = async (): Promise<void> => {
    const path = await window.watchfire.openFolderDialog()
    if (path) onFolderSelected(path)
  }

  // Nothing can be done here before a folder is picked, so ask for it at once.
  useEffect(() => {
    if (!data.path && !opened.current) {
      opened.current = true
      void selectFolder()
    }
  }, [])

  return (
    <div className="max-w-md space-y-5">
      <div>
        <span className="block text-sm font-medium text-[var(--wf-text-secondary)] mb-1.5">Folder</span>
        <div className="flex items-center gap-2">
          <div
            title={data.path}
            className="flex-1 min-w-0 px-3 py-2 rounded-[var(--wf-radius-md)] bg-[var(--wf-bg-primary)] border border-[var(--wf-border)] text-sm truncate"
          >
            {data.path || <span className="text-[var(--wf-text-muted)]">None picked</span>}
          </div>
          <Button variant="secondary" onClick={() => void selectFolder()}>
            <FolderOpen size={14} />
            Browse
          </Button>
        </div>
        {pathError !== '' && (
          <p className="mt-1.5 text-xs text-[var(--wf-error)]" role="alert">
            {pathError}
          </p>
        )}
      </div>

      <Input label="Name" id="wizard-name" value={data.name} onChange={(e) => onChange({ name: e.target.value })} />

      <div>
        <Select
          label="Agent"
          id="wizard-agent"
          value={data.defaultAgent}
          disabled={!agentsLoaded}
          options={[
            ...(data.defaultAgent === '' ? [{ value: '', label: agentsLoaded ? 'Pick one' : 'Loading' }] : []),
            ...agents.map((a) => ({ value: a.name, label: a.available ? a.displayName : `${a.displayName} (not installed)` }))
          ]}
          onChange={(v) => onChange({ defaultAgent: v })}
        />
        <p className="mt-1.5 text-xs text-[var(--wf-text-muted)]">Runs the tasks. You can change it later, also for a single task.</p>
      </div>

      {sessionsSupported && (
        <div className="space-y-4">
          <label className="flex items-start gap-3 cursor-pointer">
            <input
              type="checkbox"
              checked={data.workRepo}
              onChange={(e) => onChange({ workRepo: e.target.checked })}
              className="accent-fire-500 mt-1"
            />
            <span className="flex flex-col">
              <span className="text-sm font-medium">I share this repository with others</span>
              <span className="text-xs text-[var(--wf-text-muted)]">
                Watchfire adds nothing to it that you could commit by accident, and finished work opens a pull request.
              </span>
            </span>
          </label>
          {data.workRepo && (
            <div className="space-y-4 pl-7">
              <Select
                label="When a task is finished"
                id="wizard-finish-action"
                value={data.finishAction}
                options={CONFIGURABLE_FINISH_VALUES.map((value) => ({ value, label: finishActionLabel(value) }))}
                onChange={(v) => onChange({ finishAction: v })}
              />
              <Input
                label="Folder for worktrees"
                id="wizard-worktree-root"
                value={data.worktreeRoot}
                onChange={(e) => onChange({ worktreeRoot: e.target.value })}
                placeholder=".watchfire/worktrees"
              />
            </div>
          )}
        </div>
      )}
    </div>
  )
}
