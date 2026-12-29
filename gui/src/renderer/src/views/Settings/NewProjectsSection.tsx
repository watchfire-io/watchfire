import type { Settings } from '../../generated/watchfire_pb'
import { useSettingsStore } from '../../stores/settings-store'
import { SettingsGroup, SettingsRow } from '../../components/ui/SettingsGroup'
import { Toggle } from '../../components/ui/Toggle'

export function NewProjectsSection({ settings }: { settings: Settings }) {
  const updateSettings = useSettingsStore((s) => s.updateSettings)
  const defaults = settings.defaults
  const update = (partial: Record<string, unknown>): void =>
    void updateSettings({ defaults: { ...defaults, ...partial } as never })

  return (
    <SettingsGroup description="What a project starts with. Projects you have keep their own settings.">
      <SettingsRow label="Merge finished work" fieldId="auto-merge" description="Otherwise a finished task leaves its branch for you to merge.">
        <Toggle ariaLabel="Merge finished work" checked={defaults?.autoMerge ?? true} onChange={(v) => update({ autoMerge: v })} />
      </SettingsRow>
      <SettingsRow label="Delete branches once merged" fieldId="auto-delete-branch">
        <Toggle ariaLabel="Delete branches once merged" checked={defaults?.autoDeleteBranch ?? true} onChange={(v) => update({ autoDeleteBranch: v })} />
      </SettingsRow>
    </SettingsGroup>
  )
}
