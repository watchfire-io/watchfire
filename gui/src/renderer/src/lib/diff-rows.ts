// v12 — turns the daemon's structured diff into rows to draw. Pure.

/** Line kinds on the wire (DiffLine.Kind). */
export const CONTEXT = 0
export const ADD = 1
export const DEL = 2

export interface HunkLike {
  oldStart: number
  newStart: number
  lines: { kind: number; text: string }[]
}

export interface Side {
  num: number
  kind: number
  text: string
  /** Index into the hunk's lines, for its highlighting. */
  index: number
}

export interface PairedRow {
  old: Side | null
  new: Side | null
}

/** Each line of a hunk with its numbers on both sides. */
export function unifiedRows(hunk: HunkLike): PairedRow[] {
  let oldNum = hunk.oldStart
  let newNum = hunk.newStart
  return hunk.lines.map((l, index) => {
    const old = l.kind === ADD ? null : { num: oldNum++, kind: l.kind, text: l.text, index }
    const next = l.kind === DEL ? null : { num: newNum++, kind: l.kind, text: l.text, index }
    return { old, new: next }
  })
}

/** Pairs each run of removed lines with the added lines after it. */
export function pairedRows(hunk: HunkLike): PairedRow[] {
  const flat = unifiedRows(hunk)
  const out: PairedRow[] = []
  let i = 0
  while (i < flat.length) {
    if (hunk.lines[i].kind === CONTEXT) {
      out.push(flat[i++])
      continue
    }
    const dels: PairedRow[] = []
    while (i < flat.length && hunk.lines[i].kind === DEL) dels.push(flat[i++])
    const adds: PairedRow[] = []
    while (i < flat.length && hunk.lines[i].kind === ADD) adds.push(flat[i++])
    for (let k = 0; k < Math.max(dels.length, adds.length); k++) {
      out.push({ old: dels[k]?.old ?? null, new: adds[k]?.new ?? null })
    }
  }
  return out
}

export interface CommentAnchor {
  path: string
  line: number
  oldSide: boolean
  code: string
}

export interface DraftComment extends CommentAnchor {
  text: string
}

export function anchorKey(a: { path: string; line: number; oldSide: boolean }): string {
  return `${a.oldSide ? 'old' : 'new'}:${a.line}:${a.path}`
}

/** Adds, replaces or (with blank text) removes the comment on a line. */
export function withComment(comments: DraftComment[], c: DraftComment): DraftComment[] {
  const key = anchorKey(c)
  const rest = comments.filter((x) => anchorKey(x) !== key)
  return c.text.trim() === '' ? rest : [...rest, c]
}

export function countLines(hunks: HunkLike[]): { adds: number; dels: number; total: number } {
  let adds = 0
  let dels = 0
  let total = 0
  for (const h of hunks) {
    for (const l of h.lines) {
      total++
      if (l.kind === ADD) adds++
      else if (l.kind === DEL) dels++
    }
  }
  return { adds, dels, total }
}
