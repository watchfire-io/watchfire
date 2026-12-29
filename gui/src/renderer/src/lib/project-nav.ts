// v12 — where things live inside a project: four tabs, and the pages in them.

export type ProjectTab = 'work' | 'review' | 'plan' | 'settings'

export type ProjectPage =
  | 'sessions'
  | 'results'
  | 'insights'
  | 'tasks'
  | 'definition'
  | 'general'
  | 'checks'
  | 'finish'
  | 'secrets'
  | 'worktrees'
  | 'trash'

export const PROJECT_TABS: { tab: ProjectTab; label: string; pages: { page: ProjectPage; label: string }[] }[] = [
  { tab: 'work', label: 'Work', pages: [{ page: 'sessions', label: 'Sessions' }] },
  {
    tab: 'review',
    label: 'Review',
    pages: [
      { page: 'results', label: 'Results' },
      { page: 'insights', label: 'Insights' }
    ]
  },
  {
    tab: 'plan',
    label: 'Plan',
    pages: [
      { page: 'tasks', label: 'Tasks' },
      { page: 'definition', label: 'Definition' }
    ]
  },
  {
    tab: 'settings',
    label: 'Settings',
    pages: [
      { page: 'general', label: 'General' },
      { page: 'checks', label: 'Checks' },
      { page: 'finish', label: 'Finished work' },
      { page: 'secrets', label: 'Secrets' },
      { page: 'worktrees', label: 'Worktrees' },
      { page: 'trash', label: 'Trash' }
    ]
  }
]

export function tabOf(page: ProjectPage): ProjectTab {
  return PROJECT_TABS.find((t) => t.pages.some((p) => p.page === page))?.tab ?? 'work'
}

/** What a request to show something in a project asks for. */
export type FocusRequestTarget =
  | 'main'
  | 'review'
  | 'task'
  | 'tasks'
  | 'new-task'
  | 'definition'
  | 'insights'
  | 'settings'
  | 'checks'

const FOCUS_TARGETS: FocusRequestTarget[] = [
  'main',
  'review',
  'task',
  'tasks',
  'new-task',
  'definition',
  'insights',
  'settings',
  'checks'
]

/** A target that arrived as text from another window. */
export function asFocusTarget(target: string | undefined): FocusRequestTarget {
  return FOCUS_TARGETS.find((t) => t === target) ?? 'main'
}

/** The page a request leads to. A single task is shown where its result is. */
export function pageForTarget(target: string): ProjectPage {
  switch (target) {
    case 'review':
    case 'task':
      return 'results'
    case 'tasks':
    case 'new-task':
      return 'tasks'
    case 'definition':
      return 'definition'
    case 'insights':
      return 'insights'
    case 'settings':
      return 'general'
    case 'checks':
      return 'checks'
    default:
      return 'sessions'
  }
}

/** The index a tab list moves to for a key, or -1 when the key means nothing. */
export function tabKeyTarget(key: string, at: number, count: number): number {
  switch (key) {
    case 'ArrowRight':
    case 'ArrowDown':
      return (at + 1) % count
    case 'ArrowLeft':
    case 'ArrowUp':
      return (at - 1 + count) % count
    case 'Home':
      return 0
    case 'End':
      return count - 1
    default:
      return -1
  }
}
