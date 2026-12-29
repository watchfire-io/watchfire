import { useEffect, useCallback, useState } from 'react'
import { useFresh } from './hooks/useFresh'
import { useAutoReconnect } from './hooks/useAutoReconnect'
import { useAppStore } from './stores/app-store'
import { useFocusStore } from './stores/focus-store'
// Touching the notifications store at app load preloads the two notification
// sounds so the first TASK_FAILED / RUN_COMPLETE play() doesn't pay the
// disk-fetch latency. The store exposes `notify(kind, ...)`; the gRPC stream
// subscriber from task 0049 is the call site.
import { useNotificationsStore } from './stores/notifications-store'
import { useDigestStore } from './stores/digest-store'
import { useDaemonStore, useSessionsSupported } from './stores/daemon-store'
import { useSessionsStore } from './stores/sessions-store'
import { isHomeWindow } from './lib/window-scope'
import { MiniMonitor } from './views/MiniMonitor/MiniMonitor'
import { Sidebar } from './components/Sidebar'
import { ProjectWindowHeader } from './components/ProjectWindowHeader'
import { AddProjectWizard } from './views/AddProject/AddProjectWizard'
import { ProjectView } from './views/ProjectView/ProjectView'
import { GlobalSettings } from './views/Settings/GlobalSettings'
import { UpdateBanner } from './components/UpdateBanner'
import { DaemonOutdatedBanner } from './components/DaemonOutdatedBanner'
import { DigestModal } from './components/digest/DigestModal'
import { CommandPalette } from './components/CommandPalette'
import { Home } from './views/Home/Home'
import { InboxView } from './views/Inbox/InboxView'
import { InsightsPage } from './views/Insights/InsightsPage'
import { SessionsPage } from './views/Sessions/SessionsPage'
import { useInboxStore } from './stores/inbox-store'
import { asFocusTarget } from './lib/project-nav'

// Eagerly read the store so its factory runs at app load — that's where the
// two notification-sound Audio elements get preloaded so the first play()
// from task 0049's gRPC stream subscriber lands without latency.
useNotificationsStore.getState()

export default function App() {
  const { wasConnected, stopReconnect } = useAutoReconnect()
  const view = useAppStore((s) => s.view)
  // Boot scope is fixed for the window's lifetime: a project window renders
  // ProjectView full-bleed with no multi-project sidebar; the home window keeps
  // the dashboard + sidebar. v8 "Inferno" Feature 1.
  const isProjectWindow = useAppStore((s) => s.windowScope.kind === 'project')
  // The always-on-top mini-monitor (v8 Inferno — stretch) renders a single
  // compact fleet view, bypassing the dashboard/project chrome entirely.
  const isMonitor = useAppStore((s) => s.windowScope.kind === 'monitor')
  const connected = useAppStore((s) => s.connected)
  const setView = useAppStore((s) => s.setView)
  const startFocus = useFocusStore((s) => s.start)
  const stopFocus = useFocusStore((s) => s.stop)
  const startNotifications = useNotificationsStore((s) => s.start)
  const stopNotifications = useNotificationsStore((s) => s.stop)
  const requestFocus = useAppStore((s) => s.requestFocus)
  const [daemonShutdown, setDaemonShutdown] = useState(false)

  // Listen for daemon shutdown from main process
  useEffect(() => {
    window.watchfire.onDaemonShutdown(() => {
      setDaemonShutdown(true)
      stopReconnect()
      stopFocus()
      stopNotifications()
    })
  }, [stopReconnect, stopFocus, stopNotifications])

  // When the user clicks an OS notification, route by kind. v6.0 Ember
  // WEEKLY_DIGEST clicks open the DigestModal with today's digest;
  // TASK_FAILED / RUN_COMPLETE route to the project's Review tab.
  useEffect(() => {
    window.watchfire.onNotificationClick(({ kind, projectId, taskNumber }) => {
      if (kind === 'WEEKLY_DIGEST') {
        // The daemon persists each digest under YYYY-MM-DD; open the most
        // recent one. The store handles the IPC read.
        void useDigestStore
          .getState()
          .refreshList()
          .then(() => {
            const latest = useDigestStore.getState().list[0]
            if (latest) void useDigestStore.getState().open(latest)
          })
        return
      }
      if (!projectId) return
      requestFocus({
        projectId,
        target: 'review',
        taskNumber: taskNumber || undefined
      })
    })
  }, [requestFocus])

  // v8 Inferno — mission control click-through. When the home window's
  // needs-attention panel routes here (via the main process's
  // `focus-project-window` IPC), translate it into an app-store focus request
  // so this (project) window surfaces the relevant tab/task. Reuses the same
  // requestFocus path as notification clicks.
  useEffect(() => {
    window.watchfire.onProjectFocus(({ projectId, target, taskNumber, sessionId, finishTask }) => {
      if (!projectId) return
      requestFocus({
        projectId,
        target: asFocusTarget(target),
        taskNumber: taskNumber || undefined,
        // v11 — dashboard Sessions click-through.
        sessionId: sessionId || undefined,
        finishTask: finishTask || undefined
      })
    })
  }, [requestFocus])

  // v11 — read what the daemon can serve once connected, and again on every
  // reconnect (it may have been restarted into a newer build). Retries while
  // connected so one failed status call cannot leave the v11 surfaces hidden.
  // Until this resolves the level is unknown and nothing v11 renders or fires.
  const refreshDaemon = useDaemonStore((s) => s.refresh)
  const daemonPort = useAppStore((s) => s.daemonPort)
  useEffect(() => {
    if (!connected) return
    let cancelled = false
    let timer: ReturnType<typeof setTimeout> | null = null
    const attempt = async (): Promise<void> => {
      const ok = await refreshDaemon()
      // Retry a failure soon. After a success keep re-reading at a slow
      // cadence: the daemon can be swapped for another build (an upgrade, a
      // restart the outdated-daemon banner asked for) without this window
      // ever seeing a disconnect, and the level must follow it.
      if (!cancelled) timer = setTimeout(attempt, ok ? 15000 : 3000)
    }
    void attempt()
    return () => {
      cancelled = true
      if (timer) clearTimeout(timer)
    }
  }, [connected, daemonPort, refreshDaemon])

  // v12 — the Inbox, read once here for every view and badge in this window.
  const refreshInbox = useInboxStore((s) => s.refresh)
  const apiLevel = useDaemonStore((s) => s.apiLevel)
  useFresh(refreshInbox, { topics: ['tasks', 'sessions', 'project'], every: 5000 }, connected && apiLevel !== null)

  // Every project's sessions, for the home window's pages and sidebar.
  const fetchSessions = useSessionsStore((s) => s.fetchAll)
  const sessionsSupported = useSessionsSupported()
  useFresh(fetchSessions, { topics: ['sessions', 'tasks'], every: 5000 }, connected && sessionsSupported && isHomeWindow())

  // Open the tray-driven focus stream when the daemon connects so a click
  // in the menu bar can route the GUI to a specific project / tab. The
  // stream auto-reconnects on transient errors via the focus store.
  //
  // v8 Inferno — only the home window subscribes to the focus stream. It is the
  // single tray-event router for the whole app: project events open/focus that
  // project's own window via the main process, global/digest events surface the
  // home window. Project windows skip the stream so one tray click never fans
  // out into N windows each trying to focus.
  //
  // D1 — single OS-notifier: likewise only the home window subscribes to the
  // daemon notification stream (and thus fires the OS toast + sound), so a
  // single event never produces N toasts. Both stores also self-guard, so this
  // is belt-and-suspenders.
  useEffect(() => {
    if (!connected) return
    if (isHomeWindow()) {
      startFocus()
      startNotifications()
    }
    return () => {
      stopFocus()
      stopNotifications()
    }
  }, [connected, startFocus, stopFocus, startNotifications, stopNotifications])

  // Cmd+, / Ctrl+, and the app-menu "Settings…" item (v10 Torch, task 0148):
  // in a project window this opens the PROJECT Settings surface — routed as a
  // focus request so ProjectView switches to its Settings tab. The home window keeps its historical
  // behavior and opens global app settings.
  const openSettings = useCallback(() => {
    const scope = useAppStore.getState().windowScope
    if (scope.kind === 'project') {
      requestFocus({ projectId: scope.projectId, target: 'settings' })
    } else {
      setView('settings')
    }
  }, [requestFocus, setView])

  // Global keyboard shortcuts. The main process registers CmdOrCtrl+, as a
  // menu accelerator (which normally consumes the keypress before the
  // renderer sees it); this keydown handler is the fallback so the shortcut
  // still works if the menu item is ever absent. Both paths are idempotent.
  const handleKeyDown = useCallback(
    (e: KeyboardEvent) => {
      const meta = e.metaKey || e.ctrlKey

      // Cmd+, → Settings
      if (meta && e.key === ',') {
        e.preventDefault()
        openSettings()
      }
    },
    [openSettings]
  )

  useEffect(() => {
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [handleKeyDown])

  // The app-menu "Settings…" item routes here via the main process.
  useEffect(() => {
    window.watchfire.onOpenSettings(openSettings)
  }, [openSettings])

  // The mini-monitor is its own minimal surface — no sidebar, header, or
  // reconnect overlays. It shows an empty fleet until the daemon connects and
  // its own poll fills in. Rendered after the hooks above so connection +
  // shutdown handling stay wired.
  if (isMonitor) {
    return daemonShutdown ? (
      <div className="flex h-screen items-center justify-center bg-[var(--wf-bg-primary)] text-[var(--wf-text-muted)] text-xs px-4 text-center">
        Daemon shut down.
      </div>
    ) : (
      <MiniMonitor />
    )
  }

  return (
    <div className="flex h-screen bg-[var(--wf-bg-primary)] text-[var(--wf-text-primary)]">
      {/* Home windows show the multi-project sidebar; project windows are
          full-bleed and use a slim header instead. */}
      {!isProjectWindow && <Sidebar />}
      <main className="flex-1 flex flex-col overflow-hidden relative">
        {isProjectWindow ? (
          <ProjectWindowHeader inSettings={view === 'settings'} />
        ) : (
          /* macOS title bar drag area. Settings brings its own draggable top
             region — a stacked strip above its two-column layout reads as a
             stray black bar over the lighter settings sidebar. */
          view !== 'settings' && <div className="titlebar-drag h-8 shrink-0" />
        )}
        <UpdateBanner />
        <DaemonOutdatedBanner />

        {/* Always render views so they stay mounted during disconnects */}
        {daemonShutdown ? (
          <div className="flex-1 flex items-center justify-center">
            <div className="text-center">
              <div className="w-12 h-12 rounded-full bg-[var(--wf-error)]/10 flex items-center justify-center mx-auto mb-4">
                <span className="text-2xl">&#x26A0;</span>
              </div>
              <h2 className="text-xl font-semibold mb-2">Daemon Has Shut Down</h2>
              <p className="text-[var(--wf-text-secondary)] mb-4">
                The Watchfire daemon process has exited. This window will close automatically.
              </p>
            </div>
          </div>
        ) : !connected && !wasConnected ? (
          <div className="flex-1 flex items-center justify-center">
            <div className="text-center">
              <div className="w-8 h-8 border-2 border-[var(--wf-fire)] border-t-transparent rounded-full animate-spin mx-auto mb-4" />
              <p className="text-[var(--wf-text-secondary)]">Connecting to daemon...</p>
            </div>
          </div>
        ) : (
          <>
            {isProjectWindow ? (
              /* Project window: ProjectView full-bleed (the project is
                 preselected at boot). Settings stays reachable in-window via
                 Cmd+, / the header gear. */
              view === 'settings' ? <GlobalSettings /> : <ProjectView />
            ) : (
              <>
                {view === 'home' && <Home />}
                {view === 'inbox' && <InboxView />}
                {view === 'sessions' && <SessionsPage />}
                {view === 'insights' && <InsightsPage />}
                {view === 'add-project' && <AddProjectWizard />}
                {view === 'project' && <ProjectView />}
                {view === 'settings' && <GlobalSettings />}
              </>
            )}

            {/* Overlay for reconnecting state — views stay visible underneath */}
            {!connected && wasConnected && (
              <div className="absolute inset-0 bg-[var(--wf-bg-primary)]/80 backdrop-blur-sm flex items-center justify-center z-50">
                <div className="text-center">
                  <div className="text-4xl mb-4">&#x26A1;</div>
                  <h2 className="text-xl font-semibold mb-2">Daemon Disconnected</h2>
                  <p className="text-[var(--wf-text-secondary)] mb-4">
                    Lost connection to the Watchfire daemon. Attempting to reconnect...
                  </p>
                  <div className="w-6 h-6 border-2 border-[var(--wf-fire)] border-t-transparent rounded-full animate-spin mx-auto" />
                </div>
              </div>
            )}
          </>
        )}
      </main>

      {/* v6.0 Ember — globally-mounted digest modal opens whenever a
          WEEKLY_DIGEST event lands or the user clicks the bell-icon
          notification center's Digests tab. */}
      <DigestModal />
      <CommandPalette />
    </div>
  )
}
