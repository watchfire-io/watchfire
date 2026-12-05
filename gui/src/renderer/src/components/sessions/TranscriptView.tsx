import { memo, useMemo, type ReactNode } from 'react'
import { Wrench } from 'lucide-react'
import {
  markdownBlocks,
  parseTranscript,
  type MarkdownBlock,
  type TranscriptPart,
  type TranscriptTurn
} from '../../lib/transcript'
import { cn } from '../../lib/utils'

// TranscriptView draws a finished session as a conversation: what the user
// said set apart like a prompt line, the agent's replies as formatted prose,
// and runs of tool calls folded into one quiet line.

/** **bold** and `code` only — underscores and asterisks inside identifiers
 *  and paths must come through untouched. */
function inline(text: string): ReactNode[] {
  const out: ReactNode[] = []
  const re = /`([^`\n]+)`|\*\*([^*\n]+)\*\*/g
  let i = 0
  let key = 0
  let m: RegExpExecArray | null
  while ((m = re.exec(text)) !== null) {
    if (m.index > i) out.push(text.slice(i, m.index))
    if (m[1] !== undefined) {
      out.push(
        <code
          key={key++}
          className="px-1 py-px rounded bg-[var(--wf-bg-elevated)] font-mono text-[0.9em] text-fire-400"
        >
          {m[1]}
        </code>
      )
    } else {
      out.push(
        <strong key={key++} className="font-semibold text-[var(--wf-text-primary)]">
          {m[2]}
        </strong>
      )
    }
    i = m.index + m[0].length
  }
  if (i < text.length) out.push(text.slice(i))
  return out
}

function Block({ block }: { block: MarkdownBlock }) {
  switch (block.kind) {
    case 'heading':
      return (
        <div
          className={cn(
            'font-semibold text-[var(--wf-text-primary)]',
            block.level <= 2 ? 'text-sm mt-1' : 'text-[13px]'
          )}
        >
          {inline(block.text)}
        </div>
      )
    case 'list': {
      const List = block.ordered ? 'ol' : 'ul'
      return (
        <List className={cn('pl-5 space-y-1', block.ordered ? 'list-decimal' : 'list-disc')}>
          {block.items.map((item, i) => (
            <li key={i} className="whitespace-pre-wrap">
              {inline(item)}
            </li>
          ))}
        </List>
      )
    }
    case 'code':
    case 'table':
      return (
        <pre className="overflow-x-auto rounded-[var(--wf-radius-sm)] border border-[var(--wf-border)] bg-[var(--wf-bg-primary)] px-3 py-2 font-mono text-xs text-[var(--wf-text-secondary)]">
          {block.text}
        </pre>
      )
    default:
      return <p className="whitespace-pre-wrap">{inline(block.text)}</p>
  }
}

function Prose({ text }: { text: string }) {
  const blocks = useMemo(() => markdownBlocks(text), [text])
  return (
    <div className="space-y-2">
      {blocks.map((b, i) => (
        <Block key={i} block={b} />
      ))}
    </div>
  )
}

function Tools({ part }: { part: Extract<TranscriptPart, { kind: 'tools' }> }) {
  return (
    <div
      className="flex items-center gap-1.5 flex-wrap text-[11px] font-mono text-[var(--wf-text-muted)]"
      title={`${part.total} tool call${part.total === 1 ? '' : 's'}`}
    >
      <Wrench size={11} className="shrink-0" />
      {part.tools.map((t, i) => (
        <span key={i} className="px-1.5 py-px rounded bg-[var(--wf-bg-elevated)]">
          {t.name}
          {t.count > 1 && <span className="opacity-70"> ×{t.count}</span>}
        </span>
      ))}
    </div>
  )
}

const ROLE_LABEL: Record<TranscriptTurn['role'], string> = {
  user: 'You',
  assistant: 'Agent',
  system: 'System',
  error: 'Error'
}

const Turn = memo(function Turn({ turn }: { turn: TranscriptTurn }) {
  if (turn.role === 'user') {
    return (
      <div className="flex gap-2 rounded-[var(--wf-radius-md)] bg-[var(--wf-bg-elevated)] px-3 py-2">
        <span className="shrink-0 font-mono text-fire-400 select-none" aria-label="You said">
          ›
        </span>
        <div className="min-w-0 flex-1 space-y-2 text-[var(--wf-text-primary)]">
          {turn.parts.map((p, i) =>
            p.kind === 'text' ? (
              <p key={i} className="whitespace-pre-wrap break-words">
                {p.text}
              </p>
            ) : (
              <Tools key={i} part={p} />
            )
          )}
        </div>
      </div>
    )
  }
  return (
    <div className="px-3">
      {turn.role !== 'assistant' && (
        <div
          className={cn(
            'mb-1 text-[10px] uppercase tracking-wide',
            turn.role === 'error' ? 'text-red-400' : 'text-[var(--wf-text-muted)]'
          )}
        >
          {ROLE_LABEL[turn.role]}
        </div>
      )}
      <div
        className={cn(
          'space-y-2.5 break-words',
          turn.role === 'assistant' ? 'text-[var(--wf-text-secondary)]' : 'text-[var(--wf-text-muted)]'
        )}
      >
        {turn.parts.map((p, i) =>
          p.kind === 'text' ? <Prose key={i} text={p.text} /> : <Tools key={i} part={p} />
        )}
      </div>
    </div>
  )
})

export function TranscriptView({ content }: { content: string }) {
  const turns = useMemo(() => parseTranscript(content), [content])
  return (
    <div className="mx-auto max-w-4xl space-y-4 py-4 px-1 text-[13px] leading-relaxed">
      {turns.map((t, i) => (
        <Turn key={i} turn={t} />
      ))}
    </div>
  )
}
