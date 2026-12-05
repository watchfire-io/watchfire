// v11 — the project Worktrees tab: pure helpers over the branch list the
// daemon returns (each row is a Watchfire branch, with the path of its
// worktree while that still exists).

export interface WorktreeRow {
  name: string
  worktreePath: string
}

/** Last path segment of a worktree — the folder name shown as its title. */
export function worktreeFolder(path: string): string {
  const parts = path.split(/[\\/]/).filter(Boolean)
  return parts.length > 0 ? parts[parts.length - 1] : path
}

/**
 * Worktrees (rows whose folder exists) first; branches whose worktree is
 * gone are listed separately. Order within each part is the daemon's
 * (newest commit first).
 */
export function splitWorktrees<T extends WorktreeRow>(rows: T[]): { worktrees: T[]; branchesOnly: T[] } {
  return {
    worktrees: rows.filter((r) => r.worktreePath !== ''),
    branchesOnly: rows.filter((r) => r.worktreePath === '')
  }
}

/** True while a running session works in this row's worktree (or on its branch). */
export function worktreeInUse(
  row: WorktreeRow,
  sessions: { isRunning: boolean; worktreePath?: string; branch?: string }[] | undefined
): boolean {
  return (sessions ?? []).some(
    (s) =>
      s.isRunning &&
      ((row.worktreePath !== '' && s.worktreePath === row.worktreePath) ||
        ((s.branch ?? '') !== '' && s.branch === row.name))
  )
}
