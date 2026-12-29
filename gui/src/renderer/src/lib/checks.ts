// v12 — checks: what finished work must pass before it lands. Pure helpers
// for the settings section, the task row and the finish dialog.

export interface CheckFields {
  name: string
  command: string
}

export interface ChecksFields {
  checks: CheckFields[]
  timeoutMinutes: number
  reviewer: string
  runCommand: string
}

export const CHECKS_API_LEVEL = 12
export const DEFAULT_CHECK_TIMEOUT = 15
export const MAX_FIX_ATTEMPTS = 3

/** True when the connected daemon runs checks. Unknown counts as no. */
export function supportsChecks(apiLevel: number | null | undefined): boolean {
  return typeof apiLevel === 'number' && apiLevel >= CHECKS_API_LEVEL
}

type ChecksInput = {
  checks?: Partial<CheckFields>[]
  timeoutMinutes?: number
  reviewer?: string
  runCommand?: string
}

/** A plain, complete block from whatever the daemon sent. */
export function checksFields(c: ChecksInput | null | undefined): ChecksFields {
  return {
    checks: (c?.checks ?? []).map((x) => ({ name: x.name ?? '', command: x.command ?? '' })),
    timeoutMinutes: c?.timeoutMinutes ?? 0,
    reviewer: c?.reviewer ?? '',
    runCommand: c?.runCommand ?? ''
  }
}

/** What to send: trimmed, without rows that were left empty. */
export function buildChecksUpdate(c: ChecksFields): ChecksFields {
  return {
    checks: c.checks
      .map((x) => ({ name: x.name.trim(), command: x.command.trim() }))
      .filter((x) => x.name !== '' || x.command !== ''),
    timeoutMinutes: Math.max(0, Math.trunc(Number(c.timeoutMinutes) || 0)),
    reviewer: c.reviewer.trim(),
    runCommand: c.runCommand.trim()
  }
}

export function sameChecks(a: ChecksFields, b: ChecksFields): boolean {
  return JSON.stringify(buildChecksUpdate(a)) === JSON.stringify(buildChecksUpdate(b))
}

/**
 * The user's edits, made to `base`, applied to what is saved by now: checks
 * may have been added on the command line or in another window meanwhile.
 */
export function mergeChecks(base: ChecksFields, form: ChecksFields, latest: ChecksFields): ChecksFields {
  const [b, f, l] = [base, form, latest].map(buildChecksUpdate)
  const known = new Set([...b.checks, ...f.checks].map((c) => c.command))
  const listEdited = JSON.stringify(b.checks) !== JSON.stringify(f.checks)
  return {
    checks: listEdited ? [...f.checks, ...l.checks.filter((c) => !known.has(c.command))] : l.checks,
    timeoutMinutes: f.timeoutMinutes !== b.timeoutMinutes ? f.timeoutMinutes : l.timeoutMinutes,
    reviewer: f.reviewer !== b.reviewer ? f.reviewer : l.reviewer,
    runCommand: f.runCommand !== b.runCommand ? f.runCommand : l.runCommand
  }
}

export interface VerifyBadge {
  label: string
  title: string
  tone: 'busy' | 'warn' | 'bad'
}

/** The task row's chip, or null when there is nothing to say. */
export function verifyBadge(task: {
  verifyState?: string
  verifyAttempts?: number
  finishError?: string
}): VerifyBadge | null {
  switch (task.verifyState) {
    case 'checking':
      return { label: 'Checking', title: 'The work is being checked; it lands when it passes', tone: 'busy' }
    case 'fixing': {
      const n = task.verifyAttempts ?? 0
      return {
        label: n > 0 ? `Fixing ${n}/${MAX_FIX_ATTEMPTS}` : 'To fix',
        title: 'The work did not pass; an agent gets the output and repairs it',
        tone: 'warn'
      }
    }
    case 'failed':
      return { label: 'Checks failed', title: task.finishError || 'The work did not pass and waits for you', tone: 'bad' }
    default:
      return null
  }
}

export function checkStatusLabel(status: string): string {
  switch (status) {
    case 'passed':
      return 'Passed'
    case 'failed':
      return 'Failed'
    case 'timed_out':
      return 'Timed out'
    case 'running':
      return 'Running'
    default:
      return status
  }
}

/** "0.4s", "12s", "3m 05s" */
export function checkDuration(ms: bigint | number): string {
  const total = Number(ms) / 1000
  if (total < 10) return `${total.toFixed(1)}s`
  if (total < 60) return `${Math.round(total)}s`
  const seconds = Math.round(total)
  return `${Math.floor(seconds / 60)}m ${String(seconds % 60).padStart(2, '0')}s`
}
