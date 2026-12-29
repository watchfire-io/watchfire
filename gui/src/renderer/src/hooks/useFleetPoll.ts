import { useFresh } from './useFresh'
import { useProjectsStore } from '../stores/projects-store'
import { useTasksStore } from '../stores/tasks-store'

/** Keeps every project's tasks and agent status fresh while mounted. */
export function useFleetPoll(): void {
  const idsKey = useProjectsStore((s) => s.projects.map((p) => p.projectId).join(','))
  const fetchAllAgentStatuses = useProjectsStore((s) => s.fetchAllAgentStatuses)
  const fetchTasks = useTasksStore((s) => s.fetchTasks)
  useFresh(
    () => Promise.all([...idsKey.split(',').map((id) => fetchTasks(id)), fetchAllAgentStatuses()]),
    { topics: ['tasks', 'sessions'], every: 5000 },
    idsKey !== ''
  )
}
