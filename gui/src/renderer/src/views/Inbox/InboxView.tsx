import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { AlertTriangle, Check, CheckCheck, GitPullRequest, Home, MessageCircleQuestion, X } from 'lucide-react'
import type { InboxItem, Task } from '../../generated/watchfire_pb'
import { ReviewScreen } from '../../components/review/ReviewScreen'
import { Button } from '../../components/ui/Button'
import { useToast } from '../../components/ui/Toast'
import { dialogOpen } from '../../hooks/useDialog'
import { usePanelResize } from '../../hooks/usePanelResize'
import { daemonErrorText } from '../../lib/finish-actions'
import { relativeTime, timestampToMs } from '../../lib/relative-time'
import { inboxKey, inboxKindLabel, HOME_ROW, nextRow, sentence, stepSelection, whileAwayText } from '../../lib/review'
import { cn, formatTaskNumber } from '../../lib/utils'
import { useAppStore } from '../../stores/app-store'
import { useChecksSupported, useDaemonStore } from '../../stores/daemon-store'
import { useInboxStore } from '../../stores/inbox-store'
import { useProjectsStore } from '../../stores/projects-store'
import { useTasksStore } from '../../stores/tasks-store'
import { FirstRun } from './FirstRun'
import { Home as HomePage } from '../Home/Home'
import { InboxHome } from './InboxHome'

const NO_TASKS: Task[] = []
const REVIEWED_PAGE = 30
const AWAY_KEY = 'wf-inbox-left-at'
const AWAY_MS = 10 * 60 * 1000

// The last request handled; module scope, so coming back does not replay it.
let lastFocusId = 0

interface Props {
  /** Only this project's items, plus its reviewed results. */
  projectId?: string
}

interface Row {
  key: string
  projectId: string
  taskNumber: number
  item?: InboxItem
  title: string
  detail: string
  at: number | null
}

const itemRow = (it: InboxItem): Row => ({
  key: inboxKey(it),
  projectId: it.projectId,
  taskNumber: it.task?.taskNumber ?? 0,
  item: it,
  title: it.title,
  detail: it.detail,
  at: timestampToMs(it.at)
})

const taskRow = (projectId: string, t: Task): Row => ({
  key: `${projectId}/${t.taskNumber}`,
  projectId,
  taskNumber: t.taskNumber,
  title: t.title,
  detail: '',
  at: timestampToMs(t.completedAt)
})

/**
 * v12 — what waits for the user on the left, the picked result on the right.
 * Without a project this is Home: until a result is picked, the whole page is
 * about all projects.
 */
export function InboxView({ projectId }: Props) {
  const items = useInboxStore((s) => s.items)
  const recent = useInboxStore((s) => s.recent)
  const standing = useInboxStore((s) => s.projects)
  const loaded = useInboxStore((s) => s.loaded)
  const inboxError = useInboxStore((s) => s.error)
  const setReviewed = useInboxStore((s) => s.setReviewed)
  const supported = useChecksSupported()
  const daemonKnown = useDaemonStore((s) => s.apiLevel !== null)
  const projects = useProjectsStore((s) => s.projects)
  const projectsLoading = useProjectsStore((s) => s.loading)
  const projectTasks = useTasksStore((s) => (projectId ? (s.tasks[projectId] ?? NO_TASKS) : NO_TASKS))
  const requestFocus = useAppStore((s) => s.requestFocus)
  const focusRequest = useAppStore((s) => s.focusRequest)
  const homeRequest = useAppStore((s) => s.homeRequest)
  const { toast } = useToast()
  // A project opens on what waits; Home opens on the overview.
  const [selected, setSelected] = useState(projectId ? '' : HOME_ROW)
  const [reviewedLimit, setReviewedLimit] = useState(REVIEWED_PAGE)
  const { width, handleDragStart } = usePanelResize({
    storageKey: 'wf-inbox-list-width',
    defaultWidth: 340,
    minWidth: 240,
    maxWidth: 560,
    side: 'left'
  })

  const { needsYou, toReview } = useMemo(() => {
    const rows = items
      .filter((it) => !projectId || it.projectId === projectId)
      .map(itemRow)
    return { needsYou: rows.filter((r) => r.item?.needsYou), toReview: rows.filter((r) => !r.item?.needsYou) }
  }, [items, projectId])

  const reviewed = useMemo(() => {
    const keys = new Set([...needsYou, ...toReview].map((r) => r.key))
    if (!projectId) return recent.map(itemRow).filter((r) => !keys.has(r.key))
    const waiting = new Set([...needsYou, ...toReview].map((r) => r.taskNumber))
    return projectTasks
      .filter((t) => t.status === 'done' && !t.deletedAt && !waiting.has(t.taskNumber))
      .map((t) => taskRow(projectId, t))
      .sort((a, b) => (b.at ?? 0) - (a.at ?? 0))
  }, [projectId, projectTasks, recent, needsYou, toReview])

  const rows = useMemo(() => [...needsYou, ...toReview, ...reviewed.slice(0, reviewedLimit)], [needsYou, toReview, reviewed, reviewedLimit])

  // Asked for from elsewhere: a notification, the palette, the task list. It
  // may be a task that is in none of the lists.
  const [pinned, setPinned] = useState<Row | null>(null)
  const pinnedKey = useRef('')
  useEffect(() => {
    if (!focusRequest || !projectId || focusRequest.projectId !== projectId || focusRequest.id <= lastFocusId) return
    lastFocusId = focusRequest.id
    const n = focusRequest.taskNumber ?? 0
    if ((focusRequest.target !== 'review' && focusRequest.target !== 'task') || n === 0) return
    const key = `${projectId}/${n}`
    pinnedKey.current = key
    setPinned({ key, projectId, taskNumber: n, title: '', detail: '', at: null })
    setSelected(key)
  }, [focusRequest, projectId])

  // The overview is a row of its own above the results.
  const waiting = useMemo(() => [...needsYou, ...toReview].map((r) => r.key), [needsYou, toReview])
  const keys = useMemo(() => [HOME_ROW, ...rows.map((r) => r.key)], [rows])
  const before = useRef<string[]>([])
  useEffect(() => {
    const previous = before.current
    before.current = waiting
    // Until the Inbox has been read there is nothing to choose from.
    if (!loaded) return
    setSelected((cur) => (cur !== '' && cur === pinnedKey.current ? cur : nextRow(previous, waiting, keys, cur)))
  }, [keys, waiting, loaded])

  const pick = useCallback((key: string) => {
    pinnedKey.current = ''
    setPinned(null)
    setSelected(key)
  }, [])

  // Home in the sidebar leads back from an open result.
  useEffect(() => {
    if (!projectId) pick(HOME_ROW)
  }, [homeRequest, projectId, pick])

  const listRef = useRef<HTMLDivElement | null>(null)
  /** From the page to a result: the list is new, so focus has to follow. */
  const open = (key: string): void => {
    pick(key)
    requestAnimationFrame(() => {
      listRef.current?.querySelector<HTMLElement>(`[data-row="${CSS.escape(key)}"]`)?.focus()
    })
  }
  useEffect(() => {
    const onKey = (e: KeyboardEvent): void => {
      const el = e.target as HTMLElement | null
      if (dialogOpen() || e.metaKey || e.ctrlKey || e.altKey) return
      if (el && (el.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName))) return
      const inList = listRef.current?.contains(el) ?? false
      const down = e.key === 'j' || (inList && e.key === 'ArrowDown')
      const up = e.key === 'k' || (inList && e.key === 'ArrowUp')
      if (down || up) {
        e.preventDefault()
        const to = stepSelection(keys, selected, down ? 1 : -1)
        pick(to)
        const row = listRef.current?.querySelector<HTMLElement>(`[data-row="${CSS.escape(to)}"]`)
        row?.scrollIntoView({ block: 'nearest' })
        if (inList) row?.focus()
      } else if (e.key === 'Escape' && !projectId && selected !== HOME_ROW) {
        pick(HOME_ROW)
      } else if (e.key === 'e') {
        document.querySelector<HTMLElement>('[data-review-action="reviewed"], [data-review-action="dismiss"]')?.click()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [keys, selected, pick, projectId])

  const openSession = (r: Row): void =>
    requestFocus({ projectId: r.projectId, target: 'main', sessionId: r.item?.sessionId || undefined })

  const reviewAll = async (): Promise<void> => {
    const byProject = new Map<string, number[]>()
    for (const r of toReview) byProject.set(r.projectId, [...(byProject.get(r.projectId) ?? []), r.taskNumber])
    try {
      await Promise.all([...byProject].map(([id, numbers]) => setReviewed(id, numbers, true)))
      toast(`${toReview.length} reviewed`, 'success')
    } catch (err) {
      toast(daemonErrorText(err), 'error')
    }
  }

  if (!projectId && projects.length === 0 && !projectsLoading) return <FirstRun />
  if (projectId && daemonKnown && !supported) {
    return (
      <Centered title="Restart Watchfire to use the Inbox">
        The Watchfire daemon that is running is older than this app. Quit it from the menu bar and open the app again.
      </Centered>
    )
  }
  if (projectId && !loaded) {
    return <Centered title={inboxError ? 'The Inbox could not be read' : 'Loading'}>{inboxError}</Centered>
  }

  const current = rows.find((r) => r.key === selected) ?? (pinned?.key === selected ? pinned : undefined)
  const nameOf = (id: string): string => projects.find((p) => p.projectId === id)?.name ?? ''

  const busy = new Set(needsYou.filter((r) => r.item?.kind === 'agent').map((r) => r.projectId))

  if (!projectId && !current) {
    const rowOf = (r: Row) => <InboxRow key={r.key} row={r} showProject wide onPick={() => (r.item?.kind === 'agent' ? openSession(r) : open(r.key))} />
    return (
      <div className="flex-1 flex flex-col overflow-hidden min-h-0">
        <AwayNote items={items} />
        <HomePage
          needsYou={needsYou.map(rowOf)}
          toReview={toReview.map(rowOf)}
          onEarlier={reviewed.length > 0 ? () => open(reviewed[0].key) : undefined}
          onReviewAll={() => void reviewAll()}
          standing={standing}
          busy={busy}
          inboxNote={
            daemonKnown && !supported
              ? 'What waits for you cannot be shown: the Watchfire daemon that is running is older than this app. Quit it from the menu bar and open the app again.'
              : loaded
                ? undefined
                : inboxError
                  ? `What waits for you could not be read: ${inboxError}`
                  : 'Loading what waits for you…'
          }
        />
      </div>
    )
  }

  const overview = (
    <InboxHome
      project={standing.find((p) => p.projectId === projectId)}
      needsYou={needsYou.length}
      toReview={toReview.length}
      busy={busy}
      isNew={rows.length === 0}
    />
  )
  if (rows.length === 0 && !current) return overview

  const renderRow = (r: Row) => (
    <InboxRow key={r.key} row={r} selected={r.key === selected} showProject={!projectId} onPick={() => pick(r.key)} />
  )

  return (
    <div className="flex-1 flex flex-col overflow-hidden min-h-0">
      {!projectId && <AwayNote items={items} />}
      <div className="flex-1 flex overflow-hidden min-h-0">
        <div ref={listRef} style={{ width }} className="shrink-0 max-w-[42%] overflow-y-auto border-r border-[var(--wf-border)] px-2 py-3 space-y-4">
          <button
            type="button"
            data-row={HOME_ROW}
            aria-current={selected === HOME_ROW ? 'true' : undefined}
            onClick={() => pick(HOME_ROW)}
            className={cn(
              'w-full flex items-center gap-2 px-3 py-2 text-left text-sm rounded-[var(--wf-radius-md)] border border-transparent transition-colors',
              selected === HOME_ROW ? 'bg-fire-500/10 border-fire-500/30' : 'hover:bg-[var(--wf-bg-elevated)]'
            )}
          >
            <Home size={14} aria-hidden="true" className="shrink-0 text-[var(--wf-text-muted)]" />
            {projectId ? 'Overview' : 'Home'}
          </button>
          {needsYou.length > 0 && (
            <ListGroup title="Needs you" count={needsYou.length}>
              {needsYou.map(renderRow)}
            </ListGroup>
          )}
          {toReview.length > 0 && (
            <ListGroup
              title="To review"
              count={toReview.length}
              action={
                toReview.length > 1 ? (
                  <button
                    type="button"
                    onClick={() => void reviewAll()}
                    className="inline-flex items-center gap-1 text-xs text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]"
                  >
                    <CheckCheck size={12} /> Mark all reviewed
                  </button>
                ) : undefined
              }
            >
              {toReview.map(renderRow)}
            </ListGroup>
          )}
          {reviewed.length > 0 && (
            <ListGroup title="Earlier" count={reviewed.length}>
              {reviewed.slice(0, reviewedLimit).map(renderRow)}
              {reviewed.length > reviewedLimit && (
                <button
                  type="button"
                  onClick={() => setReviewedLimit((n) => n + REVIEWED_PAGE)}
                  className="px-3 py-1 text-xs text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]"
                >
                  Show more
                </button>
              )}
            </ListGroup>
          )}
        </div>
        <div onMouseDown={handleDragStart} title="Drag to resize" className="shrink-0 w-1 cursor-col-resize hover:bg-[var(--wf-accent,var(--wf-fire))]" />
        {current?.item?.kind === 'agent' ? (
          <AgentPane
            item={current.item}
            onOpen={() => openSession(current)}
          />
        ) : current ? (
          <ReviewScreen
            key={current.key}
            projectId={current.projectId}
            taskNumber={current.taskNumber}
            projectName={projectId ? undefined : nameOf(current.projectId)}
            onOpenProject={() => requestFocus({ projectId: current.projectId, target: 'main' })}
            onEditTask={() => requestFocus({ projectId: current.projectId, target: 'tasks', taskNumber: current.taskNumber })}
          />
        ) : (
          overview
        )}
      </div>
    </div>
  )
}

function ListGroup({ title, count, action, children }: { title: string; count: number; action?: React.ReactNode; children: React.ReactNode }) {
  return (
    <section aria-label={title}>
      <div className="flex items-center gap-2 px-3 mb-1">
        <h3 className="text-xs font-semibold text-[var(--wf-text-primary)]">{title}</h3>
        <span className="text-xs text-[var(--wf-text-muted)] tabular-nums">{count}</span>
        <div className="flex-1" />
        {action}
      </div>
      {children}
    </section>
  )
}

interface InboxRowProps {
  row: Row
  selected?: boolean
  showProject: boolean
  /** On Home, inside a box of its own. */
  wide?: boolean
  onPick: () => void
}

function InboxRow({ row, selected, showProject, wide, onPick }: InboxRowProps) {
  const it = row.item
  const Icon = !it || it.kind === 'review' || it.kind === 'recent' ? Check : it.kind === 'agent' ? MessageCircleQuestion : it.kind === 'finish' || it.kind === 'pull_request' ? GitPullRequest : AlertTriangle
  const bad = it && ['checks_failed', 'merge_failed', 'task_failed'].includes(it.kind)
  return (
    <button
      type="button"
      data-row={row.key}
      aria-current={selected ? 'true' : undefined}
      onClick={onPick}
      className={cn(
        'w-full text-left transition-colors',
        wide ? 'block px-4 py-2.5' : 'px-3 py-2 rounded-[var(--wf-radius-md)] border border-transparent',
        selected ? 'bg-fire-500/10 border-fire-500/30' : 'hover:bg-[var(--wf-bg-elevated)]'
      )}
    >
      <span className="flex items-start gap-2">
        <Icon
          size={14}
          aria-hidden="true"
          className={cn(
            'shrink-0 mt-[3px]',
            bad ? 'text-[var(--wf-error)]' : it?.needsYou ? 'text-[var(--wf-warning)]' : it && it.kind !== 'recent' ? 'text-[var(--wf-success)]' : 'text-[var(--wf-text-muted)]'
          )}
        />
        <span className={cn('flex-1 min-w-0 text-sm line-clamp-2', (!it || it.kind === 'recent') && 'text-[var(--wf-text-secondary)]')}>{row.title}</span>
        {row.at !== null && (
          <span className="shrink-0 mt-0.5 text-[11px] text-[var(--wf-text-muted)] tabular-nums">{relativeTime(row.at).replace(' ago', '')}</span>
        )}
      </span>
      <span className="flex items-center gap-2 pl-[22px] mt-0.5 text-xs text-[var(--wf-text-muted)] min-w-0">
        {showProject && it && (
          <span className="inline-flex items-center gap-1.5 shrink-0 max-w-[45%]">
            <span aria-hidden="true" className="w-2 h-2 rounded-full shrink-0" style={{ backgroundColor: it.projectColor || '#e07040' }} />
            <span className="truncate">{it.projectName}</span>
          </span>
        )}
        {row.taskNumber > 0 && <span className="font-mono shrink-0">{formatTaskNumber(row.taskNumber)}</span>}
        {it?.needsYou && <span className="truncate">{sentence(it.task?.failureReason || row.detail) || inboxKindLabel(it.kind)}</span>}
        {it && !it.needsYou && it.files > 0 && (
          <span className="tabular-nums">
            <span className="text-[var(--wf-diff-add-text)]">+{it.additions}</span>{' '}
            <span className="text-[var(--wf-diff-del-text)]">−{it.deletions}</span>
          </span>
        )}
      </span>
    </button>
  )
}

function AgentPane({ item, onOpen }: { item: InboxItem; onOpen: () => void }) {
  return (
    <div className="flex-1 min-w-0 overflow-y-auto px-5 py-3">
      <h2 className="font-heading text-lg font-semibold leading-snug">{item.title}</h2>
      <p className="mt-1 text-xs text-[var(--wf-text-muted)]">
        <span className="font-medium text-[var(--wf-warning)]">{inboxKindLabel(item.kind)}</span> · {item.projectName}
      </p>
      <p className="mt-4 text-sm whitespace-pre-wrap max-w-[75ch]">{item.detail}</p>
      <Button className="mt-4" size="sm" onClick={onOpen}>
        Open the session
      </Button>
    </div>
  )
}

function Centered({ title, children }: { title: string; children?: React.ReactNode }) {
  return (
    <div className="flex-1 flex items-center justify-center px-6">
      <div className="text-center max-w-sm">
        <h2 className="font-heading text-lg font-semibold">{title}</h2>
        {children && <p className="mt-1 text-sm text-[var(--wf-text-muted)]">{children}</p>}
      </div>
    </div>
  )
}

function readAway(): number {
  try {
    return Number(localStorage.getItem(AWAY_KEY)) || 0
  } catch {
    return 0
  }
}

/** What finished while nobody was looking at Watchfire. */
function AwayNote({ items }: { items: InboxItem[] }) {
  const [since, setSince] = useState(() => {
    const left = readAway()
    return left > 0 && Date.now() - left > AWAY_MS ? left : 0
  })
  useEffect(() => {
    const leave = (): void => {
      try {
        localStorage.setItem(AWAY_KEY, String(Date.now()))
      } catch {
        /* storage unavailable — ignore */
      }
    }
    const back = (): void => {
      const left = readAway()
      if (left > 0 && Date.now() - left > AWAY_MS) setSince(left)
    }
    window.addEventListener('blur', leave)
    window.addEventListener('pagehide', leave)
    window.addEventListener('focus', back)
    return () => {
      leave()
      window.removeEventListener('blur', leave)
      window.removeEventListener('pagehide', leave)
      window.removeEventListener('focus', back)
    }
  }, [])
  const text = since > 0 ? whileAwayText(items, since) : ''
  if (text === '') return null
  return (
    <div role="status" className="flex items-center gap-3 mx-4 mb-3 px-4 py-2.5 rounded-[var(--wf-radius-md)] bg-fire-500/10 text-sm">
      <span className="flex-1">
        While you were away, since {new Date(since).toLocaleString(undefined, { weekday: 'short', hour: '2-digit', minute: '2-digit' })}: {text}.
      </span>
      <button type="button" aria-label="Hide" onClick={() => setSince(0)} className="text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]">
        <X size={14} />
      </button>
    </div>
  )
}
