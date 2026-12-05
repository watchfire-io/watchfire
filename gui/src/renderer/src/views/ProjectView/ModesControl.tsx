import { useEffect, useRef, useState } from 'react'
import { Sparkles, ListTodo, Play, Square, ChevronDown } from 'lucide-react'
import { useProjectsStore } from '../../stores/projects-store'
import { useAgentStore } from '../../stores/agent-store'
import { Button } from '../../components/ui/Button'
import { useToast } from '../../components/ui/Toast'
import { cn } from '../../lib/utils'
import { useSessionsSupported } from '../../stores/daemon-store'
import { MAX_LANES, clampLanes, defaultLanes, runAllParallel, showLanesControl } from '../../lib/workflow'

// Wildfire is intentionally absent here: it keeps its dedicated, confirm-gated
// control (WildfireControl) because it is autonomous and spends tokens
// unattended. Since v10 Torch (task 0148) that control is rendered directly
// before this one in the Sessions tab toolbar, so Wildfire leads the mode cluster.
type Mode = 'generate-definition' | 'generate-tasks' | 'start-all'

const MODES: { mode: Mode; label: string; icon: typeof Sparkles; title: string }[] = [
  { mode: 'generate-definition', label: 'Generate', icon: Sparkles, title: 'Generate project definition from codebase' },
  { mode: 'generate-tasks', label: 'Plan', icon: ListTodo, title: 'Generate tasks from project definition' },
  { mode: 'start-all', label: 'Run All', icon: Play, title: 'Run all ready tasks sequentially' }
]

interface Props {
  projectId: string
  layout: 'row' | 'menu'
}

export function ModesControl({ projectId, layout }: Props) {
  const agentStatus = useProjectsStore((s) => s.agentStatuses[projectId])
  const fetchAgentStatus = useProjectsStore((s) => s.fetchAgentStatus)
  const startAgent = useAgentStore((s) => s.startAgent)
  const stopAgent = useAgentStore((s) => s.stopAgent)
  const { toast } = useToast()

  // v11 — Run-all lanes: how many ready tasks run at once. Defaults to the
  // project's maxParallel. The control only exists for a project that opted
  // into workflow (a finish action, or maxParallel > 1) on a v11 daemon; for
  // every other project the toolbar — and the Run All request — is v10's.
  const sessionsSupported = useSessionsSupported()
  const projectMaxParallel = useProjectsStore(
    (s) => s.projects.find((p) => p.projectId === projectId)?.workflow?.maxParallel ?? 0
  )
  const projectFinishAction = useProjectsStore(
    (s) => s.projects.find((p) => p.projectId === projectId)?.workflow?.finishAction ?? ''
  )
  const lanesWorkflow = { finishAction: projectFinishAction, maxParallel: projectMaxParallel }
  const lanesShown = showLanesControl(lanesWorkflow, sessionsSupported)
  const [lanes, setLanes] = useState(() => defaultLanes({ maxParallel: projectMaxParallel }))
  useEffect(() => {
    setLanes(defaultLanes({ maxParallel: projectMaxParallel }))
  }, [projectId, projectMaxParallel])

  const isRunning = !!agentStatus?.isRunning
  const activeMode = agentStatus?.mode
  const stopDisabled = !isRunning || activeMode === 'chat'

  // Mode switch: let the daemon's StartAgent do the atomic kill+restart
  // (manager.go:165-189). A previous client-side stopAgent → startAgent
  // pair caused a double-stop race: the daemon's StartAgent saw the
  // still-cleaning-up agent in m.agents, called Process.Stop() a second
  // time, and polled for up to 10 s — which timed out as "ConnectError:
  // timed out waiting for previous agent to stop" when the outgoing
  // agent's monitorProcess was running a slow merge/PR cleanup (any
  // task-bearing mode: start-all / wildfire-execute). Removing the
  // client-side stop lets cleanup run in parallel with the polling
  // inside StartAgent — same wall time, but no double-blocking and no
  // false-positive timeouts.
  const handleStart = async (mode: Mode) => {
    try {
      // parallel is 0 (unset on the wire) whenever the lanes control is hidden.
      const parallel = mode === 'start-all' ? runAllParallel(lanesWorkflow, sessionsSupported, lanes) : 0
      await startAgent(projectId, mode, parallel > 0 ? { parallel } : undefined)
      await fetchAgentStatus(projectId)
    } catch (err) {
      toast(String(err), 'error')
    }
  }

  const handleStop = async () => {
    try {
      await stopAgent(projectId)
      await fetchAgentStatus(projectId)
    } catch (err) {
      toast(String(err), 'error')
    }
  }

  if (layout === 'row') {
    return (
      <div className="flex items-center gap-1 flex-wrap">
        {MODES.map(({ mode, label, icon: Icon, title }) => {
          const button = (
            <Button
              key={mode}
              size="sm"
              variant={isRunning && activeMode === mode ? 'primary' : 'ghost'}
              onClick={() => handleStart(mode)}
              title={title}
            >
              <Icon size={12} />
              {label}
            </Button>
          )
          if (mode !== 'start-all' || !lanesShown) return button
          // v11 — the lanes count rides directly on Run All, as one group
          // that never wraps apart ("Run All ×2").
          return (
            <span key={mode} className="inline-flex items-center shrink-0 whitespace-nowrap">
              {button}
              <label
                className="inline-flex items-center text-[11px] text-[var(--wf-text-muted)] -ml-1"
                title="Lanes — how many ready tasks Run All runs at once (1 = one at a time)"
              >
                <span aria-hidden="true">×</span>
                <input
                  type="number"
                  min={1}
                  max={MAX_LANES}
                  step={1}
                  value={lanes}
                  onChange={(e) => setLanes(clampLanes(e.target.value))}
                  aria-label="Run All lanes"
                  className="w-8 px-0.5 py-0.5 text-xs text-center rounded-[var(--wf-radius-sm)] bg-transparent border border-transparent hover:border-[var(--wf-border)] text-[var(--wf-text-primary)] focus:outline-none focus:border-fire-500 transition-colors"
                />
              </label>
            </span>
          )
        })}
        <Button size="sm" variant="danger" onClick={handleStop} disabled={stopDisabled} title="Stop the running agent">
          <Square size={12} />
          Stop
        </Button>
      </div>
    )
  }

  return <ModesMenu isRunning={isRunning} activeMode={activeMode} onStart={handleStart} onStop={handleStop} stopDisabled={stopDisabled} />
}

interface MenuProps {
  isRunning: boolean
  activeMode?: string
  onStart: (mode: Mode) => void
  onStop: () => void
  stopDisabled: boolean
}

function ModesMenu({ isRunning, activeMode, onStart, onStop, stopDisabled }: MenuProps) {
  const [open, setOpen] = useState(false)
  const rootRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!open) return
    const onDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', onDown)
    return () => document.removeEventListener('mousedown', onDown)
  }, [open])

  // Active agent mode is visible at a glance: show Stop button when running a
  // non-chat mode; fall back to the Run dropdown when idle or in chat.
  const showStop = isRunning && activeMode && activeMode !== 'chat'

  if (showStop) {
    return (
      <Button size="sm" variant="danger" onClick={onStop} disabled={stopDisabled} title="Stop the running agent">
        <Square size={12} />
        Stop {activeMode ? `· ${activeMode}` : ''}
      </Button>
    )
  }

  return (
    <div ref={rootRef} className="relative">
      <Button size="sm" variant="ghost" onClick={() => setOpen((v) => !v)} title="Run an agent mode">
        <Play size={12} />
        Run
        <ChevronDown size={12} />
      </Button>
      {open && (
        <div
          className={cn(
            'absolute right-0 top-full mt-1 z-20 min-w-[180px]',
            'rounded-[var(--wf-radius-md)] border border-[var(--wf-border)] bg-[var(--wf-bg-secondary)] shadow-lg',
            'py-1'
          )}
        >
          {MODES.map(({ mode, label, icon: Icon, title }) => (
            <button
              key={mode}
              onClick={() => { setOpen(false); onStart(mode) }}
              title={title}
              className="flex items-center gap-2 w-full px-3 py-1.5 text-xs text-left text-[var(--wf-text-secondary)] hover:bg-[var(--wf-bg-elevated)] hover:text-[var(--wf-text-primary)] transition-colors"
            >
              <Icon size={12} />
              {label}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}
