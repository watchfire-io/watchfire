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
  { action: 'pr', label: 'Open PR', destructive: false, title: 'Push the branch and open a pull request' },
  { action: 'push', label: 'Push branch', destructive: false, title: 'Push the branch to the remote, no pull request' },
  { action: 'merge', label: 'Merge locally', destructive: false, title: 'Merge the branch into the base branch locally' },
  { action: 'keep_branch', label: 'Keep branch', destructive: false, title: 'Remove the worktree, keep the branch' },
  { action: 'keep_worktree', label: 'Keep worktree', destructive: false, title: 'Leave the worktree and branch as they are' },
  { action: 'discard', label: 'Discard', destructive: true, title: 'Delete the worktree and the branch — the work is lost' }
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
export function finishedText(action: string, hasPrUrl: boolean): string {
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

/**
 * The daemon's message without the gRPC "[code]" framing ConnectError adds to
 * `String(err)`, so finish / import failures read as the daemon wrote them.
 */
export function daemonErrorText(err: unknown): string {
  if (err && typeof err === 'object') {
    const raw = (err as { rawMessage?: unknown }).rawMessage
    if (typeof raw === 'string' && raw !== '') return raw
    const msg = (err as { message?: unknown }).message
    if (typeof msg === 'string' && msg !== '') return msg.replace(/^\[[a-z_]+\]\s*/, '')
  }
  return String(err)
}
