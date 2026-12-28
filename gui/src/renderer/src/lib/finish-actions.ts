// v11 — finish actions: what Watchfire does with a session's work once the
// agent is done. Pure label / option helpers shared by the finish bar, the
// task modal, the project Workflow settings and the sessions list.

export interface FinishOption {
  value: string
  label: string
}

export interface FinishActionDef {
  action: string
  label: string
  /** Throws the work away — styled destructive and gated behind a confirm. */
  destructive: boolean
  title: string
}

/** The six explicit actions FinishSession accepts, in display order. */
export const FINISH_ACTIONS: FinishActionDef[] = [
  { action: 'pr', label: 'Open PR', destructive: false, title: 'Commit, push the branch and open a pull request' },
  { action: 'push', label: 'Push branch', destructive: false, title: 'Commit and push the branch' },
  { action: 'merge', label: 'Merge locally', destructive: false, title: 'Merge into the branch checked out in the project' },
  { action: 'keep_branch', label: 'Keep branch', destructive: false, title: 'Remove the worktree, keep the branch' },
  { action: 'keep_worktree', label: 'Keep worktree', destructive: false, title: 'Leave the branch and worktree as they are' },
  { action: 'discard', label: 'Discard', destructive: true, title: 'Delete the branch and the worktree' }
]

/** Values a project default or a per-task override may take (no `discard`). */
export const CONFIGURABLE_FINISH_VALUES = ['ask', 'pr', 'push', 'merge', 'keep_branch', 'keep_worktree']

export const LEGACY_FINISH_LABEL = 'Legacy (auto-merge settings)'

/** Human label for any finish-action value; '' is the legacy v10 path. */
export function finishActionLabel(action: string | undefined | null): string {
  const value = (action ?? '').trim()
  if (value === '') return LEGACY_FINISH_LABEL
  if (value === 'ask') return 'Ask me'
  const def = FINISH_ACTIONS.find((a) => a.action === value)
  return def ? def.label : value
}

/** Options for the project Workflow "When done" select. */
export function workflowFinishOptions(): FinishOption[] {
  return [
    { value: '', label: LEGACY_FINISH_LABEL },
    ...CONFIGURABLE_FINISH_VALUES.map((value) => ({ value, label: finishActionLabel(value) }))
  ]
}

/**
 * Options for the task modal's "When done" select. The empty value inherits
 * the project default and names what that currently resolves to.
 */
export function taskFinishOptions(projectFinishAction: string | undefined | null): FinishOption[] {
  return [
    { value: '', label: `Project default (${finishActionLabel(projectFinishAction)})` },
    ...CONFIGURABLE_FINISH_VALUES.map((value) => ({ value, label: finishActionLabel(value) }))
  ]
}

/**
 * A stored per-task override is only offered back if the select knows it;
 * anything unknown (hand-edited YAML) falls back to the project default
 * rather than rendering a blank select.
 */
export function normalizeTaskFinish(finish: string | undefined | null): string {
  const value = (finish ?? '').trim()
  return CONFIGURABLE_FINISH_VALUES.includes(value) ? value : ''
}

/** Secondary text for work that is waiting on a finish choice. */
export function waitingFinishText(finishAction: string | undefined | null): string {
  const value = (finishAction ?? '').trim()
  if (value === '' || value === 'ask') return 'Waiting for your finish choice'
  return `Waiting to finish · ${finishActionLabel(value)}`
}

/** Past-tense confirmation shown after FinishSession succeeds. */
export function finishedText(action: string, hasPrUrl: boolean, checking = false): string {
  if (checking) return `Checking the work first — then: ${finishActionLabel(action)}`
  switch (action) {
    case 'pr':
      return hasPrUrl ? 'Pull request opened' : 'Branch pushed for a pull request'
    case 'push':
      return 'Branch pushed'
    case 'merge':
      return 'Merged locally'
    case 'keep_branch':
      return 'Branch kept'
    case 'keep_worktree':
      return 'Worktree kept'
    case 'discard':
      return 'Work discarded'
    default:
      return 'Finished'
  }
}

/** Toast text after a successful finish; carries the PR link when there is one. */
export function finishedToastText(taskLabel: string, action: string, prUrl: string | undefined | null, checking = false): string {
  const url = (prUrl ?? '').trim()
  const base = `${taskLabel} · ${finishedText(action, url !== '', checking)}`
  return url !== '' ? `${base}: ${url}` : base
}

/**
 * Whether the task modal offers the "When done" select. A legacy project
 * (no workflow finish action) with a task that has no override keeps the v10
 * modal exactly; the select appears once either side has a value.
 */
export function showTaskFinishSelect(
  projectFinishAction: string | undefined | null,
  taskFinish: string | undefined | null,
  sessionsSupported: boolean
): boolean {
  if (!sessionsSupported) return false
  return (projectFinishAction ?? '').trim() !== '' || (taskFinish ?? '').trim() !== ''
}

/** Strip transport framing so only the daemon's own words remain. */
export function stripErrorFraming(message: string): string {
  let out = message.trim()
  // Repeat: a ConnectError can wrap a gRPC status string, in either order.
  for (let i = 0; i < 4; i++) {
    const next = out
      .replace(/^ConnectError:\s*/i, '')
      .replace(/^\[[a-z_]+\]\s*/i, '')
      .replace(/^rpc error:\s*code\s*=\s*\w+\s+desc\s*=\s*/i, '')
    if (next === out) break
    out = next
  }
  return out
}

/**
 * The daemon's message without the gRPC "[code]" / "rpc error: code = … desc
 * = " framing, so finish / import failures read as the daemon wrote them.
 */
export function daemonErrorText(err: unknown): string {
  if (err && typeof err === 'object') {
    const raw = (err as { rawMessage?: unknown }).rawMessage
    if (typeof raw === 'string' && raw !== '') return stripErrorFraming(raw)
    const msg = (err as { message?: unknown }).message
    if (typeof msg === 'string' && msg !== '') return stripErrorFraming(msg)
  }
  return stripErrorFraming(String(err))
}
