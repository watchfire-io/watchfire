// v11 — structural guards for the session wiring that cannot be exercised
// without React / gRPC. Same pattern as the #0100–#0102 structural
// assertions in hooks/useAgentTerminal.test.mjs: read the source and lock in
// the load-bearing invariants.
//
//   1. Old-daemon gate: SessionService and the issue-import RPCs are never
//      reached unless the daemon reported apiLevel >= 11.
//   2. The terminal passes the attached sessionId on every subscribe / input /
//      resize call, and a session switch resets the emulator and the cursor.
//   3. SessionTerminal's auto-start-chat reads ONLY the primary agent's status.
//   4. A newSession start never overwrites the primary agent's cached status.

import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { dirname, join } from 'node:path'

const here = dirname(fileURLToPath(import.meta.url))
const read = (...segs) => readFileSync(join(here, '..', ...segs), 'utf-8')
const stripComments = (s) => s.replace(/\/\/[^\n]*/g, '').replace(/\/\*[\s\S]*?\*\//g, '')

// Body of `name: async (…) => { … }` / `name: (…) => { … }` in a zustand store.
function actionBody(src, name) {
  const start = src.search(new RegExp(`\\n    ${name}: (async )?\\(`))
  assert.ok(start !== -1, `action ${name} not found`)
  const next = src.slice(start + 1).search(/\n    [a-zA-Z]+: (async )?\(/)
  return next === -1 ? src.slice(start) : src.slice(start, start + 1 + next)
}

describe('old-daemon gate', () => {
  const store = stripComments(read('stores', 'sessions-store.ts'))

  test('every SessionService call sits behind sessionsSupported()', () => {
    for (const action of ['fetchProject', 'fetchAll', 'startSession', 'resumeSession', 'stopSession', 'finishSession', 'startFollowUp', 'refreshPullRequests']) {
      const body = actionBody(store, action)
      const gate = body.indexOf('sessionsSupported()')
      const call = body.indexOf('getSessionClient()')
      assert.ok(call !== -1, `${action} should call the session client`)
      assert.ok(gate !== -1 && gate < call, `${action} must check the gate before the RPC`)
    }
  })

  test('getSessionClient is only used by the sessions store', () => {
    for (const file of [
      ['stores', 'tasks-store.ts'],
      ['stores', 'agent-store.ts'],
      ['stores', 'projects-store.ts'],
      ['hooks', 'useAgentTerminal.ts'],
      ['views', 'ProjectView', 'SessionsTab', 'SessionTerminal.tsx'],
      ['views', 'ProjectView', 'SessionsTab', 'SessionsList.tsx'],
      ['views', 'ProjectView', 'SessionsTab', 'SessionsTab.tsx'],
      ['views', 'Dashboard', 'SessionsPanel.tsx'],
      ['views', 'MiniMonitor', 'MiniMonitor.tsx']
    ]) {
      assert.ok(!read(...file).includes('getSessionClient'), `${file.join('/')} must go through the store`)
    }
  })

  test('issue-import RPCs are gated in the tasks store', () => {
    const tasks = stripComments(read('stores', 'tasks-store.ts'))
    for (const rpc of ['listGitHubIssues', 'importGitHubIssues']) {
      const start = tasks.indexOf(`\n  ${rpc}: async`)
      assert.ok(start !== -1, `${rpc} action missing`)
      const body = tasks.slice(start, tasks.indexOf(`client.${rpc}(`, start))
      assert.match(body, /sessionsSupported\(\)/, `${rpc} must check the gate before the RPC`)
    }
  })

  test('the gate itself is the apiLevel read from DaemonService.GetStatus', () => {
    const daemon = read('stores', 'daemon-store.ts')
    assert.match(daemon, /getDaemonClient\(\)\.getStatus\(/)
    assert.match(daemon, /supportsSessions\(/)
    assert.match(daemon, /apiLevel: null/)
    const app = read('App.tsx')
    assert.match(app, /if \(!connected\) return[\s\S]{0,400}?refreshDaemon\(\)/, 'status is re-read on every (re)connect')
    assert.match(app, /<DaemonOutdatedBanner \/>/)
  })

  test('new surfaces render only when supported', () => {
    assert.match(read('views', 'ProjectView', 'SessionsTab', 'SessionsList.tsx'), /groupSessions\(supported \? sessions : EMPTY\)/)
    assert.match(read('views', 'ProjectView', 'ProjectView.tsx'), /sessionsSupported \? sessionsTabBadge\(sessions\)/)
    assert.match(read('views', 'ProjectView', 'TasksTab', 'TasksTab.tsx'), /sessionsSupported && \(\s*<ImportIssuesModal/)
    assert.match(read('views', 'ProjectView', 'SessionsTab', 'NewSessionModal.tsx'), /if \(!supported\) return null/)
    assert.match(read('views', 'ProjectView', 'SettingsTab.tsx'), /\{sessionsSupported && \(/)
    // Lanes: gated through showLanesControl (daemon level AND project opt-in).
    assert.match(read('views', 'ProjectView', 'ModesControl.tsx'), /showLanesControl\(lanesWorkflow, sessionsSupported\)/)
    assert.match(read('views', 'ProjectView', 'ModesControl.tsx'), /mode !== 'start-all' \|\| !lanesShown/)
    assert.match(read('views', 'ProjectView', 'TasksTab', 'TaskModal.tsx'), /showTaskFinishSelect\(/)
    assert.match(read('views', 'AddProject', 'StepProjectInfo.tsx'), /\{sessionsSupported && \(/)
    assert.match(read('views', 'Dashboard', 'SessionsPanel.tsx'), /supported \? runningVisibleSessions\(all\) : \[\]/)
  })
})

describe('terminal bound to the attached session', () => {
  const hook = stripComments(read('hooks', 'useAgentTerminal.ts'))

  test('sessionId is passed on subscribe, input and both resize paths', () => {
    assert.match(hook, /sendInput\(projectId, encoder\.encode\(data\), sessionIdRef\.current\)/)
    assert.match(hook, /resize\(projectId, dims\.rows, dims\.cols, sessionIdRef\.current\)/)
    assert.match(hook, /resize\(projectId, dims\.rows, dims\.cols, sessionId\)/)
    assert.match(hook, /s\.subscribeSessionRawOutput\)/)
    assert.match(hook, /subscribeRawOutput\(\s*projectId,\s*sessionId,/)
    const resizeCalls = hook.match(/\bresize\(projectId,[^)]*\)/g) || []
    assert.equal(resizeCalls.length, 2)
    for (const call of resizeCalls) assert.match(call, /sessionId/)
  })

  test('a session switch takes the project-switch path: abort, reset, cursor 0', () => {
    assert.match(hook, /const sessionChanged = prevSessionIdRef\.current !== sessionId/)
    assert.match(hook, /const projChanged = prevProjectIdRef\.current !== projectId \|\| sessionChanged/)
    const branch = hook.slice(hook.indexOf('if (projChanged) {'), hook.indexOf('} else if (generationChanged)'))
    assert.match(branch, /abortRef\.current\?\.abort\(\)/)
    assert.match(branch, /term\.reset\(\)/)
    assert.match(branch, /bytesReceivedRef\.current = 0/)
  })

  test('the effect re-runs when the attached session changes', () => {
    assert.match(hook, /\[projectId, sessionId, active, reconnectKey, startedAtKey\]/)
  })

  test('the agent store threads sessionId to every per-agent RPC', () => {
    const agent = stripComments(read('stores', 'agent-store.ts'))
    assert.match(agent, /client\.sendInput\(\{ projectId, data, sessionId \}\)/)
    assert.match(agent, /client\.resize\(\{ projectId, rows, cols, sessionId \}\)/)
    assert.match(agent, /\{ projectId, bytesReceived: cursor, sessionId \}/)
    assert.match(agent, /client\.subscribeAgentIssues\(\s*\{ projectId, sessionId \}/)
    assert.match(agent, /client\.resumeAgent\(\{ projectId, sessionId \}\)/)
  })
})

describe('auto-start chat looks at the primary agent only', () => {
  const chat = stripComments(read('views', 'ProjectView', 'SessionsTab', 'SessionTerminal.tsx'))

  test('agentStatus / isRunning come from the primary status map', () => {
    assert.match(chat, /const agentStatus = useAgentStore\(\(s\) => s\.statuses\[projectId\]\)/)
    assert.match(chat, /const isRunning = agentStatus\?\.isRunning\n/)
  })

  test('the auto-start effect is untouched and never reads session state', () => {
    const m = chat.match(/useEffect\(\(\) => \{\s*if \(agentStatus && !isRunning && !autoStarted\.current\) \{[\s\S]*?\}, \[agentStatus\]\)/)
    assert.ok(m, 'auto-start effect must keep its v10 shape and [agentStatus] dep')
    assert.ok(!/session|attached/i.test(m[0]), 'auto-start must not depend on sessions')
    const rearm = chat.match(/useEffect\(\(\) => \{\s*if \(wasRunning\.current && !isRunning\) \{[\s\S]*?\}, \[isRunning\]\)/)
    assert.ok(rearm, 're-arm effect must keep its [isRunning] dep (primary only)')
  })

  test('fetchStatus (primary GetAgentStatus) sends no sessionId', () => {
    const agent = stripComments(read('stores', 'agent-store.ts'))
    assert.match(agent, /client\.getAgentStatus\(\{ projectId \}\)/)
  })

  test('a newSession start returns before touching statuses[projectId]', () => {
    const agent = stripComments(read('stores', 'agent-store.ts'))
    const start = agent.indexOf('startAgent: async')
    const branch = agent.slice(agent.indexOf('if (opts.newSession) {', start), agent.indexOf('startAgentInFlight: {', start))
    assert.match(branch, /newSession: true/)
    assert.ok(!branch.includes('statuses'), 'the new session status must not be cached as the primary')
  })

  test('the terminal shows the attached session; the way back is the list', () => {
    assert.match(chat, /sessionId: attachedId/)
    // The primary agent is a row of the session list (sessionId ''), so
    // clicking it re-attaches the terminal to the main agent.
    const list = stripComments(read('views', 'ProjectView', 'SessionsTab', 'SessionsList.tsx'))
    assert.match(list, /if \(s\.isRunning\) attach\(projectId, s\.sessionId\)/)
    assert.match(chat, /const attachedId = sessionsSupported \? storedAttachedId : ''/)
  })
})
