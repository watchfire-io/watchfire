import { useEffect } from 'react'
import { useProjectsStore } from '../stores/projects-store'
import { useTasksStore } from '../stores/tasks-store'

/** Keeps every project's tasks and agent status fresh while mounted. */
export function useFleetPoll(): void {
  const idsKey = useProjectsStore((s) => s.projects.map((p) => p.projectId).join(','))
  const fetchAllAgentStatuses = useProjectsStore((s) => s.fetchAllAgentStatuses)
  const fetchTasks = useTasksStore((s) => s.fetchTasks)
  useEffect(() => {
    const ids = idsKey ? idsKey.split(',') : []
    if (ids.length === 0) return
    const tick = (): void => {
      for (const id of ids) void fetchTasks(id)
      void fetchAllAgentStatuses()
    }
    tick()
    const interval = setInterval(tick, 5000)
    return () => clearInterval(interval)
  }, [idsKey, fetchTasks, fetchAllAgentStatuses])
}
