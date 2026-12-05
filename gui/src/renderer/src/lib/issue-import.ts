// v11 — GitHub issue import: pure selection logic for the import modal.

export interface IssueLike {
  number: number
  /** > 0 when a task already exists for this issue. */
  importedTaskNumber: number
}

/** Already-imported issues cannot be selected again. */
export function isImportable(issue: IssueLike): boolean {
  return !(issue.importedTaskNumber > 0)
}

export function importableNumbers(issues: IssueLike[]): number[] {
  return issues.filter(isImportable).map((i) => i.number)
}

/** Toggle one issue; a no-op for an already-imported one. Keeps list order. */
export function toggleIssue(selected: number[], issue: IssueLike): number[] {
  if (!isImportable(issue)) return selected
  return selected.includes(issue.number)
    ? selected.filter((n) => n !== issue.number)
    : [...selected, issue.number]
}

/** True when there is something importable and all of it is selected. */
export function allSelected(issues: IssueLike[], selected: number[]): boolean {
  const importable = importableNumbers(issues)
  return importable.length > 0 && importable.every((n) => selected.includes(n))
}

/** Select-all checkbox: all importable ↔ none. */
export function toggleAll(issues: IssueLike[], selected: number[]): number[] {
  return allSelected(issues, selected) ? [] : importableNumbers(issues)
}

/** After a re-fetch, drop selections that vanished or became imported. */
export function pruneSelection(selected: number[], issues: IssueLike[]): number[] {
  const importable = new Set(importableNumbers(issues))
  return selected.filter((n) => importable.has(n))
}

/** The numbers to send, in the order the issues are listed. */
export function selectedInListOrder(issues: IssueLike[], selected: number[]): number[] {
  return importableNumbers(issues).filter((n) => selected.includes(n))
}

/** "bug, help wanted" → ['bug', 'help wanted'] (trimmed, de-duplicated). */
export function parseLabels(text: string): string[] {
  const out: string[] = []
  for (const part of text.split(',')) {
    const label = part.trim()
    if (label !== '' && !out.includes(label)) out.push(label)
  }
  return out
}

/** Toast text after ImportGitHubIssues returns. */
export function importSummary(createdCount: number, skipped: number[]): string {
  const created = `Imported ${createdCount} issue${createdCount === 1 ? '' : 's'}`
  if (skipped.length === 0) return created
  return `${created} · skipped ${skipped.map((n) => `#${n}`).join(' ')} (already imported)`
}
