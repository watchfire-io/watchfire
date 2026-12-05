// v11 — project workflow settings: pure helpers for the Workflow settings
// section, the add-project "work repository" preset and the run controls.
//
// UpdateProjectRequest.workflow REPLACES the project's whole workflow block,
// so every update must carry the complete current block with the change
// applied — `buildWorkflowUpdate` is the only way the GUI builds one.

export interface WorkflowFields {
  finishAction: string
  prDraft: boolean
  baseRef: string
  branchTemplate: string
  pushRemote: string
  prBaseRepo: string
  prBaseBranch: string
  worktreeRoot: string
  setupCommand: string
  maxParallel: number
}

export const EMPTY_WORKFLOW: WorkflowFields = {
  finishAction: '',
  prDraft: false,
  baseRef: '',
  branchTemplate: '',
  pushRemote: '',
  prBaseRepo: '',
  prBaseBranch: '',
  worktreeRoot: '',
  setupCommand: '',
  maxParallel: 0
}

export const MAX_LANES = 16

export const BRANCH_TEMPLATE_HINT = 'Placeholders: {number} {slug} {issue} {id}'

function str(v: unknown): string {
  return typeof v === 'string' ? v : ''
}

function lanes(v: unknown): number {
  const n = typeof v === 'number' ? v : Number(v)
  if (!Number.isFinite(n)) return 0
  return Math.min(MAX_LANES, Math.max(0, Math.trunc(n)))
}

/**
 * Normalise whatever the daemon sent (a protobuf message, undefined on a
 * legacy project or an old daemon) into a plain, complete block.
 */
export function workflowFields(w: Partial<WorkflowFields> | null | undefined): WorkflowFields {
  return {
    finishAction: str(w?.finishAction),
    prDraft: w?.prDraft === true,
    baseRef: str(w?.baseRef),
    branchTemplate: str(w?.branchTemplate),
    pushRemote: str(w?.pushRemote),
    prBaseRepo: str(w?.prBaseRepo),
    prBaseBranch: str(w?.prBaseBranch),
    worktreeRoot: str(w?.worktreeRoot),
    setupCommand: str(w?.setupCommand),
    maxParallel: lanes(w?.maxParallel)
  }
}

/**
 * The full block to send on UpdateProject: the current block with `patch`
 * applied, strings trimmed and maxParallel clamped to 0..16. Never partial.
 */
export function buildWorkflowUpdate(
  current: Partial<WorkflowFields> | null | undefined,
  patch: Partial<WorkflowFields> = {}
): WorkflowFields {
  const merged = workflowFields({ ...workflowFields(current), ...patch })
  return {
    finishAction: merged.finishAction.trim(),
    prDraft: merged.prDraft,
    baseRef: merged.baseRef.trim(),
    branchTemplate: merged.branchTemplate.trim(),
    pushRemote: merged.pushRemote.trim(),
    prBaseRepo: merged.prBaseRepo.trim(),
    prBaseBranch: merged.prBaseBranch.trim(),
    worktreeRoot: merged.worktreeRoot.trim(),
    setupCommand: merged.setupCommand.trim(),
    maxParallel: merged.maxParallel
  }
}

/** True when every field is at its zero value — a legacy (v10-behaviour) project. */
export function isLegacyWorkflow(w: Partial<WorkflowFields> | null | undefined): boolean {
  const f = buildWorkflowUpdate(w)
  return (Object.keys(EMPTY_WORKFLOW) as (keyof WorkflowFields)[]).every((k) => f[k] === EMPTY_WORKFLOW[k])
}

/** Clamp a lanes input to 1..16 (anything unparsable is 1). */
export function clampLanes(value: unknown): number {
  const n = typeof value === 'number' ? value : Number(value)
  if (!Number.isFinite(n)) return 1
  return Math.min(MAX_LANES, Math.max(1, Math.trunc(n)))
}

/** Default for the Run-all lanes control: the project's maxParallel, or 1. */
export function defaultLanes(w: Partial<WorkflowFields> | null | undefined): number {
  return clampLanes(workflowFields(w).maxParallel || 1)
}

/**
 * Whether the Run All lanes control shows. Only for a project that opted
 * into v11 workflow (a finish action, or more than one lane by default) on a
 * v11 daemon — a legacy project's toolbar is exactly the v10 toolbar.
 */
export function showLanesControl(
  w: Partial<WorkflowFields> | null | undefined,
  sessionsSupported: boolean
): boolean {
  if (!sessionsSupported) return false
  const f = workflowFields(w)
  return f.finishAction.trim() !== '' || f.maxParallel > 1
}

/**
 * The `parallel` value Run All sends: the chosen lanes while the control is
 * shown, otherwise 0 (the proto default — the v10 request, unset on the wire).
 */
export function runAllParallel(
  w: Partial<WorkflowFields> | null | undefined,
  sessionsSupported: boolean,
  lanes: unknown
): number {
  return showLanesControl(w, sessionsSupported) ? clampLanes(lanes) : 0
}

/**
 * Per-task "start": run the task ALONGSIDE the running agent (new session)
 * only when the project opted into a finish action and an agent is already
 * running. Legacy projects — and any old daemon — keep the v10 behaviour.
 */
export function shouldRunAlongside(
  w: Partial<WorkflowFields> | null | undefined,
  agentRunning: boolean,
  sessionsSupported: boolean
): boolean {
  return sessionsSupported && agentRunning && workflowFields(w).finishAction.trim() !== ''
}

/**
 * Whether the per-task start button shows. Legacy: only while no agent runs
 * (unchanged). Workflow projects on a v11 daemon: also while one runs, unless
 * this very task already has an agent on it.
 */
export function canStartTask(opts: {
  taskStatus: string
  agentRunning: boolean
  taskHasAgent: boolean
  workflow: Partial<WorkflowFields> | null | undefined
  sessionsSupported: boolean
}): boolean {
  if (opts.taskStatus !== 'ready') return false
  if (!opts.agentRunning) return true
  if (opts.taskHasAgent) return false
  return shouldRunAlongside(opts.workflow, true, opts.sessionsSupported)
}

// Add-project "Work repository (leave no trace)" preset: hide .watchfire via
// .git/info/exclude, finish with a PR, keep worktrees outside the checkout.
export const WORK_REPO_FINISH_ACTION = 'pr'
export const WORK_REPO_WORKTREE_ROOT = '~/.watchfire/worktrees'

export interface WorkRepoChoice {
  workRepo: boolean
  finishAction: string
  worktreeRoot: string
}

/**
 * Extra CreateProjectRequest fields for the wizard. Empty unless the work
 * repository box is ticked AND the daemon is v11 — a legacy create request is
 * byte-for-byte what it was before.
 */
export function createProjectExtras(
  choice: WorkRepoChoice,
  sessionsSupported: boolean
): { gitExclude?: boolean; workflow?: { finishAction: string; worktreeRoot: string } } {
  if (!sessionsSupported || !choice.workRepo) return {}
  return {
    gitExclude: true,
    workflow: {
      finishAction: choice.finishAction.trim(),
      worktreeRoot: choice.worktreeRoot.trim()
    }
  }
}
