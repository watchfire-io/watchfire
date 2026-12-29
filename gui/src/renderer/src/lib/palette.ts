// v12 — command palette matching. Pure.

export interface PaletteEntry {
  id: string
  label: string
  /** Second line of meaning: the project of a task, for example. */
  hint?: string
  /** Extra words that should find it. */
  keywords?: string
  group: string
}

/** How well `text` answers one word; 0 = not at all. */
function wordScore(text: string, word: string): number {
  const at = text.indexOf(word)
  if (at === 0) return 4
  if (at > 0) return /[\s#/_.-]/.test(text[at - 1]) ? 3 : 2
  // Letters in order, as in "stg" for "settings".
  let i = 0
  for (const ch of text) if (ch === word[i]) i++
  return i === word.length && word.length > 1 ? 1 : 0
}

/** Every word of the query has to match something. */
export function paletteScore(entry: PaletteEntry, query: string): number {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)
  if (words.length === 0) return 1
  const label = entry.label.toLowerCase()
  const rest = `${entry.hint ?? ''} ${entry.keywords ?? ''}`.toLowerCase()
  let score = 0
  for (const w of words) {
    const s = Math.max(wordScore(label, w) * 2, rest.includes(w) ? 1.5 : 0)
    if (s === 0) return 0
    score += s
  }
  return score
}

export function filterPalette<T extends PaletteEntry>(entries: T[], query: string, limit = 50): T[] {
  return entries
    .map((entry, i) => ({ entry, i, score: paletteScore(entry, query) }))
    .filter((x) => x.score > 0)
    .sort((a, b) => b.score - a.score || a.i - b.i)
    .slice(0, limit)
    .map((x) => x.entry)
}
