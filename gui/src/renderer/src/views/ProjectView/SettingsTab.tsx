import { useState, useEffect, useRef, useCallback } from 'react'
import type { AgentInfo, Project } from '../../generated/watchfire_pb'
import { getProjectClient, getSettingsClient } from '../../lib/grpc-client'
import { Input } from '../../components/ui/Input'
import { Select, type SelectOption } from '../../components/ui/Select'
import { Toggle } from '../../components/ui/Toggle'
import { Modal } from '../../components/ui/Modal'
import { useToast } from '../../components/ui/Toast'
import { useProjectsStore } from '../../stores/projects-store'
import { useAppStore } from '../../stores/app-store'
import { useAgentStore } from '../../stores/agent-store'
import { ChecksSettings } from '../../components/checks/ChecksSettings'
import { useChecksSupported, useSessionsSupported } from '../../stores/daemon-store'
import { useSettingsStore } from '../../stores/settings-store'
import { projectSandboxChoice, projectSandboxOptions } from '../../lib/sandbox'
import { daemonErrorText, workflowFinishOptions } from '../../lib/finish-actions'
import {
  BRANCH_TEMPLATE_HINT,
  MAX_LANES,
  buildWorkflowUpdate,
  clampLanes,
  workflowFields,
  type WorkflowFields
} from '../../lib/workflow'

const PROJECT_COLORS = [
  '#ef4444', '#f97316', '#eab308', '#22c55e', '#14b8a6',
  '#06b6d4', '#3b82f6', '#8b5cf6', '#a855f7', '#ec4899',
]

interface Props {
  projectId: string
  project: Project
}

export function SettingsTab({ projectId, project }: Props) {
  const { toast } = useToast()
  const removeProject = useProjectsStore((s) => s.removeProject)
  const setView = useAppStore((s) => s.setView)
  const [showRemoveConfirm, setShowRemoveConfirm] = useState(false)
  const [name, setName] = useState(project.name)
  const [color, setColor] = useState(project.color || '#e07040')
  const [autoMerge, setAutoMerge] = useState(project.autoMerge)
  const [autoDelete, setAutoDelete] = useState(project.autoDeleteBranch)
  const [autoStart, setAutoStart] = useState(project.autoStartTasks)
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
    setAutoStart(project.autoStartTasks)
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
  const changeWorkflow = (patch: Partial<WorkflowFields>, immediate = false) => {
    const next = { ...workflow, ...patch }
    setWorkflow(next)
    const send = async () => {
      workflowTimerRef.current = null
      const block = buildWorkflowUpdate(next)
      const previouslySynced = workflowSyncedRef.current
      workflowSyncedRef.current = JSON.stringify(block)
      try {
        await getProjectClient().updateProject({ projectId, workflow: block })
        updateProjectLocal(projectId, { workflow: block } as unknown as Partial<Project>)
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

  // v11 — a non-empty finish action takes over from the two auto-merge
  // toggles. Never true against a pre-v11 daemon (the block is then empty).
  const mergeOverridden = sessionsSupported && workflow.finishAction.trim() !== ''

  return (
    <div className="flex-1 overflow-y-auto p-6 max-w-lg space-y-6">
      <h3 className="font-heading font-semibold text-sm text-[var(--wf-text-muted)] uppercase tracking-wider">
        Project Settings
      </h3>

      <Input
        label="Project Name"
        value={name}
        onChange={(e) => { setName(e.target.value); debouncedSave({ name: e.target.value }) }}
      />

      <div className="flex flex-col gap-1.5">
        <label className="text-sm font-medium text-[var(--wf-text-secondary)]">Color</label>
        <div className="flex items-center gap-2 flex-wrap">
          {PROJECT_COLORS.map((c) => (
            <button
              key={c}
              type="button"
              onClick={() => { setColor(c); save({ color: c }) }}
              className="w-7 h-7 rounded-full cursor-pointer transition-transform hover:scale-110 focus:outline-none"
              style={{
                backgroundColor: c,
                boxShadow: color === c ? `0 0 0 2px var(--wf-bg), 0 0 0 4px ${c}` : 'none',
              }}
            />
          ))}
        </div>
      </div>

      {!agentsLoaded ? (
        <Select
          label="Agent"
          disabled
          value={selectedAgent || 'loading'}
          options={[{ value: selectedAgent || 'loading', label: defaultAgent || 'Loading…' }]}
          onChange={() => {}}
        />
      ) : agentOptions.length === 0 ? (
        <Select
          label="Agent"
          disabled
          value=""
          options={[]}
          onChange={() => {}}
          placeholder="No agents available"
        />
      ) : (
        <Select
          label="Agent"
          value={selectedAgent}
          options={agentOptions}
          onChange={async (v) => {
            const prev = selectedAgent
            setDefaultAgent(v)
            await save({ defaultAgent: v })
            // If a chat session is running with the old backend, stop it so
            // SessionTerminal's auto-start restarts the chat with the new backend.
            // Task/wildfire sessions are left alone — interrupting mid-task
            // would be destructive.
            if (v !== prev && agentStatus?.isRunning && agentStatus.mode === 'chat') {
              try {
                await stopAgent(projectId)
              } catch (err) {
                toast('Failed to restart chat with new agent', 'error')
              }
            }
          }}
        />
      )}

      <div>
        <Select
          label="Sandbox"
          id="project-sandbox"
          value={sandbox}
          options={projectSandboxOptions(globalSandbox)}
          onChange={(v) => {
            setSandbox(v as typeof sandbox)
            void save({ sandbox: v })
          }}
        />
        <p className="mt-1.5 text-xs text-[var(--wf-text-muted)]">
          Whether this project&apos;s agents run inside the OS sandbox. The global
          setting is in Settings → Defaults. Applies the next time an agent starts.
        </p>
      </div>

      <div className="space-y-4 pt-2">
        {/* v11 — a Workflow "When done" action overrides these two. They stay
            editable (they apply again if the workflow is reset to Legacy) but
            read as muted, each with a note saying why. */}
        <div>
          <div className={mergeOverridden ? 'opacity-50' : undefined}>
            <Toggle
              checked={autoMerge}
              onChange={(v) => { setAutoMerge(v); save({ autoMerge: v }) }}
              label="Auto-merge"
              description="Merge task branches when done"
            />
          </div>
          {mergeOverridden && (
            <p className="mt-1 ml-12 text-xs text-[var(--wf-text-muted)]">
              Overridden by Workflow → When done
            </p>
          )}
        </div>
        <div>
          <div className={mergeOverridden ? 'opacity-50' : undefined}>
            <Toggle
              checked={autoDelete}
              onChange={(v) => { setAutoDelete(v); save({ autoDeleteBranch: v }) }}
              label="Auto-delete branches"
              description="Remove worktree branches after merge"
            />
          </div>
          {mergeOverridden && (
            <p className="mt-1 ml-12 text-xs text-[var(--wf-text-muted)]">
              Overridden by Workflow → When done
            </p>
          )}
        </div>
        <Toggle
          checked={autoStart}
          onChange={(v) => { setAutoStart(v); save({ autoStartTasks: v }) }}
          label="Auto-start tasks"
          description="Chain to the next ready task automatically"
        />
        <Toggle
          checked={muted}
          onChange={(v) => { setMuted(v); save({ notificationsMuted: v }) }}
          label="Mute notifications for this project"
          description="Suppress task-failed and run-complete notifications globally for this project"
        />
      </div>

      {checksSupported && (
        <ChecksSettings key={projectId} projectId={projectId} project={project} agentOptions={agentOptions} />
      )}

      {/* v11 — Workflow. Hidden against a pre-v11 daemon. */}
      {sessionsSupported && (
        <div className="pt-4 border-t border-[var(--wf-border)] space-y-4">
          <h4 className="font-heading font-semibold text-sm text-[var(--wf-text-muted)] uppercase tracking-wider">
            Workflow
          </h4>

          <div>
            <Select
              label="When done"
              id="workflow-finish-action"
              value={workflow.finishAction}
              options={workflowFinishOptions()}
              onChange={(v) => changeWorkflow({ finishAction: v }, true)}
            />
            <p className="mt-1.5 text-xs text-[var(--wf-text-muted)]">
              What happens to a task's branch when its agent finishes. Anything
              other than Legacy overrides the Auto-merge and Auto-delete
              branches toggles above.
            </p>
          </div>

          <Toggle
            checked={workflow.prDraft}
            onChange={(v) => changeWorkflow({ prDraft: v }, true)}
            label="Open PRs as draft"
            description="Pull requests opened by a finish action start as drafts"
          />

          <Input
            label="Base ref"
            id="workflow-base-ref"
            value={workflow.baseRef}
            onChange={(e) => changeWorkflow({ baseRef: e.target.value })}
            placeholder="Current HEAD (e.g. upstream/main)"
          />

          <div>
            <Input
              label="Branch name template"
              id="workflow-branch-template"
              value={workflow.branchTemplate}
              onChange={(e) => changeWorkflow({ branchTemplate: e.target.value })}
              placeholder="watchfire/{number}"
            />
            <p className="mt-1.5 text-xs text-[var(--wf-text-muted)] font-mono">
              {BRANCH_TEMPLATE_HINT}
            </p>
          </div>

          <Input
            label="Push remote"
            id="workflow-push-remote"
            value={workflow.pushRemote}
            onChange={(e) => changeWorkflow({ pushRemote: e.target.value })}
            placeholder="origin"
          />

          <Input
            label="PR base repo"
            id="workflow-pr-base-repo"
            value={workflow.prBaseRepo}
            onChange={(e) => changeWorkflow({ prBaseRepo: e.target.value })}
            placeholder="owner/name (default: the push remote's repo)"
          />

          <Input
            label="PR base branch"
            id="workflow-pr-base-branch"
            value={workflow.prBaseBranch}
            onChange={(e) => changeWorkflow({ prBaseBranch: e.target.value })}
            placeholder="Derived from the base ref"
          />

          <Input
            label="Worktree root"
            id="workflow-worktree-root"
            value={workflow.worktreeRoot}
            onChange={(e) => changeWorkflow({ worktreeRoot: e.target.value })}
            placeholder="<project>/.watchfire/worktrees"
          />

          <Input
            label="Setup command"
            id="workflow-setup-command"
            value={workflow.setupCommand}
            onChange={(e) => changeWorkflow({ setupCommand: e.target.value })}
            placeholder="Run once in each new worktree, e.g. npm ci"
          />

          <div>
            <Input
              label="Max parallel"
              id="workflow-max-parallel"
              type="number"
              min={1}
              max={MAX_LANES}
              step={1}
              value={clampLanes(workflow.maxParallel || 1)}
              onChange={(e) => changeWorkflow({ maxParallel: clampLanes(e.target.value) })}
              className="w-24"
            />
            <p className="mt-1.5 text-xs text-[var(--wf-text-muted)]">
              Default number of Run All lanes (1 = one task at a time).
            </p>
          </div>
        </div>
      )}

      <div className="pt-4 border-t border-[var(--wf-border)]">
        <p className="text-xs text-[var(--wf-text-muted)]">
          Project path: <span className="font-mono">{project.path}</span>
        </p>
      </div>

      {/* Danger zone */}
      <div className="pt-4 border-t border-[var(--wf-error)]/30">
        <h4 className="text-sm font-semibold text-[var(--wf-error)] mb-2">Danger Zone</h4>
        <p className="text-xs text-[var(--wf-text-muted)] mb-3">
          Removing a project unregisters it from Watchfire. No files are deleted.
        </p>
        <button
          className="px-3 py-1.5 text-sm rounded-[var(--wf-radius-md)] border border-[var(--wf-error)] text-[var(--wf-error)] hover:bg-[var(--wf-error)] hover:text-white transition-colors"
          onClick={() => setShowRemoveConfirm(true)}
        >
          Remove Project
        </button>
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
                setView('dashboard')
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
