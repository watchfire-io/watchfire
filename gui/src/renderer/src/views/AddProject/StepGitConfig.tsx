import { Toggle } from '../../components/ui/Toggle'
import { Input } from '../../components/ui/Input'
import { Select } from '../../components/ui/Select'
import { useSessionsSupported } from '../../stores/daemon-store'
import { CONFIGURABLE_FINISH_VALUES, finishActionLabel } from '../../lib/finish-actions'
import type { WizardData } from './AddProjectWizard'

interface Props {
  data: WizardData
  onChange: (partial: Partial<WizardData>) => void
}

export function StepGitConfig({ data, onChange }: Props) {
  // v11 — the work-repository preset needs a daemon that understands it.
  const sessionsSupported = useSessionsSupported()
  return (
    <div className="max-w-md space-y-5">
      <div className="space-y-4">
        <Toggle
          checked={data.autoMerge}
          onChange={(v) => onChange({ autoMerge: v })}
          label="Auto-merge"
          description="Merge task branches when done"
        />
        <Toggle
          checked={data.autoDeleteBranch}
          onChange={(v) => onChange({ autoDeleteBranch: v })}
          label="Auto-delete branches"
          description="Remove worktree branches after merge"
        />
        <Toggle
          checked={data.autoStartTasks}
          onChange={(v) => onChange({ autoStartTasks: v })}
          label="Auto-start tasks"
          description="Chain to the next ready task automatically"
        />
      </div>

      {sessionsSupported && (
        <div className="pt-4 border-t border-[var(--wf-border)] space-y-4">
          <label className="flex items-start gap-3 cursor-pointer">
            <input
              type="checkbox"
              checked={data.workRepo}
              onChange={(e) => onChange({ workRepo: e.target.checked })}
              className="accent-fire-500 mt-1"
            />
            <span className="flex flex-col">
              <span className="text-sm font-medium text-[var(--wf-text-primary)]">
                Work repository (leave no trace)
              </span>
              <span className="text-xs text-[var(--wf-text-muted)]">
                For a repository you share with others: .watchfire is hidden through
                .git/info/exclude instead of a committed .gitignore change, finished
                work opens a pull request, and worktrees live outside the checkout.
              </span>
            </span>
          </label>

          {data.workRepo && (
            <div className="space-y-4 pl-7">
              <Select
                label="When done"
                id="wizard-finish-action"
                value={data.finishAction}
                options={CONFIGURABLE_FINISH_VALUES.map((value) => ({
                  value,
                  label: finishActionLabel(value)
                }))}
                onChange={(v) => onChange({ finishAction: v })}
              />
              <Input
                label="Worktree root"
                id="wizard-worktree-root"
                value={data.worktreeRoot}
                onChange={(e) => onChange({ worktreeRoot: e.target.value })}
                placeholder="<project>/.watchfire/worktrees"
              />
            </div>
          )}
        </div>
      )}
    </div>
  )
}
