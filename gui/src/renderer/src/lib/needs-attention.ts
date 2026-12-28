import type { AgentIssue, Project, Task } from '../generated/watchfire_pb'
import type { FocusRequestTarget } from '../stores/app-store'

// v8 Inferno — mission control. A single "needs me" entry aggregated across all
// projects for the home window's needs-attention surface. Two sources feed it:
//   - live agent issues (auth_required / rate_limited / input_required) from the daemon's issue
//     detector, streamed via AgentService.SubscribeAgentIssues; and
//   - TASK_FAILED state (an agent-reported failure, or a post-task auto-merge
//     failure) derived from the task list the dashboard already loads; and
//   - (v11) finished work whose finish action is still pending — the agent is
//     done and the branch/worktree waits for the user to pick what happens.
// Click-through opens/focuses the offending project's window and routes it to
// the relevant surface (`target` / `taskNumber`).

export type AttentionKind =
  | 'auth_required'
  | 'rate_limited'
  | 'input_required'
  | 'agent_issue'
  | 'task_failed'
  | 'merge_failed'
  | 'finish_pending'
  | 'pr_attention'

export interface AttentionEntry {
  // Stable key so React lists don't thrash and so identical re-renders dedupe.
  id: string
  projectId: string
  projectName: string
  kind: AttentionKind
  // Short human label for the kind, e.g. "Auth required".
  label: string
  // Secondary detail — the issue message or the failing task's title.
  detail: string
  // Present for task-derived entries so click-through can deep-link the task.
  taskNumber?: number
  // v11 — set on pull-request rows: the row also offers "Follow up".
  canFollowUp?: boolean
  // Where to route the project window on click. Agent issues surface in the
  // always-visible chat pane (the IssueBanner + Resume live there), so they
  // only need the window focused ('main'); failed tasks open the Tasks tab.
  target: FocusRequestTarget
}

/**
 * Non-deleted tasks in a "needs attention" terminal state: an agent-reported
 * failure (`status === 'done' && success === false`) or a v5.0 post-task
 * auto-merge failure (`mergeFailureReason` populated while `success` stays
 * true, because the agent's work is fine — only the merge failed). Mirrors
 * `dashboard-filters.hasFailedTask` but returns the tasks themselves so the
 * panel can deep-link each one.
 */
export function failedTasks(tasks: Task[] | undefined): Task[] {
  if (!tasks) return []
  return tasks.filter(
    (t) =>
      t.status === 'done' &&
      !t.deletedAt &&
      (t.success === false || (t.mergeFailureReason ?? '') !== '')
  )
}

/**
 * v11 — non-deleted tasks whose work is done and waiting for a finish choice
 * (`finishState === 'pending'`). Always empty against a pre-v11 daemon, which
 * never sets the field.
 */
export function pendingFinishTasks(tasks: Task[] | undefined): Task[] {
  if (!tasks) return []
  return tasks.filter((t) => !t.deletedAt && (t.finishState ?? '') === 'pending')
}

/**
 * v11 — non-deleted tasks whose open pull request needs the user: failing
 * checks or changes requested (`prNeedsAttention`, computed by the daemon).
 * Always empty for projects with no PRs and against a pre-v11 daemon.
 */
export function prAttentionTasks(tasks: Task[] | undefined): Task[] {
  if (!tasks) return []
  return tasks.filter((t) => !t.deletedAt && t.prNeedsAttention === true)
}

/** "Checks failing" / "Changes requested" / both — the PR row's label. */
export function prAttentionEntryLabel(task: { prChecks?: string; prReview?: string }): string {
  const parts: string[] = []
  if (task.prChecks === 'failing') parts.push('Checks failing')
  if (task.prReview === 'changes_requested') parts.push('Changes requested')
  if (parts.length === 0) return 'PR needs attention'
  return parts.length === 1 ? parts[0] : `${parts[0]} · ${parts[1].toLowerCase()}`
}

/** The v11 needs-attention predicate for a single task: failed OR waiting on a finish choice. */
export function taskNeedsAttention(task: Task): boolean {
  return (
    failedTasks([task]).length > 0 ||
    pendingFinishTasks([task]).length > 0 ||
    prAttentionTasks([task]).length > 0
  )
}

function issueKindLabel(issueType: string): { kind: AttentionKind; label: string } {
  switch (issueType) {
    case 'auth_required':
      return { kind: 'auth_required', label: 'Auth required' }
    case 'rate_limited':
      return { kind: 'rate_limited', label: 'Rate limited' }
    case 'input_required':
      // Claude Code is parked on an approval/question dialog (#58).
      return { kind: 'input_required', label: 'Waiting for your approval' }
    default:
      return { kind: 'agent_issue', label: 'Agent issue' }
  }
}

/**
 * Build the flat, ordered needs-attention list across all projects. Agent
 * issues come first (they block the agent right now), then failed tasks, then
 * (v11) work waiting for a finish choice, then (v11) pull requests with
 * failing checks or requested changes. A task that is both failed and
 * pending is listed once, as failed; a PR row is a separate concern (the
 * work is finished, the PR is not) and always gets its own row.
 * Within each group projects keep their input order so the surface is stable.
 */
export function buildAttentionEntries(
  projects: Project[],
  tasksByProjectId: Record<string, Task[]>,
  issuesByProjectId: Record<string, AgentIssue | null>
): AttentionEntry[] {
  const issueEntries: AttentionEntry[] = []
  const taskEntries: AttentionEntry[] = []
  const finishEntries: AttentionEntry[] = []
  const prEntries: AttentionEntry[] = []

  for (const project of projects) {
    const { projectId, name } = project
    const projectName = name || projectId

    const issue = issuesByProjectId[projectId]
    if (issue && issue.issueType !== '') {
      const { kind, label } = issueKindLabel(issue.issueType)
      issueEntries.push({
        id: `issue:${projectId}`,
        projectId,
        projectName,
        kind,
        label,
        detail: issue.message || 'Agent is paused',
        target: 'main'
      })
    }

    const failed = failedTasks(tasksByProjectId[projectId])
    const failedNumbers = new Set(failed.map((t) => t.taskNumber))
    for (const task of pendingFinishTasks(tasksByProjectId[projectId])) {
      if (failedNumbers.has(task.taskNumber)) continue
      finishEntries.push({
        id: `finish:${projectId}:${task.taskNumber}`,
        projectId,
        projectName,
        kind: 'finish_pending',
        label: 'Needs finish',
        detail: task.title || `Task #${task.taskNumber}`,
        taskNumber: task.taskNumber,
        target: 'tasks'
      })
    }

    for (const task of prAttentionTasks(tasksByProjectId[projectId])) {
      prEntries.push({
        id: `pr:${projectId}:${task.taskNumber}`,
        projectId,
        projectName,
        kind: 'pr_attention',
        canFollowUp: true,
        label: prAttentionEntryLabel(task),
        detail: task.title || `Task #${task.taskNumber}`,
        taskNumber: task.taskNumber,
        target: 'tasks'
      })
    }

    for (const task of failed) {
      const isCheckFailure = task.verifyState === 'failed'
      const isMergeFailure = task.success !== false && (task.mergeFailureReason ?? '') !== ''
      taskEntries.push({
        id: `task:${projectId}:${task.taskNumber}`,
        projectId,
        projectName,
        kind: isMergeFailure ? 'merge_failed' : 'task_failed',
        label: isCheckFailure ? 'Checks failed' : isMergeFailure ? 'Merge failed' : 'Task failed',
        detail: task.title || `Task #${task.taskNumber}`,
        taskNumber: task.taskNumber,
        target: 'tasks'
      })
    }
  }

  return [...issueEntries, ...taskEntries, ...finishEntries, ...prEntries]
}
