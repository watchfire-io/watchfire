// What the Inbox says when it is not showing a result: how things stand, and
// what could be done next. projectLine mirrors ProjectLine in
// internal/review/state.go (terminal and command line); change both.

export interface HomeRun {
  sessionId: string
  mode: string
  taskNumber: number
  title: string
  checking: boolean
}

export interface HomeProject {
  projectId: string
  name: string
  running: HomeRun[]
  ready: number
  blocked: number
  drafts: number
  tasks: number
  hasChecks: boolean
  hasDefinition: boolean
}

function count(n: number, one: string, many = `${one}s`): string {
  return `${n} ${n === 1 ? one : many}`
}

export function projectLine(p: HomeProject): string {
  const checking = p.running.filter((r) => r.checking).length
  const parts: string[] = []
  const add = (n: number, text: string): void => {
    if (n > 0) parts.push(`${n} ${text}`)
  }
  add(p.running.length - checking, 'at work')
  add(checking, 'being checked')
  add(p.ready - p.blocked, 'ready to run')
  add(p.blocked, 'waiting for another task')
  if (p.drafts > 0) parts.push(count(p.drafts, 'draft'))
  if (parts.length > 0) return parts.join(', ')
  return p.tasks === 0 ? 'no tasks yet' : 'all tasks done'
}

export function headline(needsYou: number, toReview: number): string {
  if (needsYou === 0 && toReview === 0) return 'Nothing waits for you'
  const review = `${count(toReview, 'result')} to review`
  if (needsYou === 0) return review
  const need = `${count(needsYou, 'thing')} ${needsYou === 1 ? 'needs' : 'need'} you`
  return toReview === 0 ? need : `${need}, ${review}`
}

export type StepKind = 'run' | 'write' | 'checks' | 'drafts'

export interface NextStep {
  kind: StepKind
  projectId: string
  project: string
  text: string
  action: string
}

const ORDER: StepKind[] = ['run', 'write', 'drafts', 'checks']

/**
 * What the user could do now, the most useful first. A project whose agent
 * waits for an answer (`busy`) is not offered a run: that would stop it.
 */
export function nextSteps(projects: HomeProject[], busy: ReadonlySet<string>, max = 6): NextStep[] {
  const steps: NextStep[] = []
  for (const p of projects) {
    const step = (kind: StepKind, text: string, action: string): void => {
      steps.push({ kind, projectId: p.projectId, project: p.name, text, action })
    }
    // A chat is no run: starting tasks takes its place, as Run All does.
    const working = p.running.some((r) => r.mode !== 'chat' || r.sessionId !== '')
    const free = p.ready - p.blocked
    if (!working && free > 0 && !busy.has(p.projectId)) {
      step('run', `${count(free, 'task')} ready to run`, free === 1 ? 'Run it' : 'Run them')
    } else if (p.tasks === 0) {
      step('write', 'No tasks yet', 'Write one')
    } else if (!working && p.ready === 0 && p.drafts > 0) {
      step('drafts', `${count(p.drafts, 'draft')}, nothing ready to run`, 'Open them')
    }
    if (!p.hasChecks && p.tasks > 0) step('checks', 'Finished work is merged without any checks', 'Set up checks')
  }
  return steps.sort((a, b) => ORDER.indexOf(a.kind) - ORDER.indexOf(b.kind)).slice(0, max)
}

const RUN_NAMES: Record<string, string> = {
  chat: 'Chat',
  'generate-definition': 'Writing the project description',
  'generate-tasks': 'Writing tasks',
  wildfire: 'Wildfire'
}

export function runTitle(r: HomeRun): string {
  return r.title || RUN_NAMES[r.mode] || 'Session'
}
