import { useEffect, useMemo, useRef, useState } from 'react'
import { useDialog } from '../hooks/useDialog'
import { filterPalette, type PaletteEntry } from '../lib/palette'
import { inboxKindLabel } from '../lib/review'
import { cn, formatTaskNumber } from '../lib/utils'
import { useAppStore } from '../stores/app-store'
import { useInboxStore } from '../stores/inbox-store'
import { useProjectsStore } from '../stores/projects-store'
import { useTasksStore } from '../stores/tasks-store'

interface Command extends PaletteEntry {
  run: () => void
}

/** v12 — ⌘K: go anywhere by typing. */
export function CommandPalette() {
  const [open, setOpen] = useState(false)
  useEffect(() => {
    const onKey = (e: KeyboardEvent): void => {
      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'k') {
        // In a terminal, Ctrl+K belongs to the shell.
        if (e.ctrlKey && !e.metaKey && (e.target as HTMLElement | null)?.closest('.xterm')) return
        e.preventDefault()
        e.stopPropagation()
        setOpen((o) => !o)
      }
    }
    const onOpen = (): void => setOpen(true)
    window.addEventListener('keydown', onKey, true)
    window.addEventListener('wf-open-palette', onOpen)
    return () => {
      window.removeEventListener('keydown', onKey, true)
      window.removeEventListener('wf-open-palette', onOpen)
    }
  }, [])
  return open ? <Palette onClose={() => setOpen(false)} /> : null
}

function Palette({ onClose }: { onClose: () => void }) {
  const ref = useDialog(true, onClose)
  const [query, setQuery] = useState('')
  const [at, setAt] = useState(0)
  const listRef = useRef<HTMLUListElement | null>(null)
  const scope = useAppStore((s) => s.windowScope)
  const view = useAppStore((s) => s.view)
  const selectedProjectId = useAppStore((s) => s.selectedProjectId)
  const setView = useAppStore((s) => s.setView)
  const selectProject = useAppStore((s) => s.selectProject)
  const requestFocus = useAppStore((s) => s.requestFocus)
  const projects = useProjectsStore((s) => s.projects)
  const tasksByProject = useTasksStore((s) => s.tasks)
  const inbox = useInboxStore((s) => s.items)

  const commands = useMemo((): Command[] => {
    const home = scope.kind === 'home'
    const projectId = scope.kind === 'project' ? scope.projectId : view === 'project' ? selectedProjectId : null
    const project = projects.find((p) => p.projectId === projectId)
    const out: Command[] = []
    if (project) {
      const go = (target: Parameters<typeof requestFocus>[0]['target']) => () => requestFocus({ projectId: project.projectId, target })
      out.push(
        { id: 'p:new', group: project.name, label: 'New task', keywords: 'create add', run: go('new-task') },
        { id: 'p:work', group: project.name, label: 'Work', keywords: 'sessions terminal agent chat', run: go('main') },
        { id: 'p:review', group: project.name, label: 'Review', keywords: 'results inbox', run: go('review') },
        { id: 'p:tasks', group: project.name, label: 'Tasks', keywords: 'plan', run: go('tasks') },
        { id: 'p:definition', group: project.name, label: 'Definition', keywords: 'plan describe', run: go('definition') },
        { id: 'p:insights', group: project.name, label: 'Project insights', keywords: 'numbers', run: go('insights') },
        { id: 'p:settings', group: project.name, label: 'Project settings', keywords: 'checks secrets worktrees', run: go('settings') }
      )
    }
    if (home) {
      out.push(
        { id: 'home', group: 'Go to', label: 'Home', keywords: 'projects dashboard activity', run: () => setView('home') },
        { id: 'inbox', group: 'Go to', label: 'Inbox', keywords: 'review results needs attention next', run: () => setView('inbox') },
        { id: 'sessions', group: 'Go to', label: 'Sessions', keywords: 'agents running working', run: () => setView('sessions') },
        { id: 'insights', group: 'Go to', label: 'Insights', keywords: 'numbers tokens lines export', run: () => setView('insights') },
        { id: 'add', group: 'Go to', label: 'Add a project', keywords: 'new folder', run: () => setView('add-project') }
      )
    } else {
      out.push({ id: 'home', group: 'Go to', label: 'Home', keywords: 'inbox all projects insights dashboard', run: () => void window.watchfire.openHomeWindow() })
    }
    out.push({ id: 'settings', group: 'Go to', label: 'App settings', keywords: 'preferences notifications agents', run: () => setView('settings') })
    for (const p of projects) {
      if (p.projectId === projectId) continue
      out.push({
        id: `project:${p.projectId}`,
        group: 'Projects',
        label: p.name,
        run: () => (home ? selectProject(p.projectId) : void window.watchfire.openProjectWindow(p.projectId))
      })
    }
    for (const it of inbox) {
      if (!it.task || (!home && it.projectId !== projectId)) continue
      const n = it.task.taskNumber
      out.push({
        id: `inbox:${it.projectId}:${n}`,
        group: 'Inbox',
        label: it.title,
        hint: `${formatTaskNumber(n)} · ${it.projectName} · ${inboxKindLabel(it.kind)}`,
        run: () => requestFocus({ projectId: it.projectId, target: 'review', taskNumber: n })
      })
    }
    const inInbox = new Set(out.map((c) => c.id))
    for (const t of projectId ? (tasksByProject[projectId] ?? []) : []) {
      if (t.deletedAt || inInbox.has(`inbox:${projectId}:${t.taskNumber}`)) continue
      out.push({
        id: `task:${t.taskNumber}`,
        group: 'Tasks',
        label: t.title,
        hint: formatTaskNumber(t.taskNumber),
        run: () =>
          requestFocus({ projectId: projectId ?? '', target: t.status === 'done' ? 'review' : 'tasks', taskNumber: t.taskNumber })
      })
    }
    return out
  }, [scope, view, selectedProjectId, projects, tasksByProject, inbox, requestFocus, setView, selectProject])

  const shown = useMemo(() => filterPalette(commands, query, query.trim() === '' ? 30 : 50), [commands, query])
  const current = Math.min(at, shown.length - 1)
  useEffect(() => {
    listRef.current?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' })
  }, [current, shown])

  const choose = (c: Command | undefined): void => {
    if (!c) return
    onClose()
    c.run()
  }

  return (
    <div className="fixed inset-0 z-[250] flex justify-center items-start pt-[12vh] px-4">
      <div className="absolute inset-0 bg-black/50" onClick={onClose} />
      <div
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label="Go to"
        tabIndex={-1}
        className="relative w-full max-w-xl max-h-[60vh] flex flex-col bg-[var(--wf-bg-secondary)] border border-[var(--wf-border)] rounded-[var(--wf-radius-lg)] shadow-wf-lg overflow-hidden"
      >
        <input
          autoFocus
          role="combobox"
          aria-expanded="true"
          aria-controls="palette-list"
          aria-activedescendant={shown[current] ? `palette-${current}` : undefined}
          aria-label="Go to a project, task or page"
          placeholder="Go to a project, task or page"
          value={query}
          onChange={(e) => {
            setQuery(e.target.value)
            setAt(0)
          }}
          onKeyDown={(e) => {
            if (e.key === 'ArrowDown') setAt(Math.min(shown.length - 1, current + 1))
            else if (e.key === 'ArrowUp') setAt(Math.max(0, current - 1))
            else if (e.key === 'Enter') choose(shown[current])
            else return
            e.preventDefault()
          }}
          className="px-4 py-3 text-base bg-transparent border-b border-[var(--wf-border)] outline-none placeholder:text-[var(--wf-text-muted)]"
        />
        <ul ref={listRef} id="palette-list" role="listbox" aria-label="Results" className="flex-1 overflow-y-auto py-1">
          {shown.map((c, i) => (
            <li
              key={c.id}
              id={`palette-${i}`}
              role="option"
              aria-selected={i === current}
              onMouseMove={() => i !== current && setAt(i)}
              onClick={() => choose(c)}
              className={cn('flex items-baseline gap-3 mx-1 px-3 py-1.5 rounded-[var(--wf-radius-md)] text-sm cursor-pointer', i === current && 'bg-fire-500/15')}
            >
              <span className="truncate">{c.label}</span>
              <span className="ml-auto shrink-0 max-w-[50%] truncate text-xs text-[var(--wf-text-muted)]">{c.hint ?? c.group}</span>
            </li>
          ))}
          {shown.length === 0 && <li className="px-4 py-3 text-sm text-[var(--wf-text-muted)]">Nothing matches “{query}”.</li>}
        </ul>
      </div>
    </div>
  )
}
