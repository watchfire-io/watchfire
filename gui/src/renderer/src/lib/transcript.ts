// Session transcript model (v11). The daemon renders an agent's JSONL
// transcript to plain text — "## User" / "## Assistant" sections, with a
// "[Tool: Name]" line per tool call. This turns that text back into turns a
// chat view can draw: one block per speaker, runs of tool calls collapsed.

export type TranscriptRole = 'user' | 'assistant' | 'system' | 'error'

export interface ToolUse {
  name: string
  count: number
}

export type TranscriptPart =
  | { kind: 'text'; text: string }
  | { kind: 'tools'; tools: ToolUse[]; total: number }

export interface TranscriptTurn {
  role: TranscriptRole
  parts: TranscriptPart[]
}

const ROLE_HEADINGS: Record<string, TranscriptRole> = {
  '## User': 'user',
  '## Assistant': 'assistant',
  '## System': 'system',
  '## Error': 'error'
}

const TOOL_LINE = /^\[Tool: ([^\]]+)\]$/

/** isTranscript reports whether text is a rendered transcript rather than a
 *  raw terminal capture (which has no role headings). */
export function isTranscript(text: string): boolean {
  return /^## (User|Assistant)$/m.test(text)
}

function addTools(parts: TranscriptPart[], names: string[]): void {
  if (names.length === 0) return
  const last = parts[parts.length - 1]
  const group: { kind: 'tools'; tools: ToolUse[]; total: number } =
    last && last.kind === 'tools' ? last : { kind: 'tools', tools: [], total: 0 }
  if (group !== last) parts.push(group)
  for (const name of names) {
    // Count repeats of the same tool in a row: "Bash ×3", not three chips.
    const prev = group.tools[group.tools.length - 1]
    if (prev && prev.name === name) prev.count++
    else group.tools.push({ name, count: 1 })
    group.total++
  }
}

/** Split one section body into text and tool-call parts. */
function sectionParts(body: string[]): TranscriptPart[] {
  const parts: TranscriptPart[] = []
  let text: string[] = []
  let tools: string[] = []
  let inFence = false
  const flushText = (): void => {
    const joined = text.join('\n').trim()
    if (joined !== '') parts.push({ kind: 'text', text: joined })
    text = []
  }
  for (const line of body) {
    if (line.trimStart().startsWith('```')) inFence = !inFence
    const m = inFence ? null : TOOL_LINE.exec(line.trim())
    if (m) {
      flushText()
      tools.push(m[1])
      continue
    }
    if (tools.length > 0 && line.trim() === '') continue // blank between tool lines
    if (tools.length > 0) {
      addTools(parts, tools)
      tools = []
    }
    text.push(line)
  }
  flushText()
  addTools(parts, tools)
  return parts
}

/**
 * parseTranscript groups a rendered transcript into turns. Consecutive
 * sections of the same speaker become one turn — an agent's reply is many
 * "## Assistant" sections, one per message or tool call — and their tool
 * calls merge into one run.
 */
export function parseTranscript(text: string): TranscriptTurn[] {
  const turns: TranscriptTurn[] = []
  let role: TranscriptRole | null = null
  let body: string[] = []
  let inFence = false

  const flush = (): void => {
    if (role === null) return
    const parts = sectionParts(body)
    body = []
    if (parts.length === 0) return
    const last = turns[turns.length - 1]
    if (!last || last.role !== role) {
      turns.push({ role, parts })
      return
    }
    for (const p of parts) {
      const tail = last.parts[last.parts.length - 1]
      if (p.kind === 'tools' && tail && tail.kind === 'tools') {
        for (const t of p.tools) {
          const prev = tail.tools[tail.tools.length - 1]
          if (prev && prev.name === t.name) prev.count += t.count
          else tail.tools.push({ ...t })
        }
        tail.total += p.total
      } else {
        last.parts.push(p)
      }
    }
  }

  for (const line of text.split('\n')) {
    if (line.trimStart().startsWith('```')) inFence = !inFence
    const next = inFence ? undefined : ROLE_HEADINGS[line]
    if (next !== undefined) {
      flush()
      role = next
      continue
    }
    // Anything before the first heading belongs to nobody; keep it visible.
    if (role === null && line.trim() !== '') role = 'system'
    body.push(line)
  }
  flush()
  return turns
}

export type MarkdownBlock =
  | { kind: 'heading'; level: number; text: string }
  | { kind: 'paragraph'; text: string }
  | { kind: 'list'; ordered: boolean; items: string[] }
  | { kind: 'code'; lang: string; text: string }
  | { kind: 'table'; text: string }

/**
 * markdownBlocks splits a message into the few block kinds an agent's prose
 * uses. It is not a Markdown parser: anything it does not recognise stays a
 * paragraph with its line breaks, so nothing is ever dropped or mangled.
 */
export function markdownBlocks(text: string): MarkdownBlock[] {
  const blocks: MarkdownBlock[] = []
  let para: string[] = []
  let list: { ordered: boolean; items: string[] } | null = null
  let table: string[] = []
  const flush = (): void => {
    if (para.length > 0) blocks.push({ kind: 'paragraph', text: para.join('\n') })
    if (list) blocks.push({ kind: 'list', ...list })
    if (table.length > 0) blocks.push({ kind: 'table', text: table.join('\n') })
    para = []
    list = null
    table = []
  }

  const lines = text.split('\n')
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i]
    const fence = /^\s*```(.*)$/.exec(line)
    if (fence) {
      flush()
      const code: string[] = []
      i++
      while (i < lines.length && !/^\s*```\s*$/.test(lines[i])) code.push(lines[i++])
      blocks.push({ kind: 'code', lang: fence[1].trim(), text: code.join('\n') })
      continue
    }
    if (line.trim() === '') {
      flush()
      continue
    }
    const heading = /^(#{1,4}) (.+)$/.exec(line)
    if (heading) {
      flush()
      blocks.push({ kind: 'heading', level: heading[1].length, text: heading[2] })
      continue
    }
    if (line.trimStart().startsWith('|')) {
      if (para.length > 0 || list) flush()
      table.push(line)
      continue
    }
    const bullet = /^\s*[-*] (.+)$/.exec(line)
    const numbered = /^\s*\d+[.)] (.+)$/.exec(line)
    const item = bullet ?? numbered
    if (item) {
      const ordered = bullet === null
      if (para.length > 0 || table.length > 0 || (list && list.ordered !== ordered)) flush()
      if (!list) list = { ordered, items: [] }
      list.items.push(item[1])
      continue
    }
    if (list && /^\s+\S/.test(line)) {
      // A wrapped or indented continuation of the last item.
      list.items[list.items.length - 1] += '\n' + line.trim()
      continue
    }
    if (list || table.length > 0) flush()
    para.push(line)
  }
  flush()
  return blocks
}
