import { useState, useRef, useEffect } from 'react'
import { Home, Search, Inbox, Bot, BarChart3, Plus, Settings, PanelLeftClose, PanelLeft, Wifi, WifiOff, Trash2, Bell, ExternalLink, PictureInPicture2 } from 'lucide-react'
import { useDigestStore } from '../stores/digest-store'
import { useNotificationsStore, type NotificationRecord } from '../stores/notifications-store'
import { DndContext, closestCenter, type DragEndEvent, PointerSensor, useSensor, useSensors } from '@dnd-kit/core'
import { SortableContext, verticalListSortingStrategy, useSortable } from '@dnd-kit/sortable'
import { CSS } from '@dnd-kit/utilities'
import { useAppStore } from '../stores/app-store'
import { useProjectsStore } from '../stores/projects-store'
import { StatusDot } from './StatusDot'
import { isAgentWorking } from '../lib/agent-utils'
import { useInboxStore } from '../stores/inbox-store'
import { useSessionsStore } from '../stores/sessions-store'
import { useSessionsSupported } from '../stores/daemon-store'
import { CountBadge } from './ui/Tabs'
import { cn } from '../lib/utils'
import { Modal } from './ui/Modal'
import watchfireIcon from '../assets/watchfire-icon.svg'

export function Sidebar() {
  const view = useAppStore((s) => s.view)
  const selectedProjectId = useAppStore((s) => s.selectedProjectId)
  const collapsed = useAppStore((s) => s.sidebarCollapsed)
  const connected = useAppStore((s) => s.connected)
  const setView = useAppStore((s) => s.setView)
  const selectProject = useAppStore((s) => s.selectProject)
  const toggleSidebar = useAppStore((s) => s.toggleSidebar)

  const projects = useProjectsStore((s) => s.projects)
  const agentStatuses = useProjectsStore((s) => s.agentStatuses)
  const reorderProjects = useProjectsStore((s) => s.reorderProjects)
  const removeProject = useProjectsStore((s) => s.removeProject)

  const inbox = useInboxStore((s) => s.items)
  const needsYou = inbox.filter((it) => it.needsYou).length
  const waiting = needsYou || inbox.length

  const sessionsSupported = useSessionsSupported()
  const running = useSessionsStore((s) => s.all.filter((x) => x.isRunning).length)

  const [contextMenu, setContextMenu] = useState<{ x: number; y: number; projectId: string; projectName: string } | null>(null)
  const [confirmRemove, setConfirmRemove] = useState<{ projectId: string; projectName: string } | null>(null)
  const [version, setVersion] = useState<string>('')
  const contextMenuRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    window.watchfire.getVersion().then(setVersion).catch(() => {})
  }, [])

  // Close context menu on outside click
  useEffect(() => {
    if (!contextMenu) return
    const handler = (e: MouseEvent) => {
      if (contextMenuRef.current && !contextMenuRef.current.contains(e.target as Node)) {
        setContextMenu(null)
      }
    }
    window.addEventListener('mousedown', handler)
    return () => window.removeEventListener('mousedown', handler)
  }, [contextMenu])

  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 5 } })
  )

  const handleDragEnd = (event: DragEndEvent) => {
    const { active, over } = event
    if (!over || active.id === over.id) return

    const ids = projects.map((p) => p.projectId)
    const oldIndex = ids.indexOf(String(active.id))
    const newIndex = ids.indexOf(String(over.id))
    if (oldIndex === -1 || newIndex === -1) return

    const newIds = [...ids]
    newIds.splice(oldIndex, 1)
    newIds.splice(newIndex, 0, String(active.id))
    reorderProjects(newIds)
  }

  return (
    <aside
      className={cn(
        'flex flex-col h-full bg-[var(--wf-bg-secondary)] border-r border-[var(--wf-border)] transition-all duration-200',
        collapsed ? 'w-14' : 'w-48'
      )}
    >
      {/* Banner / drag area */}
      <div className="titlebar-drag shrink-0">
        {/* Space for macOS traffic lights */}
        <div className="h-10" />
        {!collapsed ? (
          <div className="flex flex-col pb-3 titlebar-no-drag">
            <div className="flex items-center gap-2 px-4">
              <img src={watchfireIcon} alt="Watchfire" className="w-7 h-7 shrink-0" />
              <span className="font-heading font-semibold text-xl tracking-tight text-[var(--wf-text-primary)]">
                watchfire
              </span>
            </div>
            {version && (
              <span className="px-4 -mt-1 text-[10px] text-[var(--wf-text-muted)]">
                v{version}
              </span>
            )}
          </div>
        ) : (
          <div className="flex justify-center pb-3 titlebar-no-drag">
            <img src={watchfireIcon} alt="Watchfire" className="w-6 h-6" />
          </div>
        )}
      </div>

      {/* Nav items */}
      <nav className="flex-1 flex flex-col gap-0.5 px-2 py-1 overflow-y-auto">
        <SidebarItem
          icon={<Search size={16} />}
          label="Go to…"
          hint="⌘K"
          collapsed={collapsed}
          onClick={() => window.dispatchEvent(new Event('wf-open-palette'))}
        />
        <SidebarItem
          icon={<Home size={16} />}
          label="Home"
          active={view === 'home'}
          collapsed={collapsed}
          onClick={() => setView('home')}
        />
        <SidebarItem
          icon={<Inbox size={16} />}
          label="Inbox"
          active={view === 'inbox'}
          collapsed={collapsed}
          badge={
            <CountBadge
              count={waiting}
              urgent={needsYou > 0}
              title={needsYou > 0 ? `${needsYou} need you` : `${inbox.length} to review`}
            />
          }
          onClick={() => setView('inbox')}
        />
        <SidebarItem
          icon={<Bot size={16} />}
          label="Sessions"
          active={view === 'sessions'}
          collapsed={collapsed}
          badge={<CountBadge count={sessionsSupported ? running : 0} title={`${running} running`} />}
          onClick={() => setView('sessions')}
        />
        <SidebarItem
          icon={<BarChart3 size={16} />}
          label="Insights"
          active={view === 'insights'}
          collapsed={collapsed}
          onClick={() => setView('insights')}
        />

        {/* Project list */}
        {!collapsed && projects.length > 0 && (
          <div className="mt-3 mb-1 px-2">
            <span className="text-xs text-[var(--wf-text-muted)]">Your projects</span>
          </div>
        )}

        <DndContext sensors={sensors} collisionDetection={closestCenter} onDragEnd={handleDragEnd}>
          <SortableContext items={projects.map((p) => p.projectId)} strategy={verticalListSortingStrategy}>
            {projects.map((p) => {
              const agentStatus = agentStatuses[p.projectId]
              return (
                <SortableProjectItem
                  key={p.projectId}
                  id={p.projectId}
                  icon={<StatusDot color={p.color || '#e07040'} pulsing={isAgentWorking(agentStatus)} size="sm" />}
                  label={p.name}
                  active={view === 'project' && selectedProjectId === p.projectId}
                  collapsed={collapsed}
                  onClick={(e) => {
                    // Cmd/Ctrl-click opens the project in its own window;
                    // plain click navigates in-window (v8 Inferno).
                    if (e.metaKey || e.ctrlKey) {
                      window.watchfire.openProjectWindow(p.projectId)
                    } else {
                      selectProject(p.projectId)
                    }
                  }}
                  onContextMenu={(e) => {
                    e.preventDefault()
                    setContextMenu({ x: e.clientX, y: e.clientY, projectId: p.projectId, projectName: p.name })
                  }}
                />
              )
            })}
          </SortableContext>
        </DndContext>

        <SidebarItem
          icon={<Plus size={16} />}
          label="Add Project"
          active={view === 'add-project'}
          collapsed={collapsed}
          onClick={() => setView('add-project')}
        />
      </nav>

      {/* Footer */}
      <div className="flex flex-col gap-0.5 px-2 py-2 border-t border-[var(--wf-border)]">
        <NotificationCenterButton collapsed={collapsed} />
        <SidebarItem
          icon={<PictureInPicture2 size={16} />}
          label="Mini Monitor"
          collapsed={collapsed}
          onClick={() => window.watchfire.openMonitorWindow()}
        />
        <SidebarItem
          icon={<Settings size={16} />}
          label="Settings"
          active={view === 'settings'}
          collapsed={collapsed}
          onClick={() => setView('settings')}
        />

        <div className="flex items-center justify-between px-2 py-1">
          {!collapsed && (
            <span className="flex items-center gap-1.5 text-[11px] text-[var(--wf-text-muted)]">
              {connected ? (
                <>
                  <Wifi size={11} className="text-[var(--wf-success)] shrink-0" />
                  Connected
                </>
              ) : (
                <>
                  <WifiOff size={11} className="text-[var(--wf-error)] shrink-0" />
                  Disconnected
                </>
              )}
            </span>
          )}
          <button
            onClick={toggleSidebar}
            aria-label={collapsed ? 'Widen the sidebar' : 'Narrow the sidebar'}
            title={collapsed ? 'Widen the sidebar' : 'Narrow the sidebar'}
            className="p-1 text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)] transition-colors"
          >
            {collapsed ? <PanelLeft size={14} /> : <PanelLeftClose size={14} />}
          </button>
        </div>
      </div>
      {/* Context menu */}
      {contextMenu && (
        <div
          ref={contextMenuRef}
          className="fixed z-[300] min-w-[160px] bg-[var(--wf-bg-elevated)] border border-[var(--wf-border)] rounded-[var(--wf-radius-md)] shadow-wf-lg py-1"
          style={{ left: contextMenu.x, top: contextMenu.y }}
        >
          <button
            className="flex items-center gap-2 w-full px-3 py-1.5 text-sm text-[var(--wf-text-secondary)] hover:bg-[var(--wf-bg-secondary)] hover:text-[var(--wf-text-primary)] transition-colors"
            onClick={() => {
              window.watchfire.openProjectWindow(contextMenu.projectId)
              setContextMenu(null)
            }}
          >
            <ExternalLink size={14} />
            Open in New Window
          </button>
          <button
            className="flex items-center gap-2 w-full px-3 py-1.5 text-sm text-[var(--wf-error)] hover:bg-[var(--wf-bg-secondary)] transition-colors"
            onClick={() => {
              setConfirmRemove({ projectId: contextMenu.projectId, projectName: contextMenu.projectName })
              setContextMenu(null)
            }}
          >
            <Trash2 size={14} />
            Remove Project
          </button>
        </div>
      )}

      {/* Remove confirmation modal */}
      <Modal
        open={!!confirmRemove}
        onClose={() => setConfirmRemove(null)}
        title="Remove Project"
        footer={
          <>
            <button
              className="px-3 py-1.5 text-sm rounded-[var(--wf-radius-md)] text-[var(--wf-text-secondary)] hover:bg-[var(--wf-bg-elevated)] transition-colors"
              onClick={() => setConfirmRemove(null)}
            >
              Cancel
            </button>
            <button
              className="px-3 py-1.5 text-sm rounded-[var(--wf-radius-md)] bg-[var(--wf-error)] text-white hover:opacity-90 transition-colors"
              onClick={async () => {
                if (confirmRemove) {
                  await removeProject(confirmRemove.projectId)
                  setConfirmRemove(null)
                  setView('home')
                }
              }}
            >
              Remove
            </button>
          </>
        }
      >
        <p className="text-sm text-[var(--wf-text-secondary)]">
          This will remove <strong>{confirmRemove?.projectName}</strong> from Watchfire. No files will be deleted — you can re-add the project folder later.
        </p>
      </Modal>
    </aside>
  )
}

interface SidebarItemProps {
  icon: React.ReactNode
  label: string
  active?: boolean
  collapsed?: boolean
  badge?: React.ReactNode
  hint?: string
  onClick: (e: React.MouseEvent) => void
}

function SidebarItem({ icon, label, active, collapsed, badge, hint, onClick }: SidebarItemProps) {
  return (
    <button
      onClick={onClick}
      title={collapsed ? label : undefined}
      aria-label={collapsed ? label : undefined}
      aria-current={active ? 'page' : undefined}
      className={cn(
        'relative flex items-center gap-2 px-2.5 py-1.5 rounded-[var(--wf-radius-md)] text-sm transition-colors w-full text-left',
        active
          ? 'bg-[var(--wf-bg-elevated)] text-[var(--wf-fire)]'
          : 'text-[var(--wf-text-secondary)] hover:bg-[var(--wf-bg-elevated)] hover:text-[var(--wf-text-primary)]',
        collapsed && 'justify-center px-0'
      )}
    >
      <span className="shrink-0 flex items-center justify-center w-4 h-4">{icon}</span>
      {!collapsed && <span className="truncate text-sm">{label}</span>}
      {!collapsed && hint && <span className="ml-auto text-xs text-[var(--wf-text-muted)]">{hint}</span>}
      {badge && <span className={collapsed ? 'absolute -top-0.5 right-0 scale-75' : 'ml-auto'}>{badge}</span>}
    </button>
  )
}

// NotificationCenterButton renders a bell icon that opens a small dropdown
// listing recent live notifications + recent weekly digests. v6.0 Ember
// surfaces saved digests here so a user who missed the OS toast can still
// re-open the most recent week's summary in one click.
function NotificationCenterButton({ collapsed }: { collapsed: boolean }) {
  const [open, setOpen] = useState(false)
  const recent = useNotificationsStore((s) => s.recent)
  const markRead = useNotificationsStore((s) => s.markRead)
  const markAllRead = useNotificationsStore((s) => s.markAllRead)
  const digestList = useDigestStore((s) => s.list)
  const refreshDigests = useDigestStore((s) => s.refreshList)
  const openDigest = useDigestStore((s) => s.open)
  const ref = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!open) return
    void refreshDigests()
    const handler = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false)
    }
    window.addEventListener('mousedown', handler)
    return () => window.removeEventListener('mousedown', handler)
  }, [open, refreshDigests])

  const total = recent.length + digestList.length
  // The badge counts unread live notifications only (#49) — digests are a
  // browsable archive, not pending items, and counting them meant the badge
  // could never be cleared.
  const unread = recent.filter((n) => !n.read).length

  // Click-through routing (#49). Mirrors the OS-toast click path in
  // App.tsx/ipc.ts: WEEKLY_DIGEST opens the most recent saved digest;
  // project events open (or focus) the project's own window routed to its
  // Review tab via the main-process window registry, which works from the
  // home window and any project window alike.
  const activateNotification = (n: NotificationRecord): void => {
    markRead(n.id)
    setOpen(false)
    if (n.kind === 'WEEKLY_DIGEST') {
      void refreshDigests().then(() => {
        const latest = useDigestStore.getState().list[0]
        if (latest) void openDigest(latest)
      })
      return
    }
    if (n.projectId) {
      void window.watchfire.focusProjectWindow(n.projectId, 'review', n.taskNumber || undefined)
    }
  }

  return (
    <div className="relative" ref={ref}>
      <button
        onClick={() => setOpen((v) => !v)}
        title={collapsed ? 'Notifications' : undefined}
        aria-label={unread > 0 ? `Notifications, ${unread} unread` : 'Notifications'}
        aria-expanded={open}
        className={cn(
          'flex items-center gap-2 px-2.5 py-1.5 rounded-[var(--wf-radius-md)] text-sm transition-colors w-full text-left',
          'text-[var(--wf-text-secondary)] hover:bg-[var(--wf-bg-elevated)] hover:text-[var(--wf-text-primary)]',
          collapsed && 'justify-center px-0'
        )}
      >
        <span className="shrink-0 relative flex items-center justify-center w-4 h-4">
          <Bell size={16} />
          {unread > 0 && (
            <span className="absolute -top-1 -right-1 inline-flex items-center justify-center min-w-[14px] h-[14px] px-1 text-[9px] rounded-full bg-fire-500 text-white">
              {unread > 9 ? '9+' : unread}
            </span>
          )}
        </span>
        {!collapsed && <span className="truncate text-sm">Notifications</span>}
      </button>
      {open && (
        <div className="absolute bottom-full left-0 mb-2 z-[150] w-72 max-h-80 overflow-y-auto bg-[var(--wf-bg-elevated)] border border-[var(--wf-border)] rounded-[var(--wf-radius-md)] shadow-wf-lg p-2 space-y-2">
          {digestList.length > 0 && (
            <div>
              <div className="text-[10px] font-semibold uppercase text-[var(--wf-text-muted)] px-1 mb-1">
                Digests
              </div>
              <ul className="space-y-0.5">
                {digestList.slice(0, 4).map((date) => (
                  <li key={date}>
                    <button
                      onClick={() => {
                        void openDigest(date)
                        setOpen(false)
                      }}
                      className="w-full text-left px-2 py-1 rounded text-xs text-[var(--wf-text-secondary)] hover:bg-[var(--wf-bg-primary)] hover:text-[var(--wf-text-primary)]"
                    >
                      📊 Weekly digest · {date}
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}
          {recent.length > 0 && (
            <div>
              <div className="flex items-center justify-between px-1 mb-1">
                <div className="text-[10px] font-semibold uppercase text-[var(--wf-text-muted)]">
                  Recent
                </div>
                {unread > 0 && (
                  <button
                    onClick={() => markAllRead()}
                    className="text-[10px] text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)] transition-colors"
                  >
                    Mark all read
                  </button>
                )}
              </div>
              <ul className="space-y-0.5">
                {recent.slice(0, 8).map((n) => (
                  <li key={n.id}>
                    <button
                      onClick={() => activateNotification(n)}
                      className={cn(
                        'w-full text-left px-2 py-1 rounded text-xs transition-colors',
                        'hover:bg-[var(--wf-bg-primary)]',
                        n.read ? 'opacity-60' : ''
                      )}
                    >
                      <div className="flex items-center gap-1.5 min-w-0">
                        {!n.read && (
                          <span className="shrink-0 w-1.5 h-1.5 rounded-full bg-fire-500" />
                        )}
                        <span className="font-medium text-[var(--wf-text-primary)] truncate">
                          {n.title || n.kind}
                        </span>
                      </div>
                      {n.body && (
                        <div className="truncate text-[var(--wf-text-muted)]">{n.body}</div>
                      )}
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}
          {total === 0 && (
            <div className="text-xs text-[var(--wf-text-muted)] px-2 py-3 text-center">
              Nothing here yet.
            </div>
          )}
        </div>
      )}
    </div>
  )
}

interface SortableProjectItemProps extends SidebarItemProps {
  id: string
  onContextMenu?: (e: React.MouseEvent) => void
}

function SortableProjectItem({ id, icon, label, active, collapsed, onClick, onContextMenu }: SortableProjectItemProps) {
  const { attributes, listeners, setNodeRef, transform, transition, isDragging } = useSortable({ id })

  const style = {
    transform: CSS.Transform.toString(transform),
    transition,
    opacity: isDragging ? 0.5 : 1,
  }

  return (
    <div ref={setNodeRef} style={style} {...attributes} {...listeners} role={undefined} tabIndex={-1} onContextMenu={onContextMenu}>
      <SidebarItem
        icon={icon}
        label={label}
        active={active}
        collapsed={collapsed}
        onClick={onClick}
      />
    </div>
  )
}
