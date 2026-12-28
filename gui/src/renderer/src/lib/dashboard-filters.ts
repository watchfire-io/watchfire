import type { AgentStatus, Project, Task } from '../generated/watchfire_pb'

export type DashboardFilter = 'all' | 'working' | 'needs-attention' | 'idle' | 'has-ready'

export const DASHBOARD_FILTERS: DashboardFilter[] = [
  'all',
  'working',
  'needs-attention',
  'idle',
  'has-ready'
]

/** IDs of the projects with something in the Inbox that needs the user. */
export type Attention = ReadonlySet<string>

/** Project has at least one non-deleted task with `status === 'ready'`. */
export function hasReadyTask(tasks: Task[] | undefined): boolean {
  if (!tasks) return false
  return tasks.some((t) => t.status === 'ready' && !t.deletedAt)
}

/** Agent is currently running for the project (chat sessions still count as "running"). */
export function isProjectWorking(status: AgentStatus | undefined): boolean {
  return !!status?.isRunning
}

/** Project is neither working nor in a needs-attention state. */
export function isProjectIdle(needsYou: boolean, status: AgentStatus | undefined): boolean {
  return !isProjectWorking(status) && !needsYou
}

/**
 * Activity-sort priority. Lower number = higher priority.
 *   0 — needs attention (something in the Inbox needs the user)
 *   1 — working (agent currently running)
 *   2 — has ready tasks (and not working / not needs-attention)
 *   3 — idle / no tasks
 */
export type ActivityGroup = 0 | 1 | 2 | 3

export function projectActivityGroup(
  needsYou: boolean,
  tasks: Task[] | undefined,
  status: AgentStatus | undefined
): ActivityGroup {
  if (needsYou) return 0
  if (isProjectWorking(status)) return 1
  if (hasReadyTask(tasks)) return 2
  return 3
}

/**
 * Sort projects by activity group, breaking ties with the input array order
 * (stable). Returns a new array; the input is not mutated.
 */
export function sortProjectsByActivity(
  projects: Project[],
  tasksByProjectId: Record<string, Task[]>,
  agentStatuses: Record<string, AgentStatus>,
  attention: Attention
): Project[] {
  return projects
    .map((project, idx) => ({
      project,
      idx,
      group: projectActivityGroup(
        attention.has(project.projectId),
        tasksByProjectId[project.projectId],
        agentStatuses[project.projectId]
      )
    }))
    .sort((a, b) => a.group - b.group || a.idx - b.idx)
    .map((entry) => entry.project)
}

/** True when two project lists are in different ID order. */
export function projectOrderDiffers(a: Project[], b: Project[]): boolean {
  if (a.length !== b.length) return true
  for (let i = 0; i < a.length; i++) {
    if (a[i].projectId !== b[i].projectId) return true
  }
  return false
}

/** Whether a project matches the given dashboard filter. */
export function projectMatchesFilter(
  filter: DashboardFilter,
  needsYou: boolean,
  tasks: Task[] | undefined,
  status: AgentStatus | undefined
): boolean {
  switch (filter) {
    case 'all':
      return true
    case 'working':
      return isProjectWorking(status)
    case 'needs-attention':
      return needsYou
    case 'idle':
      return isProjectIdle(needsYou, status)
    case 'has-ready':
      return hasReadyTask(tasks)
  }
}

export interface DashboardCounts {
  all: number
  working: number
  'needs-attention': number
  idle: number
  'has-ready': number
}

/**
 * Per-filter project counts derived from a single pass over the project list.
 * Shared by the aggregate status bar (task 0036) and the filter chips (task
 * 0037) so the two surfaces never drift.
 */
export function dashboardCounts(
  projects: Project[],
  tasksByProjectId: Record<string, Task[]>,
  agentStatuses: Record<string, AgentStatus>,
  attention: Attention
): DashboardCounts {
  const counts: DashboardCounts = {
    all: projects.length,
    working: 0,
    'needs-attention': 0,
    idle: 0,
    'has-ready': 0
  }
  for (const project of projects) {
    const tasks = tasksByProjectId[project.projectId]
    const status = agentStatuses[project.projectId]
    if (isProjectWorking(status)) counts.working++
    const needsYou = attention.has(project.projectId)
    if (needsYou) counts['needs-attention']++
    if (isProjectIdle(needsYou, status)) counts.idle++
    if (hasReadyTask(tasks)) counts['has-ready']++
  }
  return counts
}

/** Filter projects in place, preserving input order. */
export function filterProjects(
  projects: Project[],
  filter: DashboardFilter,
  tasksByProjectId: Record<string, Task[]>,
  agentStatuses: Record<string, AgentStatus>,
  attention: Attention
): Project[] {
  if (filter === 'all') return projects
  return projects.filter((p) =>
    projectMatchesFilter(filter, attention.has(p.projectId), tasksByProjectId[p.projectId], agentStatuses[p.projectId])
  )
}
