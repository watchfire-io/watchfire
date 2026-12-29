import { useCallback, useEffect, useState } from 'react'
import { ConnectError } from '@connectrpc/connect'
import { ArrowLeft, ArrowRight, Check } from 'lucide-react'
import { Button } from '../../components/ui/Button'
import { useAppStore } from '../../stores/app-store'
import { useProjectsStore } from '../../stores/projects-store'
import { globalSandboxOn, projectSandboxValue } from '../../lib/sandbox'
import { useAgentsStore } from '../../stores/agents-store'
import { useSettingsStore } from '../../stores/settings-store'
import { getProjectClient } from '../../lib/grpc-client'
import { useToast } from '../../components/ui/Toast'
import { useSessionsSupported } from '../../stores/daemon-store'
import {
  WORK_REPO_FINISH_ACTION,
  WORK_REPO_WORKTREE_ROOT,
  createProjectExtras
} from '../../lib/workflow'
import { StepProjectInfo } from './StepProjectInfo'
import { StepSandbox } from './StepSandbox'

export interface WizardData {
  path: string
  name: string
  defaultAgent: string
  /** Null until the user picks: the global setting is preselected. */
  sandbox: boolean | null
  // v11 — "Work repository (leave no trace)": hide .watchfire through
  // .git/info/exclude and start with a PR finish action + external worktrees.
  workRepo: boolean
  finishAction: string
  worktreeRoot: string
}

const STEPS = ['Project', 'Sandbox']

// Human message without the gRPC "ConnectError: [code]" framing.
function errorText(err: unknown): string {
  return err instanceof ConnectError ? err.rawMessage : String(err)
}

// Daemon-side sandbox preflight refusals (#17) carry this phrase — they are
// about the chosen folder, so they render inline on the folder-picker step.
function isPathDenial(msg: string): boolean {
  return msg.includes("sandbox blocks")
}

export function AddProjectWizard() {
  const [step, setStep] = useState(0)
  const [creating, setCreating] = useState(false)
  const [pathError, setPathError] = useState('')
  const setView = useAppStore((s) => s.setView)
  const selectProject = useAppStore((s) => s.selectProject)
  const fetchProjects = useProjectsStore((s) => s.fetchProjects)
  const { toast } = useToast()

  const [data, setData] = useState<WizardData>({
    path: '',
    name: '',
    defaultAgent: '',
    sandbox: null,
    workRepo: false,
    finishAction: WORK_REPO_FINISH_ACTION,
    worktreeRoot: WORK_REPO_WORKTREE_ROOT
  })
  const sessionsSupported = useSessionsSupported()

  const agents = useAgentsStore((s) => s.agents)
  const agentsLoaded = useAgentsStore((s) => s.loaded)
  const ensureAgents = useAgentsStore((s) => s.ensureLoaded)
  const settings = useSettingsStore((s) => s.settings)
  const fetchSettings = useSettingsStore((s) => s.fetchSettings)
  useEffect(() => {
    void ensureAgents()
    void fetchSettings()
  }, [ensureAgents, fetchSettings])
  const defaults = settings?.defaults
  const sandbox = data.sandbox ?? globalSandboxOn(defaults?.defaultSandbox)

  // The agent from the settings; without one, the only one there is.
  useEffect(() => {
    if (!agentsLoaded || !settings || data.defaultAgent !== '') return
    const wanted = settings.defaults?.defaultAgent ?? ''
    const installed = agents.filter((a) => a.available)
    const pick = agents.some((a) => a.name === wanted) ? wanted : installed.length === 1 ? installed[0].name : ''
    if (pick !== '') setData((d) => ({ ...d, defaultAgent: d.defaultAgent || pick }))
  }, [agentsLoaded, agents, settings, data.defaultAgent])

  const update = (partial: Partial<WizardData>) => setData((d) => ({ ...d, ...partial }))
  const canNext = data.path !== '' && settings !== null && (data.defaultAgent !== '' || (agentsLoaded && agents.length === 0))

  const importExistingProject = useCallback(async (path: string) => {
    setCreating(true)
    try {
      const client = getProjectClient()
      const project = await client.createProject({
        path,
        name: '',
        autoMerge: false,
        autoDeleteBranch: false,
        autoStartTasks: false,
        definition: ''
      })
      await fetchProjects()
      toast('Project added, with the settings it had', 'success')
      selectProject(project.projectId)
    } catch (err) {
      const msg = errorText(err)
      if (isPathDenial(msg)) {
        setPathError(msg)
      } else {
        toast(msg, 'error')
      }
      setCreating(false)
    }
  }, [fetchProjects, selectProject, toast])

  const handleFolderSelected = useCallback(async (path: string) => {
    setPathError('')
    const name = path.split(/[\\/]/).filter(Boolean).pop() ?? path
    // A name that came from the folder picked before goes with it.
    setData((d) => {
      const before = d.path.split(/[\\/]/).filter(Boolean).pop() ?? d.path
      return { ...d, path, name: d.name === '' || d.name === before ? name : d.name }
    })
    const exists = await window.watchfire.checkProjectExists(path)
    if (exists) {
      importExistingProject(path)
    }
  }, [importExistingProject])

  const handleCreate = async () => {
    setCreating(true)
    try {
      const client = getProjectClient()
      const project = await client.createProject({
        path: data.path,
        name: data.name,
        autoMerge: defaults?.autoMerge ?? true,
        autoDeleteBranch: defaults?.autoDeleteBranch ?? true,
        autoStartTasks: true,
        definition: '',
        defaultAgent: data.defaultAgent,
        sandbox: projectSandboxValue(sandbox, defaults?.defaultSandbox),
        // Empty unless the repository is shared, and the daemon is v11.
        ...createProjectExtras(data, sessionsSupported)
      })
      await fetchProjects()
      toast('Project added', 'success')
      selectProject(project.projectId)
    } catch (err) {
      const msg = errorText(err)
      if (isPathDenial(msg)) {
        // Folder problem — send the user back to the picker with the
        // message inline instead of a transient toast.
        setPathError(`${msg} Pick another folder, or go on and choose no sandbox.`)
        setStep(0)
      } else {
        toast(msg, 'error')
      }
    } finally {
      setCreating(false)
    }
  }

  return (
    <div className="flex-1 flex flex-col overflow-hidden">
      <div className="px-6 py-4 border-b border-[var(--wf-border)]">
        <div className="flex items-center gap-2 mb-3">
          <button
            type="button"
            aria-label="Cancel"
            onClick={() => setView('dashboard')}
            className="text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)] transition-colors"
          >
            <ArrowLeft size={18} />
          </button>
          <h2 className="font-heading text-lg font-semibold">Add a project</h2>
        </div>
        {/* Step indicator */}
        <div className="flex items-center gap-2">
          {STEPS.map((label, i) => (
            <div key={label} className="flex items-center gap-2">
              <div
                className={`flex items-center justify-center w-6 h-6 rounded-full text-xs font-medium transition-colors ${
                  i <= step
                    ? 'bg-fire-500 text-white'
                    : 'bg-[var(--wf-bg-elevated)] text-[var(--wf-text-muted)]'
                }`}
              >
                {i < step ? <Check size={12} /> : i + 1}
              </div>
              <span className={`text-xs ${i <= step ? 'text-[var(--wf-text-primary)]' : 'text-[var(--wf-text-muted)]'}`}>
                {label}
              </span>
              {i < STEPS.length - 1 && <div className="w-8 h-px bg-[var(--wf-border)]" />}
            </div>
          ))}
        </div>
      </div>

      <div className="flex-1 overflow-y-auto p-6">
        {step === 0 ? (
          <StepProjectInfo
            data={data}
            agents={agents}
            agentsLoaded={agentsLoaded}
            onChange={update}
            onFolderSelected={(path) => void handleFolderSelected(path)}
            pathError={pathError}
          />
        ) : (
          <StepSandbox on={sandbox} onChange={(on) => update({ sandbox: on })} />
        )}
      </div>

      <div className="flex items-center justify-between px-6 py-4 border-t border-[var(--wf-border)]">
        <Button variant="ghost" onClick={() => step > 0 ? setStep(step - 1) : setView('dashboard')}>
          <ArrowLeft size={14} />
          {step > 0 ? 'Back' : 'Cancel'}
        </Button>
        {step < STEPS.length - 1 ? (
          <Button onClick={() => setStep(step + 1)} disabled={!canNext}>
            Next
            <ArrowRight size={14} />
          </Button>
        ) : (
          <Button onClick={handleCreate} disabled={creating || !data.path}>
            {creating ? 'Adding…' : 'Add project'}
          </Button>
        )}
      </div>
    </div>
  )
}
