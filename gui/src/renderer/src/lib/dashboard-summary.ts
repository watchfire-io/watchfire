// Dashboard summary line ("N working · N needs attention · N idle · N done
// today"). Pure counters, fed with data the dashboard already holds.
//
// v11 changed two things:
//  - "working" also covers a project whose only activity is an additional
//    session (the primary agent may be idle while a session runs); and
//  - "needs attention" is the number of ROWS the Needs attention panel shows
//    (agent issues, failed tasks, work waiting for a finish choice), so the
//    line and the panel can never disagree.

export interface SummaryCounts {
  working: number
  needsAttention: number
  idle: number
  doneToday: number
}

interface ProjectLike {
  projectId: string
}

interface StatusLike {
  isRunning?: boolean
}

interface SessionLike {
  projectId: string
  sessionId: string
  mode: string
  taskNumber: number
  isRunning: boolean
}

interface TaskLike {
  status: string
  success?: boolean
  updatedAt?: { seconds: bigint | number; nanos?: number }
}

interface AttentionLike {
  projectId: string
}

function startOfTodayMs(now: number): number {
  const d = new Date(now)
  d.setHours(0, 0, 0, 0)
  return d.getTime()
}

/** Project IDs with at least one running agent, primary or additional. */
export function workingProjectIds(
  projects: ProjectLike[],
  agentStatuses: Record<string, StatusLike | undefined>,
  sessions: SessionLike[] | undefined
): Set<string> {
  const out = new Set<string>()
  for (const p of projects) {
    // A running primary agent counts — chat included, as it always has.
    if (agentStatuses[p.projectId]?.isRunning) out.add(p.projectId)
  }
  const known = new Set(projects.map((p) => p.projectId))
  for (const s of sessions ?? []) {
    if (!s.isRunning || !known.has(s.projectId)) continue
    // Any additional session, or the primary agent doing non-chat work.
    if (s.sessionId !== '' || s.mode !== 'chat' || s.taskNumber > 0) out.add(s.projectId)
  }
  return out
}

/** True when the project has a running agent of any kind. */
export function isProjectWorkingWithSessions(
  projectId: string,
  status: StatusLike | undefined,
  sessions: SessionLike[] | undefined
): boolean {
  return workingProjectIds([{ projectId }], { [projectId]: status }, sessions).has(projectId)
}

export function summaryCounts(
  projects: ProjectLike[],
  tasksByProjectId: Record<string, TaskLike[] | undefined>,
  agentStatuses: Record<string, StatusLike | undefined>,
  sessions: SessionLike[] | undefined,
  attentionEntries: AttentionLike[],
  now: number = Date.now()
): SummaryCounts {
  const todayStart = startOfTodayMs(now)
  const working = workingProjectIds(projects, agentStatuses, sessions)
  const known = new Set(projects.map((p) => p.projectId))
  const rows = attentionEntries.filter((e) => known.has(e.projectId))
  const attentionProjects = new Set(rows.map((e) => e.projectId))

  let idle = 0
  let doneToday = 0
  for (const project of projects) {
    const id = project.projectId
    if (!working.has(id) && !attentionProjects.has(id)) idle++
    for (const task of tasksByProjectId[id] ?? []) {
      if (task.status !== 'done' || task.success !== true || !task.updatedAt) continue
      const ms = Number(task.updatedAt.seconds) * 1000 + Math.floor((task.updatedAt.nanos ?? 0) / 1e6)
      if (ms >= todayStart) doneToday++
    }
  }

  return { working: working.size, needsAttention: rows.length, idle, doneToday }
}
