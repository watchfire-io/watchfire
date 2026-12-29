import { useState, useEffect } from 'react'
import { SlidePanel } from '../../../components/ui/SlidePanel'
import { Button } from '../../../components/ui/Button'
import { Input } from '../../../components/ui/Input'
import { MarkdownEditor } from '../../../components/ui/MarkdownEditor'
import { Select, type SelectOption } from '../../../components/ui/Select'
import { useTasksStore } from '../../../stores/tasks-store'
import { useProjectsStore } from '../../../stores/projects-store'
import { useAgentsStore } from '../../../stores/agents-store'
import { useSessionsSupported } from '../../../stores/daemon-store'
import { normalizeTaskFinish, showTaskFinishSelect, taskFinishOptions } from '../../../lib/finish-actions'
import { useToast } from '../../../components/ui/Toast'
import type { Task } from '../../../generated/watchfire_pb'
import { formatTaskNumber } from '../../../lib/utils'

interface Props {
  open: boolean
  onClose: () => void
  projectId: string
  task?: Task
}

export function TaskModal({ open, onClose, projectId, task }: Props) {
  const createTask = useTasksStore((s) => s.createTask)
  const updateTask = useTasksStore((s) => s.updateTask)
  const project = useProjectsStore((s) =>
    s.projects.find((p) => p.projectId === projectId)
  )
  const agents = useAgentsStore((s) => s.agents)
  const agentsLoaded = useAgentsStore((s) => s.loaded)
  const ensureAgentsLoaded = useAgentsStore((s) => s.ensureLoaded)
  const { toast } = useToast()

  const [title, setTitle] = useState('')
  const [prompt, setPrompt] = useState('')
  const [criteria, setCriteria] = useState('')
  const [status, setStatus] = useState<'draft' | 'ready' | 'done'>('draft')
  const [agent, setAgent] = useState('')
  // v11 — per-task finish action override; '' = project default.
  const [finish, setFinish] = useState('')
  const sessionsSupported = useSessionsSupported()
  const [saving, setSaving] = useState(false)

  const isEdit = !!task
  const isDone = task?.status === 'done'

  useEffect(() => {
    if (open) ensureAgentsLoaded()
  }, [open, ensureAgentsLoaded])

  useEffect(() => {
    if (open && task) {
      setTitle(task.title)
      setPrompt(task.prompt)
      setCriteria(task.acceptanceCriteria)
      setStatus(task.status === 'ready' || task.status === 'done' ? task.status : 'draft')
      setAgent(task.agent ?? '')
      setFinish(normalizeTaskFinish(task.finish))
    } else if (!open) {
      setTitle('')
      setPrompt('')
      setCriteria('')
      setStatus('draft')
      setAgent('')
      setFinish('')
    }
  }, [task?.taskNumber, open])

  const handleSave = async () => {
    if (!title.trim()) return
    setSaving(true)
    try {
      if (isEdit) {
        await updateTask(projectId, task.taskNumber, {
          title: title.trim(),
          prompt: prompt.trim(),
          acceptanceCriteria: criteria.trim(),
          // Left out when unchanged: saving a done task must not reopen it.
          ...(status !== task.status ? { status } : {}),
          agent,
          // Only when the user actually changed it — an override this select
          // does not know (hand-edited YAML) is never silently cleared.
          ...(sessionsSupported && finish !== normalizeTaskFinish(task.finish) ? { finish } : {})
        })
        toast('Task updated', 'success')
      } else {
        await createTask(projectId, title.trim(), prompt.trim(), {
          acceptanceCriteria: criteria.trim(),
          status,
          agent,
          ...(sessionsSupported ? { finish } : {})
        })
        toast('Task created', 'success')
      }
      onClose()
    } catch (err) {
      toast(String(err), 'error')
    } finally {
      setSaving(false)
    }
  }

  const projectDefault = (project?.defaultAgent ?? '').trim()
  const projectDefaultAgent = agents.find((a) => a.name === projectDefault)
  const projectDefaultLabel = projectDefaultAgent?.displayName || projectDefault || 'unspecified'
  const agentOptions: SelectOption[] = [
    { value: '', label: `Project default (${projectDefaultLabel})` },
    ...agents.map((a) => ({ value: a.name, label: a.displayName }))
  ]

  return (
    <SlidePanel
      open={open}
      onClose={onClose}
      title={isEdit ? `${formatTaskNumber(task.taskNumber)} · ${task.title}` : 'New Task'}
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>Cancel</Button>
          <Button onClick={handleSave} disabled={saving || !title.trim()}>
            {saving ? 'Saving...' : isEdit ? 'Update' : 'Create'}
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        <Input
          label="Title"
          value={title}
          onChange={(e) => setTitle(e.target.value)}
          placeholder="What needs to be done?"
          autoFocus
        />

        <div>
          <label className="block text-sm font-medium text-[var(--wf-text-secondary)] mb-1.5">
            Prompt
          </label>
          <MarkdownEditor
            value={prompt}
            onChange={setPrompt}
            placeholder="Detailed instructions for the AI agent..."
            minHeight={180}
            ariaLabel="Task prompt"
          />
        </div>

        <div>
          <label className="block text-sm font-medium text-[var(--wf-text-secondary)] mb-1.5">
            Acceptance Criteria
          </label>
          <MarkdownEditor
            value={criteria}
            onChange={setCriteria}
            placeholder="How will we know this task is done?"
            minHeight={140}
            ariaLabel="Task acceptance criteria"
          />
        </div>

        <div>
          <label className="block text-sm font-medium text-[var(--wf-text-secondary)] mb-1.5">
            Status
          </label>
          <div className="flex gap-3">
            {(isDone ? (['done', 'draft', 'ready'] as const) : (['draft', 'ready'] as const)).map((s) => (
              <label key={s} className="flex items-center gap-2 cursor-pointer">
                <input
                  type="radio"
                  name="status"
                  checked={status === s}
                  onChange={() => setStatus(s)}
                  className="accent-fire-500"
                />
                <span className="text-sm capitalize">{s === 'done' ? 'Done' : s === 'draft' ? 'Todo (Draft)' : 'Ready (In Dev)'}</span>
              </label>
            ))}
          </div>
        </div>

        <Select
          label="Agent"
          value={agent}
          options={agentOptions}
          onChange={setAgent}
          disabled={!agentsLoaded}
        />

        {/* v11 — only for a project with a finish action, or a task that
            already carries an override; otherwise the v10 form. */}
        {showTaskFinishSelect(project?.workflow?.finishAction, task?.finish, sessionsSupported) && (
          <Select
            label="When done"
            value={finish}
            options={taskFinishOptions(project?.workflow?.finishAction, project?.autoMerge ?? true)}
            onChange={setFinish}
          />
        )}
      </div>
    </SlidePanel>
  )
}
