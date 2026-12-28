import { useEffect } from 'react'
import { Plus } from 'lucide-react'
import { Button } from '../../components/ui/Button'
import { useAgentsStore } from '../../stores/agents-store'
import { useAppStore } from '../../stores/app-store'
import watchfireIcon from '../../assets/watchfire-icon.svg'

/** v12 — what someone sees who has no project yet. */
export function FirstRun() {
  const setView = useAppStore((s) => s.setView)
  const agents = useAgentsStore((s) => s.agents)
  const loaded = useAgentsStore((s) => s.loaded)
  const ensureLoaded = useAgentsStore((s) => s.ensureLoaded)
  useEffect(() => void ensureLoaded(), [ensureLoaded])
  const found = agents.filter((a) => a.available)

  return (
    <div className="flex-1 overflow-y-auto flex items-center justify-center p-8">
      <div className="max-w-md">
        <img src={watchfireIcon} alt="" className="w-12 h-12 mb-5" />
        <h2 className="font-heading text-2xl font-semibold leading-tight">Hand work to coding agents, and look at what comes back</h2>
        <ol className="mt-5 space-y-3 text-sm text-[var(--wf-text-secondary)] list-decimal pl-5">
          <li>Add a folder with a git repository.</li>
          <li>Say what work has to pass, such as your tests. Watchfire can find the commands.</li>
          <li>Write tasks. An agent does each one in its own copy, and it is merged once it passes.</li>
          <li>Results and questions arrive here, in the Inbox.</li>
        </ol>
        {loaded && (
          <p className="mt-5 text-sm">
            {found.length > 0
              ? `Found on this computer: ${found.map((a) => a.displayName).join(', ')}.`
              : 'No coding agent was found on this computer. Install one first, for example Claude Code or Codex.'}
          </p>
        )}
        <Button className="mt-6" onClick={() => setView('add-project')}>
          <Plus size={16} />
          Add a project
        </Button>
      </div>
    </div>
  )
}
