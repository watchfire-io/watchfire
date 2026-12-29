// v11.1 — sandbox settings. Mirrors internal/models/sandbox.go.
//
// Global (settings.defaults.defaultSandbox): "none" or unset = agents
// run without a sandbox (the default since v12), "auto" = sandboxed. A backend name ("seatbelt", "landlock",
// "bwrap") also means sandboxed.
//
// Project (project.sandbox): "auto" / "" = follow the global setting,
// "on" = always sandboxed, "none" = never. Legacy "off" means "none" and
// legacy "sandbox-exec" follows the global setting.

export type ProjectSandboxChoice = 'auto' | 'on' | 'none'

/** Whether the global default runs agents sandboxed. */
export function globalSandboxOn(value: string | undefined): boolean {
  const v = (value ?? '').trim().toLowerCase()
  return v !== '' && !(v === 'none' || v === 'off' || v === 'false' || v === 'disabled')
}

/** Value to store for the global toggle. */
export function globalSandboxValue(on: boolean): string {
  return on ? 'auto' : 'none'
}

/** Which project choice a stored value corresponds to. */
export function projectSandboxChoice(value: string | undefined): ProjectSandboxChoice {
  const v = (value ?? '').trim().toLowerCase()
  switch (v) {
    case '':
    case 'auto':
    case 'inherit':
    case 'default':
    case 'global':
    case 'sandbox-exec':
      return 'auto'
    case 'none':
    case 'off':
    case 'false':
    case 'disabled':
      return 'none'
    default:
      return 'on' // "on" or a specific backend
  }
}

/** Whether a project's agents end up sandboxed. */
export function effectiveSandboxOn(projectValue: string | undefined, globalValue: string | undefined): boolean {
  const choice = projectSandboxChoice(projectValue)
  if (choice === 'auto') return globalSandboxOn(globalValue)
  return choice === 'on'
}

/** Options for the project-level select. */
export function projectSandboxOptions(globalValue: string | undefined): { value: ProjectSandboxChoice; label: string }[] {
  return [
    { value: 'auto', label: `Like the global setting (${globalSandboxOn(globalValue) ? 'on' : 'off'})` },
    { value: 'on', label: 'On' },
    { value: 'none', label: 'Off' }
  ]
}

/** What to store for a project whose user picked on or off: a choice equal to the global setting follows it. */
export function projectSandboxValue(on: boolean, globalValue: string | undefined): ProjectSandboxChoice {
  if (on === globalSandboxOn(globalValue)) return 'auto'
  return on ? 'on' : 'none'
}

export const SANDBOX_HELP =
  'Keeps agents out of your credentials and personal folders, and lets them write only to the project and to caches. Without it they run with your permissions.'
