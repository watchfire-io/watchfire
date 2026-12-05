// v10 Torch (task 0148) — project-window IA revisit.
//
// Run with: node --test gui/src/renderer/src/views/ProjectView/__tests__/RefTabRouting.test.mjs
//
// Three behaviors are locked in here:
//  1. Focus-request routing in ProjectView: 'tasks'/'task' targets land on
//     the Tasks tab (notification / needs-attention deep links), 'settings'
//     on the Settings tab, and 'main' on the Sessions tab.
//  2. Cmd+, / app-menu Settings routing in App.tsx: a project window opens
//     PROJECT settings via a focus request; the home window keeps its
//     historical global-settings behavior.
//  3. Structure (v11): everything inside a project is ONE row of tabs —
//     Sessions first, then Tasks / Definition / Insights / Worktrees / Logs,
//     plus the three utility-cluster tabs. The header gear is still there,
//     and Wildfire leads the mode cluster in the Sessions tab toolbar.
//
// The logic mirrors must be kept in sync with the effects they mirror — any
// change to those code paths must be reflected here.

import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import { dirname, resolve } from 'node:path'

const here = dirname(fileURLToPath(import.meta.url))
const src = (rel) => readFile(resolve(here, rel), 'utf8')

// --- Logic mirror: ProjectView focusRequest effect --------------------------
// Mirrors the useEffect in ProjectView.tsx that consumes app-store focus
// requests ("Honour tray-driven focus requests ...").

function routeFocusRequest(tab, focusRequest, projectId) {
  if (!focusRequest || focusRequest.projectId !== projectId) return tab
  if (focusRequest.target === 'tasks' || focusRequest.target === 'task') return 'tasks'
  if (focusRequest.target === 'settings') return 'settings'
  if (focusRequest.target === 'main') return 'sessions'
  return tab
}

test('tasks/task deep links land on the Tasks tab', () => {
  for (const target of ['tasks', 'task']) {
    assert.equal(
      routeFocusRequest('definition', { id: 1, projectId: 'p1', target, taskNumber: 42 }, 'p1'),
      'tasks'
    )
  }
})

test('settings target lands on Settings; main lands on Sessions', () => {
  assert.equal(routeFocusRequest('tasks', { id: 2, projectId: 'p1', target: 'settings' }, 'p1'), 'settings')
  assert.equal(routeFocusRequest('worktrees', { id: 3, projectId: 'p1', target: 'main' }, 'p1'), 'sessions')
})

test('requests for another project leave the tab untouched', () => {
  assert.equal(routeFocusRequest('insights', { id: 4, projectId: 'OTHER', target: 'settings' }, 'p1'), 'insights')
  assert.equal(routeFocusRequest('insights', null, 'p1'), 'insights')
})

// --- Logic mirror: App.tsx openSettings ------------------------------------
// Mirrors the openSettings callback: project windows route a 'settings' focus
// request (so ProjectView switches to its Settings tab), other windows open the global
// settings view.

function openSettingsAction(windowScope) {
  if (windowScope.kind === 'project') {
    return { kind: 'requestFocus', projectId: windowScope.projectId, target: 'settings' }
  }
  return { kind: 'setView', view: 'settings' }
}

test('Cmd+, in a project window opens project settings via focus request', () => {
  assert.deepEqual(openSettingsAction({ kind: 'project', projectId: 'p1' }), {
    kind: 'requestFocus',
    projectId: 'p1',
    target: 'settings'
  })
})

test('Cmd+, in the home window keeps opening global settings', () => {
  assert.deepEqual(openSettingsAction({ kind: 'home' }), {
    kind: 'setView',
    view: 'settings'
  })
})

// --- Structural assertions ---------------------------------------------------

test('ProjectView is one row of tabs: Sessions first, then the rest', async () => {
  const s = await src('../ProjectView.tsx')
  // The working set at full weight, Sessions leading it.
  assert.match(s, /PRIMARY_TABS[\s\S]*?'sessions'[\s\S]*?'tasks'[\s\S]*?'definition'[\s\S]*?'insights'[\s\S]*?'worktrees'/)
  // Past sessions live in the Sessions tab's History — there is no Logs tab.
  assert.doesNotMatch(s, /'logs'/)
  assert.doesNotMatch(s, /LogsTab/)
  // Admin set grouped as the utility cluster.
  assert.match(s, /UTILITY_TABS[\s\S]*?'secrets'[\s\S]*?'trash'[\s\S]*?'settings'/)
  // Both groups actually render in the tab bar.
  assert.match(s, /PRIMARY_TABS\.map/)
  assert.match(s, /UTILITY_TABS\.map/)
  // Every surface has exactly one content mount, keyed on the one tab state.
  for (const tab of ['sessions', 'tasks', 'definition', 'insights', 'worktrees', 'secrets', 'trash', 'settings']) {
    assert.match(s, new RegExp(`tab === '${tab}' && <`), `content mount for ${tab}`)
  }
  // A project opens on its sessions.
  assert.match(s, /useState<ProjectTab>\('sessions'\)/)
  // No second level of tabs and no split layout any more.
  assert.ok(!s.includes('RightPanel'), 'the chat/branches/logs sub-tab panel is gone')
  assert.ok(!s.includes('chatFocus'), 'the collapsible reference region is gone')
  // Worktrees replaced the Branches tab.
  assert.ok(!s.includes('BranchesTab') && !s.includes("'branches'"), 'the Branches tab is gone')
})

test('ProjectView keeps the header Settings gear', async () => {
  const s = await src('../ProjectView.tsx')
  assert.match(s, /openProjectSettings/)
  assert.match(s, /title="Project settings/)
  // The gear lives in the header, above the tab strip.
  const gearIdx = s.indexOf('title="Project settings')
  const tabsIdx = s.indexOf('role="tablist"')
  assert.ok(gearIdx > -1 && tabsIdx > -1 && gearIdx < tabsIdx, 'header gear must render before the tab strip')
})

test('attaching to a session or selecting waiting work brings the Sessions tab forward', async () => {
  const s = await src('../ProjectView.tsx')
  assert.match(s, /if \(attachedChanged \|\| targetChanged\) setTab\('sessions'\)/)
})

test('sessions live in the Sessions tab, not in the Tasks tab', async () => {
  const tasks = await src('../TasksTab/TasksTab.tsx')
  assert.ok(!tasks.includes('SessionsGroup') && !tasks.includes('SessionsList'))
  const tab = await src('../SessionsTab/SessionsTab.tsx')
  assert.match(tab, /<SessionsList projectId=\{projectId\} \/>/)
  assert.match(tab, /<NewSessionButton/)
  // The user picks where a hand-started session works.
  const modal = await src('../SessionsTab/NewSessionModal.tsx')
  assert.match(modal, /WORKSPACE_WORKTREE/)
  assert.match(modal, /WORKSPACE_MAIN/)
  assert.match(modal, /startSession\(projectId, \{\s*prompt: prompt\.trim\(\),\s*agent,\s*workspace,/)
  // …or resumes a stopped session in the worktree it already has.
  assert.match(modal, /resumeSession\(projectId, Number\(existingValue\)\)/)
})

test('ProjectView focus effect handles the settings target', async () => {
  const s = await src('../ProjectView.tsx')
  assert.match(s, /focusRequest\.target === 'settings'/)
})

test('Wildfire leads the mode cluster in the Sessions tab toolbar, not the ProjectView header', async () => {
  const projectView = await src('../ProjectView.tsx')
  assert.ok(!projectView.includes('<WildfireControl'),
    'ProjectView header must no longer mount WildfireControl')

  const sessionsTab = await src('../SessionsTab/SessionsTab.tsx')
  const wf = sessionsTab.indexOf('<WildfireControl')
  const modes = sessionsTab.indexOf('<ModesControl')
  assert.ok(wf > -1, 'SessionsTab must mount WildfireControl')
  assert.ok(modes > -1, 'SessionsTab must mount ModesControl')
  assert.ok(wf < modes, 'WildfireControl must lead the mode cluster (before ModesControl)')
})

test('idle Wildfire button carries the fire-orange (primary) emphasis and keeps its confirm gate', async () => {
  const s = await src('../WildfireControl.tsx')
  // The idle start button opens the confirm modal and is styled primary
  // (bg-fire-500 family via Button variant).
  assert.match(s, /variant="primary"[\s\S]{0,200}?setConfirmOpen\(true\)/)
  // Confirm gate survives.
  assert.match(s, /<Modal/)
})

test('live run state renders as the header RunStatusLine, not inside the chat toolbar', async () => {
  // The current task + stop moved to a dedicated header line under the
  // title/git rows; duplicated in the chat toolbar it wrapped into a
  // two-row jumble at typical pane widths. No phase stepper — the header
  // AgentBadge already names the mode and wildfire phase.
  const line = await src('../RunStatusLine.tsx')
  assert.ok(!line.includes('WildfirePhaseBadge'), 'no phase stepper in the run status line')
  assert.match(line, /stopAgent/)

  const projectView = await src('../ProjectView.tsx')
  assert.ok(projectView.includes('<RunStatusLine'),
    'ProjectView header must mount RunStatusLine')

  const wildfire = await src('../WildfireControl.tsx')
  assert.ok(!wildfire.includes('WildfirePhaseBadge'),
    'running-state UI must not remain in WildfireControl')

  for (const file of ['../SessionsTab/SessionsTab.tsx', '../SessionsTab/SessionTerminal.tsx']) {
    assert.ok(!(await src(file)).includes('<AgentBadge'),
      'the Sessions tab must not duplicate the header AgentBadge')
  }
})

test('app-store exposes the settings focus target', async () => {
  const s = await src('../../../stores/app-store.ts')
  assert.match(s, /FocusRequestTarget = 'main' \| 'tasks' \| 'task' \| 'settings'/)
})

test('App.tsx wires Cmd+, and the menu IPC to openSettings', async () => {
  const s = await src('../../../App.tsx')
  assert.match(s, /target: 'settings'/)
  assert.match(s, /onOpenSettings\(openSettings\)/)
  assert.match(s, /e\.key === ','/)
})

test('main-process menu registers CmdOrCtrl+, and preload exposes onOpenSettings', async () => {
  const menu = await src('../../../../../main/menu.ts')
  assert.match(menu, /accelerator: 'CmdOrCtrl\+,'/)
  assert.match(menu, /open-settings/)

  const preload = await src('../../../../../preload/index.ts')
  assert.match(preload, /onOpenSettings/)
  assert.match(preload, /'open-settings'/)
})
