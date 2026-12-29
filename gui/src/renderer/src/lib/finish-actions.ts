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

// '' is the way from before finish actions: the project's own merge switch.
export const AUTO_MERGE_LABEL = 'Merge it'
export const NO_MERGE_LABEL = 'Leave its branch and worktree'

/** Human label for any finish-action value. */
export function finishActionLabel(action: string | undefined | null, autoMerge = true): string {
  const value = (action ?? '').trim()
  if (value === '') return autoMerge ? AUTO_MERGE_LABEL : NO_MERGE_LABEL
  if (value === 'ask') return 'Ask me'
  const def = FINISH_ACTIONS.find((a) => a.action === value)
  return def ? def.label : value
}

// The two ways '' can go, as values of the project's select.
export const FINISH_AUTO_MERGE = 'auto'
export const FINISH_NO_MERGE = 'none'

/** The project's choice as one value, though it is stored in two settings. */
export function projectFinishValue(finishAction: string | undefined | null, autoMerge: boolean): string {
  const value = (finishAction ?? '').trim()
  return value !== '' ? value : autoMerge ? FINISH_AUTO_MERGE : FINISH_NO_MERGE
}

/** The two settings a choice stands for; autoMerge is left alone by the explicit actions. */
export function finishSettings(value: string): { finishAction: string; autoMerge?: boolean } {
  if (value === FINISH_AUTO_MERGE) return { finishAction: '', autoMerge: true }
  if (value === FINISH_NO_MERGE) return { finishAction: '', autoMerge: false }
  return { finishAction: value }
}

/** Options for what a project does with finished work. */
export function projectFinishOptions(): FinishOption[] {
  return [
    { value: FINISH_AUTO_MERGE, label: AUTO_MERGE_LABEL },
    { value: 'pr', label: 'Open a pull request' },
    { value: 'push', label: 'Push its branch' },
    { value: 'ask', label: 'Ask me' },
    { value: 'keep_branch', label: 'Keep its branch, remove the worktree' },
    { value: 'keep_worktree', label: 'Keep its branch and worktree' },
    { value: 'merge', label: 'Merge it, even where pull requests are on for GitHub' },
    { value: FINISH_NO_MERGE, label: NO_MERGE_LABEL }
  ]
}

/**
 * Options for the task modal's "When done" select. The empty value inherits
 * the project default and names what that currently resolves to.
 */
export function taskFinishOptions(projectFinishAction: string | undefined | null, autoMerge = true): FinishOption[] {
  return [
    { value: '', label: `Project default (${finishActionLabel(projectFinishAction, autoMerge)})` },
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
