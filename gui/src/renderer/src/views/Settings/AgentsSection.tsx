import { useEffect, useState } from 'react'
import type { AgentInfo, Settings } from '../../generated/watchfire_pb'
import { useSettingsStore } from '../../stores/settings-store'
import { useToast } from '../../components/ui/Toast'
import { Input } from '../../components/ui/Input'
import { Select, type SelectOption } from '../../components/ui/Select'
import { SettingsGroup, SettingsRow } from '../../components/ui/SettingsGroup'
import { Toggle } from '../../components/ui/Toggle'
import { daemonErrorText } from '../../lib/finish-actions'
import { SANDBOX_HELP, globalSandboxOn, globalSandboxValue } from '../../lib/sandbox'

interface Props {
  settings: Settings
  agents: AgentInfo[]
  agentsLoaded: boolean
}

export function AgentsSection({ settings, agents, agentsLoaded }: Props) {
  const updateSettings = useSettingsStore((s) => s.updateSettings)
  const { toast } = useToast()
  const defaults = settings.defaults
  const update = async (partial: Record<string, unknown>): Promise<void> => {
    try {
      await updateSettings({ defaults: { ...defaults, ...partial } as never })
    } catch (err) {
      toast(daemonErrorText(err), 'error')
    }
  }

  const current = defaults?.defaultAgent ?? ''
  const options: SelectOption[] = [
    { value: '', label: 'Ask for each project' },
    ...agents.map((a) => ({ value: a.name, label: a.available ? a.displayName : `${a.displayName} (not installed)` }))
  ]
  if (current && !agents.some((a) => a.name === current)) options.push({ value: current, label: current })

  const savePath = async (name: string, path: string): Promise<void> => {
    const all: { [key: string]: { path: string } } = {}
    for (const [k, v] of Object.entries(settings.agents ?? {})) all[k] = { path: v.path }
    all[name] = { path }
    try {
      await updateSettings({ agents: all })
    } catch (err) {
      toast(daemonErrorText(err), 'error')
    }
  }

  return (
    <>
      <SettingsGroup title="How agents run">
        <SettingsRow label="Agent for new projects" htmlFor="default-agent" fieldId="default-agent">
          <Select id="default-agent" value={current} options={options} disabled={!agentsLoaded} onChange={(v) => void update({ defaultAgent: v })} />
        </SettingsRow>
        <SettingsRow
          label="Sandbox"
          fieldId="sandbox"
          description={`${SANDBOX_HELP} Each project can decide for itself. Agents that are running keep what they started with.`}
        >
          <Toggle
            ariaLabel="Sandbox"
            checked={globalSandboxOn(defaults?.defaultSandbox)}
            onChange={(v) => void update({ defaultSandbox: globalSandboxValue(v) })}
          />
        </SettingsRow>
      </SettingsGroup>

      <SettingsGroup title="Programs" description="Watchfire finds these by itself. Enter a path to use another copy.">
        {!agentsLoaded ? (
          <p className="px-4 py-3 text-sm text-[var(--wf-text-muted)]">Loading</p>
        ) : (
          agents.map((a, i) => (
            <PathRow
              key={a.name}
              agent={a}
              saved={settings.agents?.[a.name]?.path ?? ''}
              fieldId={i === 0 ? 'agent-paths' : undefined}
              onSave={(p) => void savePath(a.name, p)}
            />
          ))
        )}
      </SettingsGroup>
    </>
  )
}

function PathRow({ agent, saved, fieldId, onSave }: { agent: AgentInfo; saved: string; fieldId?: string; onSave: (path: string) => void }) {
  const [path, setPath] = useState(saved)
  useEffect(() => setPath(saved), [saved])
  const id = `agent-path-${agent.name}`
  return (
    <SettingsRow label={agent.displayName} htmlFor={id} fieldId={fieldId} description={agent.available ? 'Found' : 'Not found on this computer'}>
      <Input
        id={id}
        className="w-72 font-mono text-xs"
        value={path}
        placeholder={agent.available ? 'Found by itself' : 'Path to the program'}
        onChange={(e) => setPath(e.target.value)}
        onBlur={() => {
          if (path.trim() !== saved) onSave(path.trim())
        }}
      />
    </SettingsRow>
  )
}
