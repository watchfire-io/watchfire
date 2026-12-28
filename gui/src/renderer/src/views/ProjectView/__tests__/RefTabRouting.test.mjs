// v10 Torch (task 0148), four tabs since v12 — project-window IA revisit.
//
// Run with: node --test gui/src/renderer/src/views/ProjectView/__tests__/RefTabRouting.test.mjs
//
// Locked in here: where a request to show something leads, Cmd+, routing, and
// which control sits on which surface.

import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import { dirname, resolve } from 'node:path'
import { PROJECT_TABS, asFocusTarget, pageForTarget, tabKeyTarget, tabOf } from '../../../lib/project-nav.ts'

const here = dirname(fileURLToPath(import.meta.url))
const src = (rel) => readFile(resolve(here, rel), 'utf8')

test('a project has four tabs, and every page is in one of them', () => {
  assert.deepEqual(PROJECT_TABS.map((t) => t.label), ['Work', 'Review', 'Plan', 'Settings'])
  for (const t of PROJECT_TABS) for (const p of t.pages) assert.equal(tabOf(p.page), t.tab)
})

test('requests lead to the page they name; a single task to its result', () => {
  assert.equal(pageForTarget('task'), 'results')
  assert.equal(pageForTarget('review'), 'results')
  assert.equal(pageForTarget('tasks'), 'tasks')
  assert.equal(pageForTarget('new-task'), 'tasks')
  assert.equal(pageForTarget('settings'), 'general')
  assert.equal(pageForTarget('main'), 'sessions')
})

test('a target from another window that is not known opens the work', () => {
  assert.equal(asFocusTarget('review'), 'review')
  assert.equal(asFocusTarget('nonsense'), 'main')
  assert.equal(asFocusTarget(undefined), 'main')
})

test('arrow keys wrap around a tab list; other keys do nothing', () => {
  assert.equal(tabKeyTarget('ArrowRight', 3, 4), 0)
  assert.equal(tabKeyTarget('ArrowLeft', 0, 4), 3)
  assert.equal(tabKeyTarget('End', 0, 4), 3)
  assert.equal(tabKeyTarget('a', 0, 4), -1)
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

test('every page has exactly one content mount, and a project opens on its work', async () => {
  const s = await src('../ProjectView.tsx')
  for (const { page } of PROJECT_TABS.flatMap((t) => t.pages)) {
    assert.equal(s.split(`page === '${page}' && <`).length, 2, `content mount for ${page}`)
  }
  assert.match(s, /useState<ProjectPage>\('sessions'\)/)
})

test('attaching to a session or selecting waiting work brings the Work tab forward', async () => {
  const s = await src('../ProjectView.tsx')
  assert.match(s, /if \(attachedChanged \|\| targetChanged\) setPage\('sessions'\)/)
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
