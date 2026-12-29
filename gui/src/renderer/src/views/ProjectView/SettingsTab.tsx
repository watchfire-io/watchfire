import { useState, useEffect, useRef, useCallback } from 'react'
import type { AgentInfo, Project } from '../../generated/watchfire_pb'
import { getProjectClient, getSettingsClient } from '../../lib/grpc-client'
import { Input } from '../../components/ui/Input'
import { Select, type SelectOption } from '../../components/ui/Select'
import { Button } from '../../components/ui/Button'
import { SettingsGroup, SettingsRow } from '../../components/ui/SettingsGroup'
import { Toggle } from '../../components/ui/Toggle'
import { Modal } from '../../components/ui/Modal'
import { useToast } from '../../components/ui/Toast'
import { useProjectsStore } from '../../stores/projects-store'
import { useAppStore } from '../../stores/app-store'
import { useAgentStore } from '../../stores/agent-store'
import { ChecksSettings } from '../../components/checks/ChecksSettings'
import { useChecksSupported, useSessionsSupported } from '../../stores/daemon-store'
import { useSettingsStore } from '../../stores/settings-store'
import { SANDBOX_HELP, projectSandboxChoice, projectSandboxOptions } from '../../lib/sandbox'
import { FINISH_AUTO_MERGE, daemonErrorText, finishSettings, projectFinishOptions, projectFinishValue } from '../../lib/finish-actions'
import {
  BRANCH_TEMPLATE_HINT,
  MAX_LANES,
  buildWorkflowUpdate,
  clampLanes,
  workflowFields,
  type WorkflowFields
} from '../../lib/workflow'

const PROJECT_COLORS = [
  { value: '#ef4444', name: 'Red' },
  { value: '#f97316', name: 'Orange' },
  { value: '#eab308', name: 'Yellow' },
  { value: '#22c55e', name: 'Green' },
  { value: '#14b8a6', name: 'Teal' },
  { value: '#06b6d4', name: 'Cyan' },
  { value: '#3b82f6', name: 'Blue' },
  { value: '#8b5cf6', name: 'Violet' },
  { value: '#a855f7', name: 'Purple' },
  { value: '#ec4899', name: 'Pink' }
]

interface Props {
  page: 'general' | 'checks' | 'finish'
  projectId: string
  project: Project
}

export function SettingsTab({ page, projectId, project }: Props) {
  const { toast } = useToast()
  const removeProject = useProjectsStore((s) => s.removeProject)
  const setView = useAppStore((s) => s.setView)
  const [showRemoveConfirm, setShowRemoveConfirm] = useState(false)
  const [name, setName] = useState(project.name)
  const [color, setColor] = useState(project.color || '#e07040')
  const [autoMerge, setAutoMerge] = useState(project.autoMerge)
  const [autoDelete, setAutoDelete] = useState(project.autoDeleteBranch)
  const [muted, setMuted] = useState(project.notifications?.muted ?? false)
  const [defaultAgent, setDefaultAgent] = useState(project.defaultAgent)
  const [sandbox, setSandbox] = useState(projectSandboxChoice(project.sandbox))
  const globalSandbox = useSettingsStore((s) => s.settings?.defaults?.defaultSandbox)
  const fetchSettings = useSettingsStore((s) => s.fetchSettings)
  const settingsLoaded = useSettingsStore((s) => s.settings !== null)
  useEffect(() => {
    if (!settingsLoaded) void fetchSettings()
  }, [settingsLoaded, fetchSettings])
  const [agents, setAgents] = useState<AgentInfo[]>([])
  const [agentsLoaded, setAgentsLoaded] = useState(false)
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  // v11 — workflow block. Kept as one local object because an update
  // REPLACES the project's whole block: every save sends all of it.
  const sessionsSupported = useSessionsSupported()
  const checksSupported = useChecksSupported()
  const [workflow, setWorkflow] = useState<WorkflowFields>(() => workflowFields(project.workflow))
  const workflowTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)
  // What the server block looked like when the form last synced from it (or
  // what we last sent). The form only re-syncs when the server block moves
  // away from this — so our own save echoing back never rewrites a field
  // the user is still typing in.
  const workflowSyncedRef = useRef<string>(JSON.stringify(buildWorkflowUpdate(project.workflow)))
  const workflowProjectRef = useRef<string>(projectId)
  useEffect(() => {
    const server = JSON.stringify(buildWorkflowUpdate(project.workflow))
    const projectChanged = workflowProjectRef.current !== projectId
    workflowProjectRef.current = projectId
    if (!projectChanged && server === workflowSyncedRef.current) return
    if (!projectChanged && workflowTimerRef.current) return // an edit is pending
    workflowSyncedRef.current = server
    setWorkflow(workflowFields(project.workflow))
  }, [project, projectId])
  useEffect(() => {
    return () => {
      if (workflowTimerRef.current) clearTimeout(workflowTimerRef.current)
    }
  }, [])

  useEffect(() => {
    setName(project.name)
    setColor(project.color || '#e07040')
    setAutoMerge(project.autoMerge)
    setAutoDelete(project.autoDeleteBranch)
    setMuted(project.notifications?.muted ?? false)
    setDefaultAgent(project.defaultAgent)
    setSandbox(projectSandboxChoice(project.sandbox))
  }, [project])

  useEffect(() => {
    let cancelled = false
    ;(async () => {
      try {
        const res = await getSettingsClient().listAgents({})
        if (!cancelled) {
          setAgents(res.agents)
          setAgentsLoaded(true)
        }
      } catch (err) {
        if (!cancelled) {
          setAgentsLoaded(true)
          toast('Failed to load agent list', 'error')
        }
      }
    })()
    return () => {
      cancelled = true
    }
  }, [toast])

  const agentOptions: SelectOption[] = agents.map((a) => ({
    value: a.name,
    label: a.available ? a.displayName : `${a.displayName} (not installed)`,
  }))
  const resolveSelectedAgent = (): string => {
    if (defaultAgent && agents.some((a) => a.name === defaultAgent)) return defaultAgent
    if (agents.some((a) => a.name === 'claude-code')) return 'claude-code'
    return agents[0]?.name ?? ''
  }
  const selectedAgent = resolveSelectedAgent()

  const fetchProjects = useProjectsStore((s) => s.fetchProjects)
  const updateProjectLocal = useProjectsStore((s) => s.updateProjectLocal)
  const agentStatus = useAgentStore((s) => s.statuses[projectId])
  const stopAgent = useAgentStore((s) => s.stopAgent)

  const save = useCallback(async (updates: Record<string, unknown>) => {
    updateProjectLocal(projectId, updates as Partial<Project>)
    try {
      const client = getProjectClient()
      await client.updateProject({ projectId, ...updates })
      await fetchProjects()
    } catch (err) {
      toast('Failed to save settings', 'error')
    }
  }, [projectId, fetchProjects, updateProjectLocal])

  const debouncedSave = (updates: Record<string, unknown>) => {
    if (timerRef.current) clearTimeout(timerRef.current)
    timerRef.current = setTimeout(() => save(updates), 500)
  }

  // Apply one workflow change: update the form, then save the COMPLETE block
  // (current values + the change). Text fields debounce; selects/toggles save
  // at once. Either way the payload is the full block, never a fragment.
  // `extra` goes in the same request: two could overwrite each other.
  const changeWorkflow = (patch: Partial<WorkflowFields>, immediate = false, extra: { autoMerge?: boolean } = {}) => {
    const next = { ...workflow, ...patch }
    setWorkflow(next)
    const send = async () => {
      workflowTimerRef.current = null
      const block = buildWorkflowUpdate(next)
      const previouslySynced = workflowSyncedRef.current
      workflowSyncedRef.current = JSON.stringify(block)
      try {
        await getProjectClient().updateProject({ projectId, workflow: block, ...extra })
        updateProjectLocal(projectId, { workflow: block, ...extra } as unknown as Partial<Project>)
        await fetchProjects()
      } catch (err) {
        // Not saved (e.g. the daemon rejected a value): say why, and keep
        // what the user typed so it can be corrected rather than wiped.
        workflowSyncedRef.current = previouslySynced
        toast(`Workflow not saved: ${daemonErrorText(err)}`, 'error')
      }
    }
    if (workflowTimerRef.current) clearTimeout(workflowTimerRef.current)
    if (immediate) {
      void send()
    } else {
      workflowTimerRef.current = setTimeout(() => void send(), 500)
    }
  }

  const finish = projectFinishValue(sessionsSupported ? workflow.finishAction : '', autoMerge)
  const setFinish = (value: string): void => {
    const next = finishSettings(value)
    const extra = next.autoMerge !== undefined ? { autoMerge: next.autoMerge } : {}
    if (next.autoMerge !== undefined) setAutoMerge(next.autoMerge)
    if (sessionsSupported && next.finishAction !== workflow.finishAction) {
      changeWorkflow({ finishAction: next.finishAction }, true, extra)
    } else if (next.autoMerge !== undefined) {
      void save(extra)
    }
  }
  // Before v11 a daemon only knows its merge switch.
  const finishOptions = projectFinishOptions().filter((o) => sessionsSupported || o.value === 'auto' || o.value === 'none')
  const pullRequests =
    ['pr', 'ask', 'push'].includes(finish) || workflow.prDraft || workflow.prBaseRepo !== '' || workflow.prBaseBranch !== '' || workflow.pushRemote !== ''

  const changeAgent = async (v: string): Promise<void> => {
    const prev = selectedAgent
    setDefaultAgent(v)
    await save({ defaultAgent: v })
    // A chat with the old agent is stopped, and starts again with the new
    // one. Tasks go on: stopping them halfway would lose work.
    if (v !== prev && agentStatus?.isRunning && agentStatus.mode === 'chat') {
      try {
        await stopAgent(projectId)
      } catch {
        toast('The chat could not be restarted with the new agent', 'error')
      }
    }
  }

  const workflowText = (
    key: 'baseRef' | 'branchTemplate' | 'pushRemote' | 'prBaseRepo' | 'prBaseBranch' | 'worktreeRoot' | 'setupCommand',
    label: string,
    placeholder: string,
    description?: string
  ) => (
    <SettingsRow label={label} htmlFor={`workflow-${key}`} description={description}>
      <Input
        id={`workflow-${key}`}
        className="w-72"
        value={workflow[key]}
        placeholder={placeholder}
        onChange={(e) => changeWorkflow({ [key]: e.target.value })}
      />
    </SettingsRow>
  )

  return (
    <div className="flex-1 overflow-y-auto p-6">
      <div className="max-w-2xl space-y-8">
        {page === 'general' && (
          <>
            <SettingsGroup title="Project">
              <SettingsRow label="Name" htmlFor="project-name">
                <Input
                  id="project-name"
                  className="w-72"
                  value={name}
                  onChange={(e) => {
                    setName(e.target.value)
                    debouncedSave({ name: e.target.value })
                  }}
                />
              </SettingsRow>
              <SettingsRow label="Color">
                <div role="radiogroup" aria-label="Color" className="flex items-center gap-2">
                  {PROJECT_COLORS.map((c) => (
                    <button
                      key={c.value}
                      type="button"
                      role="radio"
                      aria-checked={color === c.value}
                      aria-label={c.name}
                      title={c.name}
                      onClick={() => {
                        setColor(c.value)
                        void save({ color: c.value })
                      }}
                      className="w-5 h-5 rounded-full"
                      style={{
                        backgroundColor: c.value,
                        boxShadow: color === c.value ? `0 0 0 2px var(--wf-bg-secondary), 0 0 0 4px ${c.value}` : 'none'
                      }}
                    />
                  ))}
                </div>
              </SettingsRow>
              <SettingsRow label="Folder">
                <span className="font-mono text-xs text-[var(--wf-text-secondary)] break-all">{project.path}</span>
              </SettingsRow>
            </SettingsGroup>

            <SettingsGroup title="Agents">
              <SettingsRow label="Agent" htmlFor="project-agent" description="Runs this project's tasks, unless a task names another one.">
                <Select
                  id="project-agent"
                  disabled={!agentsLoaded || agentOptions.length === 0}
                  value={selectedAgent}
                  options={agentOptions.length > 0 ? agentOptions : [{ value: selectedAgent, label: defaultAgent || 'Loading' }]}
                  onChange={(v) => void changeAgent(v)}
                />
              </SettingsRow>
              <SettingsRow label="Sandbox" htmlFor="project-sandbox" description={`${SANDBOX_HELP} Agents that are running keep what they started with.`}>
                <Select
                  id="project-sandbox"
                  value={sandbox}
                  options={projectSandboxOptions(globalSandbox)}
                  onChange={(v) => {
                    setSandbox(v as typeof sandbox)
                    void save({ sandbox: v })
                  }}
                />
              </SettingsRow>
              {sessionsSupported && (
                <SettingsRow label="Tasks at the same time" htmlFor="workflow-max-parallel" description="How many agents Run All starts side by side.">
                  <Input
                    id="workflow-max-parallel"
                    type="number"
                    min={1}
                    max={MAX_LANES}
                    step={1}
                    className="w-20"
                    value={clampLanes(workflow.maxParallel || 1)}
                    onChange={(e) => changeWorkflow({ maxParallel: clampLanes(e.target.value) })}
                  />
                </SettingsRow>
              )}
              <SettingsRow label="Mute notifications" description="No notifications about this project.">
                <Toggle
                  ariaLabel="Mute notifications"
                  checked={muted}
                  onChange={(v) => {
                    setMuted(v)
                    void save({ notificationsMuted: v })
                  }}
                />
              </SettingsRow>
            </SettingsGroup>

            <SettingsGroup>
              <SettingsRow label="Remove from Watchfire" description="Your files, branches and tasks stay in the folder. You can add it again.">
                <Button variant="danger" size="sm" onClick={() => setShowRemoveConfirm(true)}>
                  Remove
                </Button>
              </SettingsRow>
            </SettingsGroup>
          </>
        )}

        {page === 'checks' &&
          (checksSupported ? (
            <ChecksSettings key={projectId} projectId={projectId} project={project} agentOptions={agentOptions} />
          ) : (
            <p className="text-sm text-[var(--wf-text-muted)]">Restart Watchfire to use checks: the daemon that is running is older than this app.</p>
          ))}

        {page === 'finish' && (
          <>
            <SettingsGroup title="When a task is finished" description="With checks, this happens once the work has passed them.">
              <SettingsRow label="Finished work" htmlFor="workflow-finish-action">
                <Select id="workflow-finish-action" value={finish} options={finishOptions} onChange={setFinish} />
              </SettingsRow>
              {finish === FINISH_AUTO_MERGE && (
                <SettingsRow label="Delete the branch once merged">
                  <Toggle
                    ariaLabel="Delete the branch once merged"
                    checked={autoDelete}
                    onChange={(v) => {
                      setAutoDelete(v)
                      void save({ autoDeleteBranch: v })
                    }}
                  />
                </SettingsRow>
              )}
            </SettingsGroup>

            {sessionsSupported && pullRequests && (
              <SettingsGroup title="Pull requests">
                <SettingsRow label="Open as draft">
                  <Toggle ariaLabel="Open as draft" checked={workflow.prDraft} onChange={(v) => changeWorkflow({ prDraft: v }, true)} />
                </SettingsRow>
                {workflowText('pushRemote', 'Push to', 'origin', 'The remote branches are pushed to.')}
                {workflowText('prBaseRepo', 'Repository', "The remote's own", 'owner/name, when you work on a fork.')}
                {workflowText('prBaseBranch', 'Into branch', 'The one work starts from')}
              </SettingsGroup>
            )}

            {sessionsSupported && (
              <SettingsGroup title="Branches and worktrees" description="Every task gets a branch, checked out in a folder of its own.">
                {workflowText('baseRef', 'Start from', 'The checked-out branch', 'A branch or commit, such as upstream/main.')}
                {workflowText('branchTemplate', 'Branch name', 'watchfire/{number}', BRANCH_TEMPLATE_HINT)}
                {workflowText('worktreeRoot', 'Folder for worktrees', '.watchfire/worktrees', 'Inside the project unless you name another place.')}
                {workflowText('setupCommand', 'Setup command', 'npm ci', 'Runs once in every new worktree, for example to install dependencies.')}
              </SettingsGroup>
            )}
          </>
        )}
      </div>

      <Modal
        open={showRemoveConfirm}
        onClose={() => setShowRemoveConfirm(false)}
        title="Remove Project"
        footer={
          <>
            <button
              className="px-3 py-1.5 text-sm rounded-[var(--wf-radius-md)] text-[var(--wf-text-secondary)] hover:bg-[var(--wf-bg-elevated)] transition-colors"
              onClick={() => setShowRemoveConfirm(false)}
            >
              Cancel
            </button>
            <button
              className="px-3 py-1.5 text-sm rounded-[var(--wf-radius-md)] bg-[var(--wf-error)] text-white hover:opacity-90 transition-colors"
              onClick={async () => {
                await removeProject(projectId)
                setShowRemoveConfirm(false)
                setView('home')
              }}
            >
              Remove
            </button>
          </>
        }
      >
        <p className="text-sm text-[var(--wf-text-secondary)]">
          This will remove <strong>{project.name}</strong> from Watchfire. No files will be deleted — you can re-add the project folder later.
        </p>
      </Modal>
    </div>
  )
}
