import { useEffect, useState } from 'react'
import { Monitor, Moon, RefreshCw, Sun } from 'lucide-react'
import type { Settings } from '../../generated/watchfire_pb'
import { useSettingsStore } from '../../stores/settings-store'
import { useAppStore } from '../../stores/app-store'
import { Button } from '../../components/ui/Button'
import { Input } from '../../components/ui/Input'
import { Select } from '../../components/ui/Select'
import { SettingsGroup, SettingsRow } from '../../components/ui/SettingsGroup'
import { Toggle } from '../../components/ui/Toggle'
import { daemonErrorText } from '../../lib/finish-actions'
import { cn } from '../../lib/utils'

const THEMES = [
  { key: 'system', label: 'System', icon: Monitor },
  { key: 'light', label: 'Light', icon: Sun },
  { key: 'dark', label: 'Dark', icon: Moon }
] as const

export function GeneralSection({ settings, version }: { settings: Settings; version: string }) {
  const updateSettings = useSettingsStore((s) => s.updateSettings)
  const setTheme = useAppStore((s) => s.setTheme)
  const theme = settings.appearance?.theme || 'system'
  const updates = settings.updates
  const setUpdates = (partial: Record<string, unknown>): void =>
    void updateSettings({ updates: { ...updates, ...partial } as never })

  const [checking, setChecking] = useState(false)
  const checkNow = async (): Promise<void> => {
    setChecking(true)
    try {
      await window.watchfire.checkForUpdates()
    } catch {
      // The update banner reports it.
    } finally {
      setChecking(false)
    }
  }

  return (
    <>
      <SettingsGroup title="App">
        <SettingsRow label="Theme" fieldId="theme">
          <div role="radiogroup" aria-label="Theme" className="flex rounded-[var(--wf-radius-md)] border border-[var(--wf-border)] overflow-hidden">
            {THEMES.map(({ key, label, icon: Icon }) => (
              <button
                key={key}
                type="button"
                role="radio"
                aria-checked={theme === key}
                onClick={() => {
                  setTheme(key)
                  void updateSettings({ appearance: { theme: key } })
                }}
                className={cn(
                  'flex items-center gap-1.5 px-3 py-1.5 text-xs font-medium transition-colors',
                  theme === key
                    ? 'bg-fire-500/15 text-[var(--wf-text-primary)]'
                    : 'text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]'
                )}
              >
                <Icon size={13} aria-hidden="true" /> {label}
              </button>
            ))}
          </div>
        </SettingsRow>
        <ShellRow settings={settings} />
      </SettingsGroup>

      <SettingsGroup title="Updates">
        <SettingsRow label="Version" fieldId="about-version">
          <span className="text-sm tabular-nums text-[var(--wf-text-secondary)]">{version}</span>
        </SettingsRow>
        <SettingsRow label="Look for updates" htmlFor="updates-frequency" fieldId="updates-frequency">
          <Select
            id="updates-frequency"
            value={updates?.checkOnStartup === false ? 'never' : updates?.checkFrequency || 'every_launch'}
            options={[
              { value: 'every_launch', label: 'When the app starts' },
              { value: 'daily', label: 'Once a day' },
              { value: 'weekly', label: 'Once a week' },
              { value: 'never', label: 'Never' }
            ]}
            onChange={(v) =>
              setUpdates(v === 'never' ? { checkOnStartup: false } : { checkOnStartup: true, checkFrequency: v })
            }
          />
        </SettingsRow>
        <SettingsRow label="Download updates automatically" fieldId="updates-auto-download">
          <Toggle
            ariaLabel="Download updates automatically"
            checked={updates?.autoDownload ?? false}
            onChange={(v) => setUpdates({ autoDownload: v })}
          />
        </SettingsRow>
        <SettingsRow label="Look now" fieldId="updates-check-now">
          <Button size="sm" variant="secondary" onClick={() => void checkNow()} disabled={checking}>
            <RefreshCw size={13} className={checking ? 'animate-spin' : ''} />
            {checking ? 'Looking…' : 'Check for updates'}
          </Button>
        </SettingsRow>
      </SettingsGroup>
    </>
  )
}

/** Saved when the field is left: the daemon refuses a path that is not there. */
function ShellRow({ settings }: { settings: Settings }) {
  const updateSettings = useSettingsStore((s) => s.updateSettings)
  const saved = settings.defaults?.terminalShell ?? ''
  const [shell, setShell] = useState(saved)
  const [error, setError] = useState('')
  useEffect(() => setShell(saved), [saved])

  const commit = async (value: string): Promise<void> => {
    const next = value.trim()
    if (next === saved) return
    setError('')
    try {
      await updateSettings({ defaults: { ...settings.defaults, terminalShell: next } as never })
    } catch (err) {
      setError(daemonErrorText(err))
      setShell(saved)
    }
  }

  return (
    <SettingsRow
      label="Terminal shell"
      htmlFor="terminal-shell"
      fieldId="terminal-shell"
      description="What the terminal panel starts. Terminals that are open keep theirs."
      error={error}
      wide
    >
      <div className="flex gap-2">
        <div className="flex-1">
          <Input
            id="terminal-shell"
            className="w-full font-mono"
            value={shell}
            placeholder="Your login shell"
            onChange={(e) => setShell(e.target.value)}
            onBlur={() => void commit(shell)}
          />
        </div>
        <Button
          variant="secondary"
          onClick={async () => {
            const picked = await window.watchfire.browseShellBinary()
            if (!picked) return
            setShell(picked)
            await commit(picked)
          }}
        >
          Browse…
        </Button>
      </div>
    </SettingsRow>
  )
}
