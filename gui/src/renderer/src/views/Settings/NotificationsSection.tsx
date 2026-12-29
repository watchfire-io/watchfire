import { useState, useEffect } from 'react'
import type { Settings, NotificationsConfig } from '../../generated/watchfire_pb'
import { useSettingsStore } from '../../stores/settings-store'
import { useToast } from '../../components/ui/Toast'
import { Select } from '../../components/ui/Select'
import { SettingsGroup, SettingsRow } from '../../components/ui/SettingsGroup'
import { Toggle } from '../../components/ui/Toggle'
import { Input } from '../../components/ui/Input'

interface Props {
  settings: Settings
}

const TIME_RE = /^([01]\d|2[0-3]):[0-5]\d$/

const DEFAULTS: NonNullable<NotificationsConfig> = {
  $typeName: 'watchfire.NotificationsConfig',
  enabled: true,
  events: {
    $typeName: 'watchfire.NotificationsEvents',
    taskFailed: true,
    runComplete: true,
    weeklyDigest: false,
  },
  sounds: {
    $typeName: 'watchfire.NotificationsSounds',
    enabled: true,
    taskFailed: true,
    runComplete: true,
    volume: 0.6,
  },
  quietHours: {
    $typeName: 'watchfire.QuietHoursConfig',
    enabled: false,
    start: '22:00',
    end: '08:00',
  },
  digestSchedule: 'MON 09:00',
} as unknown as NotificationsConfig

// Schedule presets surfaced in the dropdown. The value matches the cron-ish
// string the daemon's `models.ParseDigestSchedule` accepts.
const SCHEDULE_PRESETS: { value: string; label: string }[] = [
  { value: 'MON 09:00', label: 'Mon 09:00' },
  { value: 'MON 18:00', label: 'Mon 18:00' },
  { value: 'FRI 17:00', label: 'Fri 17:00' },
  { value: 'DAILY 09:00', label: 'Daily 09:00' }
]

function readPrefs(settings: Settings): NotificationsConfig {
  // The daemon always populates the block on GetSettings (Normalize fills in
  // defaults), so this is mostly defensive — but a stale TS binding or test
  // fixture with a missing block must not crash the UI.
  const live = settings.defaults?.notifications
  if (live) return live
  return DEFAULTS
}

export function NotificationsSection({ settings }: Props) {
  const updateSettings = useSettingsStore((s) => s.updateSettings)
  const { toast } = useToast()
  const prefs = readPrefs(settings)

  const [start, setStart] = useState(prefs.quietHours?.start || '22:00')
  const [end, setEnd] = useState(prefs.quietHours?.end || '08:00')
  const [startErr, setStartErr] = useState<string | undefined>()
  const [endErr, setEndErr] = useState<string | undefined>()

  // Sync local input state when the store updates from elsewhere (fsnotify
  // re-read, another window edited the file). Without this the local input
  // state would drift from the saved value.
  useEffect(() => {
    setStart(prefs.quietHours?.start || '22:00')
    setEnd(prefs.quietHours?.end || '08:00')
  }, [prefs.quietHours?.start, prefs.quietHours?.end])

  const push = async (next: NotificationsConfig) => {
    try {
      // Spread the existing defaults so unrelated flags (auto_merge, agent
      // selection, etc.) survive the partial update — the daemon's
      // UpdateSettings overwrites every field in the defaults block, so we
      // resend the rest verbatim.
      const existing = settings.defaults ?? {}
      await updateSettings({
        defaults: {
          ...(existing as Record<string, unknown>),
          notifications: next
        } as never
      })
    } catch (err) {
      toast(`Failed to save notifications: ${(err as Error).message}`, 'error')
    }
  }

  const setEnabled = (v: boolean) => push({ ...prefs, enabled: v })
  const setEventTaskFailed = (v: boolean) =>
    push({
      ...prefs,
      events: { ...prefs.events!, taskFailed: v }
    } as NotificationsConfig)
  const setEventRunComplete = (v: boolean) =>
    push({
      ...prefs,
      events: { ...prefs.events!, runComplete: v }
    } as NotificationsConfig)
  const setEventWeeklyDigest = (v: boolean) =>
    push({
      ...prefs,
      events: { ...prefs.events!, weeklyDigest: v }
    } as NotificationsConfig)
  const setDigestSchedule = (v: string) =>
    push({
      ...prefs,
      digestSchedule: v
    } as NotificationsConfig)
  const setSoundsEnabled = (v: boolean) =>
    push({
      ...prefs,
      sounds: { ...prefs.sounds!, enabled: v }
    } as NotificationsConfig)
  const setSoundTaskFailed = (v: boolean) =>
    push({
      ...prefs,
      sounds: { ...prefs.sounds!, taskFailed: v }
    } as NotificationsConfig)
  const setSoundRunComplete = (v: boolean) =>
    push({
      ...prefs,
      sounds: { ...prefs.sounds!, runComplete: v }
    } as NotificationsConfig)
  const setVolume = (v: number) =>
    push({
      ...prefs,
      sounds: { ...prefs.sounds!, volume: v }
    } as NotificationsConfig)
  const setQuietEnabled = (v: boolean) =>
    push({
      ...prefs,
      quietHours: { ...prefs.quietHours!, enabled: v }
    } as NotificationsConfig)

  const commitStart = (v: string) => {
    if (!TIME_RE.test(v)) {
      setStartErr('Use HH:MM (00:00–23:59)')
      return
    }
    setStartErr(undefined)
    push({
      ...prefs,
      quietHours: { ...prefs.quietHours!, start: v }
    } as NotificationsConfig)
  }
  const commitEnd = (v: string) => {
    if (!TIME_RE.test(v)) {
      setEndErr('Use HH:MM (00:00–23:59)')
      return
    }
    setEndErr(undefined)
    push({
      ...prefs,
      quietHours: { ...prefs.quietHours!, end: v }
    } as NotificationsConfig)
  }

  const volumePct = Math.round((prefs.sounds?.volume ?? 0) * 100)

  const on = prefs.enabled
  const soundsOn = on && (prefs.sounds?.enabled ?? true)
  const digestOn = on && (prefs.events?.weeklyDigest ?? false)
  const quietOn = on && (prefs.quietHours?.enabled ?? false)
  const schedules = SCHEDULE_PRESETS.map((p) => ({ value: p.value, label: p.label }))
  if (prefs.digestSchedule && !SCHEDULE_PRESETS.some((p) => p.value === prefs.digestSchedule)) {
    schedules.push({ value: prefs.digestSchedule, label: prefs.digestSchedule })
  }
  const toggle = (
    fieldId: string,
    label: string,
    checked: boolean,
    onChange: (v: boolean) => void,
    enabled: boolean,
    description?: string
  ) => (
    <SettingsRow label={label} fieldId={fieldId} description={description}>
      <Toggle ariaLabel={label} checked={checked} onChange={onChange} disabled={!enabled} />
    </SettingsRow>
  )

  return (
    <>
      <SettingsGroup>
        {toggle('notifications-enabled', 'Notifications', on, setEnabled, true)}
        {toggle('notifications-task-failed', 'When a task fails or waits for you', prefs.events?.taskFailed ?? true, setEventTaskFailed, on)}
        {toggle('notifications-run-complete', 'When a run is over', prefs.events?.runComplete ?? true, setEventRunComplete, on)}
      </SettingsGroup>

      <SettingsGroup title="Weekly digest">
        {toggle('notifications-weekly-digest', 'Send a summary of the week', prefs.events?.weeklyDigest ?? false, setEventWeeklyDigest, on)}
        <SettingsRow label="When" htmlFor="digest-schedule" fieldId="notifications-digest-schedule">
          <Select id="digest-schedule" value={prefs.digestSchedule || 'MON 09:00'} options={schedules} disabled={!digestOn} onChange={setDigestSchedule} />
        </SettingsRow>
      </SettingsGroup>

      <SettingsGroup title="Sounds">
        {toggle('notifications-sounds', 'Play sounds', prefs.sounds?.enabled ?? true, setSoundsEnabled, on)}
        {toggle('notifications-sound-task-failed', 'When a task fails', prefs.sounds?.taskFailed ?? true, setSoundTaskFailed, soundsOn)}
        {toggle('notifications-sound-run-complete', 'When a run is over', prefs.sounds?.runComplete ?? true, setSoundRunComplete, soundsOn)}
        <SettingsRow label="Volume" htmlFor="notifications-volume" fieldId="notifications-volume">
          <div className="flex items-center gap-3">
            <input
              id="notifications-volume"
              type="range"
              min={0}
              max={100}
              value={volumePct}
              disabled={!soundsOn}
              onChange={(e) => setVolume(Number(e.target.value) / 100)}
              className="w-40 accent-fire-500"
            />
            <span className="w-10 text-right text-xs tabular-nums text-[var(--wf-text-muted)]">{volumePct}%</span>
          </div>
        </SettingsRow>
      </SettingsGroup>

      <SettingsGroup title="Quiet hours">
        {toggle('notifications-quiet-hours', 'No notifications during these hours', prefs.quietHours?.enabled ?? false, setQuietEnabled, on)}
        <SettingsRow label="Every day" error={startErr ?? endErr}>
          <div className="flex items-center gap-2 text-sm text-[var(--wf-text-muted)]">
            <Input
              id="quiet-start"
              aria-label="Quiet hours start"
              className="w-20 tabular-nums"
              value={start}
              onChange={(e) => setStart(e.target.value)}
              onBlur={() => commitStart(start)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') commitStart(start)
              }}
              placeholder="22:00"
              disabled={!quietOn}
            />
            to
            <Input
              id="quiet-end"
              aria-label="Quiet hours end"
              className="w-20 tabular-nums"
              value={end}
              onChange={(e) => setEnd(e.target.value)}
              onBlur={() => commitEnd(end)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') commitEnd(end)
              }}
              placeholder="08:00"
              disabled={!quietOn}
            />
          </div>
        </SettingsRow>
      </SettingsGroup>
    </>
  )
}
