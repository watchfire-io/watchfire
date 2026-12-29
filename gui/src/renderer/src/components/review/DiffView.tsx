import { memo, useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { ChevronDown, ChevronRight, Columns2, MessageSquarePlus, RefreshCw, Rows2 } from 'lucide-react'
import { FileDiff_Status, type FileDiff } from '../../generated/watchfire_pb'
import { selectDiff, useDiffStore } from '../../stores/diff-store'
import { useHighlight, type Token } from '../../lib/highlight'
import {
  ADD,
  DEL,
  anchorKey,
  countLines,
  pairedRows,
  unifiedRows,
  type CommentAnchor,
  type DraftComment,
  type Side
} from '../../lib/diff-rows'
import { cn } from '../../lib/utils'

interface Props {
  projectId: string
  taskNumber: number
  /** Changes whenever the work may have changed: the diff is read again. */
  version: string
  comments: DraftComment[]
  /** Omitted when nothing can be asked for: lines then take no comments. */
  onComment?: (c: DraftComment) => void
}

const SPLIT_KEY = 'wf-diff-split'
const SPLIT_MIN_WIDTH = 900
// Longer files start folded: generated files and lockfiles, mostly.
const FOLD_LINES = 600

const STATUS_WORD: Partial<Record<FileDiff_Status, string>> = {
  [FileDiff_Status.ADDED]: 'new',
  [FileDiff_Status.DELETED]: 'deleted',
  [FileDiff_Status.RENAMED]: 'renamed'
}

function readSplit(): boolean {
  try {
    return localStorage.getItem(SPLIT_KEY) !== 'false'
  } catch {
    return true
  }
}

/** v12 — a task's changes, file under file, with a comment on any line. */
export function DiffView({ projectId, taskNumber, version, comments, onComment }: Props) {
  const fetchDiff = useDiffStore((s) => s.fetch)
  const entry = useDiffStore(selectDiff(projectId, taskNumber))
  const [split, setSplit] = useState(readSplit)
  const [wide, setWide] = useState(false)
  const box = useRef<HTMLDivElement | null>(null)

  useEffect(() => {
    void fetchDiff(projectId, taskNumber, true)
  }, [fetchDiff, projectId, taskNumber, version])

  useEffect(() => {
    if (!box.current) return
    const observer = new ResizeObserver(([e]) => setWide(e.contentRect.width >= SPLIT_MIN_WIDTH))
    observer.observe(box.current)
    return () => observer.disconnect()
  }, [])

  const data = entry?.data ?? null
  const files = data?.files ?? []

  const chooseSplit = (on: boolean): void => {
    setSplit(on)
    try {
      localStorage.setItem(SPLIT_KEY, String(on))
    } catch {
      /* storage unavailable — ignore */
    }
  }

  return (
    <section aria-label="Changes" ref={box}>
      <div className="flex items-center gap-3 mb-2 text-xs text-[var(--wf-text-muted)]">
        <h3 className="text-sm font-semibold text-[var(--wf-text-primary)]">Changes</h3>
        {data && files.length > 0 && (
          <span className="tabular-nums">
            {files.length} {files.length === 1 ? 'file' : 'files'}{' '}
            <span className="text-[var(--wf-diff-add-text)]">+{data.totalAdditions}</span>{' '}
            <span className="text-[var(--wf-diff-del-text)]">−{data.totalDeletions}</span>
          </span>
        )}
        <div className="flex-1" />
        {wide && files.length > 0 && (
          <button
            type="button"
            onClick={() => chooseSplit(!split)}
            className="inline-flex items-center gap-1.5 hover:text-[var(--wf-text-primary)]"
          >
            {split ? <Rows2 size={13} /> : <Columns2 size={13} />}
            {split ? 'One column' : 'Side by side'}
          </button>
        )}
        <button
          type="button"
          onClick={() => void fetchDiff(projectId, taskNumber, true)}
          aria-label="Read the changes again"
          title="Read the changes again"
          className="hover:text-[var(--wf-text-primary)]"
        >
          <RefreshCw size={13} className={cn(entry?.loading && 'animate-spin')} />
        </button>
      </div>

      {entry?.error ? (
        <p className="text-sm text-[var(--wf-error)]">The changes could not be read: {entry.error}</p>
      ) : !data ? (
        <div className="h-24 rounded-[var(--wf-radius-md)] bg-[var(--wf-bg-elevated)] animate-pulse" aria-busy="true" />
      ) : files.length === 0 ? (
        <p className="text-sm text-[var(--wf-text-muted)]">No files were changed.</p>
      ) : (
        <>
          {files.length > 1 && <FileIndex files={files} comments={comments} />}
          <div className="space-y-3">
            {files.map((f) => (
              <FileBlock
                key={`${taskNumber}:${f.path}`}
                file={f}
                // A new or deleted file has only one side.
                split={split && wide && !STATUS_WORD[f.status]?.match(/new|deleted/)}
                comments={comments}
                onComment={onComment}
              />
            ))}
          </div>
          {data.truncated && (
            <p className="mt-2 text-xs text-[var(--wf-warning)]">
              Only the start of this change is shown. See the rest with <code>git</code>.
            </p>
          )}
        </>
      )}
    </section>
  )
}

const fileId = (path: string): string => `diff-file-${path}`

function FileIndex({ files, comments }: { files: FileDiff[]; comments: DraftComment[] }) {
  return (
    <details className="mb-3 text-xs" open={files.length <= 12}>
      <summary className="cursor-pointer text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]">Files</summary>
      <ul className="mt-1">
        {files.map((f) => {
          const { adds, dels } = countLines(f.hunks)
          const n = comments.filter((c) => c.path === f.path).length
          return (
            <li key={f.path}>
              <button
                type="button"
                onClick={() => document.getElementById(fileId(f.path))?.scrollIntoView({ block: 'start' })}
                className="flex items-center gap-2 w-full px-2 py-0.5 rounded-[var(--wf-radius-sm)] text-left hover:bg-[var(--wf-bg-elevated)]"
              >
                <span className="font-mono truncate text-[var(--wf-text-secondary)]">{f.path}</span>
                {STATUS_WORD[f.status] && <span className="text-[var(--wf-text-muted)]">{STATUS_WORD[f.status]}</span>}
                {n > 0 && <span className="text-fire-400">{n === 1 ? '1 comment' : `${n} comments`}</span>}
                <span className="ml-auto tabular-nums shrink-0">
                  <span className="text-[var(--wf-diff-add-text)]">+{adds}</span>{' '}
                  <span className="text-[var(--wf-diff-del-text)]">−{dels}</span>
                </span>
              </button>
            </li>
          )
        })}
      </ul>
    </details>
  )
}

const FileBlock = memo(function FileBlock({
  file,
  split,
  comments,
  onComment
}: {
  file: FileDiff
  split: boolean
  comments: DraftComment[]
  onComment?: (c: DraftComment) => void
}) {
  const { adds, dels, total } = useMemo(() => countLines(file.hunks), [file])
  const [open, setOpen] = useState(total <= FOLD_LINES)
  const [editing, setEditing] = useState<CommentAnchor | null>(null)
  const tokens = useHighlight(file.path, file.hunks, open)
  const byAnchor = useMemo(() => new Map(comments.map((c) => [anchorKey(c), c])), [comments])
  const binary = file.hunks.length === 1 && file.hunks[0].lines.length === 0

  const start = useCallback(
    (side: Side, oldSide: boolean) =>
      setEditing({ path: file.path, line: side.num, oldSide, code: side.text }),
    [file.path]
  )

  const cell = (side: Side | null, oldSide: boolean, hunk: number, showNumber = true): ReactNode => {
    const tone = side?.kind === ADD ? 'wf-diff-add' : side?.kind === DEL ? 'wf-diff-del' : ''
    const mark = side?.kind === ADD ? '+' : side?.kind === DEL ? '−' : ' '
    return (
      <>
        {showNumber && <LineNumber side={side} oldSide={oldSide} tone={tone} onStart={onComment ? start : undefined} />}
        <td className={cn('pl-4 pr-2 -indent-4 align-top whitespace-pre-wrap [overflow-wrap:anywhere]', tone, !side && 'wf-diff-none')}>
          {side && (
            <>
              <span aria-hidden="true" className="inline-block w-4 indent-0 text-center select-none opacity-60">
                {mark}
              </span>
              <Code tokens={tokens?.[hunk]?.[side.index]} text={side.text} />
            </>
          )}
        </td>
      </>
    )
  }

  const columns = split ? 4 : 3
  const commentRow = (side: Side | null, oldSide: boolean): ReactNode => {
    if (!side) return null
    const anchor: CommentAnchor = { path: file.path, line: side.num, oldSide, code: side.text }
    const key = anchorKey(anchor)
    const existing = byAnchor.get(key)
    const isEditing = editing !== null && anchorKey(editing) === key
    if (!existing && !isEditing) return null
    return (
      <tr key={`c-${key}`}>
        <td colSpan={columns} className="px-3 py-2 bg-[var(--wf-bg-secondary)] border-y border-[var(--wf-border)] font-body">
          {isEditing || !onComment ? (
            <CommentEditor
              initial={existing?.text ?? ''}
              label={`Comment on line ${side.num}`}
              onCancel={() => setEditing(null)}
              onSave={(text) => {
                onComment?.({ ...anchor, text })
                setEditing(null)
              }}
            />
          ) : (
            <div className="flex items-start gap-3 text-sm">
              <p className="flex-1 whitespace-pre-wrap select-text">{existing?.text}</p>
              <button type="button" className="text-xs text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]" onClick={() => setEditing(anchor)}>
                Edit
              </button>
              <button type="button" className="text-xs text-[var(--wf-text-muted)] hover:text-[var(--wf-error)]" onClick={() => onComment({ ...anchor, text: '' })}>
                Remove
              </button>
            </div>
          )}
        </td>
      </tr>
    )
  }

  return (
    <div id={fileId(file.path)} className="rounded-[var(--wf-radius-md)] border border-[var(--wf-border)] overflow-clip scroll-mt-2">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="sticky top-0 z-[1] flex items-center gap-2 w-full px-3 py-1.5 text-left text-xs bg-[var(--wf-bg-elevated)]"
      >
        {open ? <ChevronDown size={13} className="shrink-0" /> : <ChevronRight size={13} className="shrink-0" />}
        <span className="font-mono truncate text-[var(--wf-text-primary)]">{file.path}</span>
        {file.oldPath && file.oldPath !== file.path && (
          <span className="truncate text-[var(--wf-text-muted)]">was {file.oldPath}</span>
        )}
        {STATUS_WORD[file.status] && <span className="text-[var(--wf-text-muted)]">{STATUS_WORD[file.status]}</span>}
        <span className="ml-auto tabular-nums shrink-0">
          <span className="text-[var(--wf-diff-add-text)]">+{adds}</span>{' '}
          <span className="text-[var(--wf-diff-del-text)]">−{dels}</span>
        </span>
      </button>
      {open &&
        (binary || file.hunks.length === 0 ? (
          <p className="px-3 py-3 text-xs text-[var(--wf-text-muted)]">
            {binary ? 'Binary file' : 'The text did not change.'}
          </p>
        ) : (
          <table className="wf-diff w-full table-fixed border-collapse font-mono text-[12px] leading-[1.55] select-text">
            <colgroup>
              <col className="w-14" />
              {split ? (
                <>
                  <col />
                  <col className="w-14" />
                </>
              ) : (
                <col className="w-14" />
              )}
              <col />
            </colgroup>
            {file.hunks.map((h, hi) => (
              <tbody key={hi}>
                <tr>
                  <td colSpan={columns} className="px-3 py-0.5 text-[11px] text-[var(--wf-text-muted)] bg-[var(--wf-bg-secondary)]">
                    Line {h.newStart}
                    {h.header && <span className="ml-3">{h.header}</span>}
                  </td>
                </tr>
                {(split ? pairedRows(h) : unifiedRows(h)).flatMap((r, ri) => {
                  // An unchanged line is one line: its comment goes on the new side.
                  const removed = r.old?.kind === DEL ? r.old : null
                  return [
                    <tr key={ri} className="group/line">
                      {split ? (
                        <>
                          {cell(r.old, r.old?.kind === DEL, hi)}
                          {cell(r.new, false, hi)}
                        </>
                      ) : (
                        <>
                          <LineNumber
                            side={r.old}
                            oldSide={r.old?.kind === DEL}
                            tone={removed ? 'wf-diff-del' : r.new?.kind === ADD ? 'wf-diff-add' : ''}
                            onStart={onComment && removed ? start : undefined}
                          />
                          <LineNumber
                            side={r.new}
                            oldSide={false}
                            tone={removed ? 'wf-diff-del' : r.new?.kind === ADD ? 'wf-diff-add' : ''}
                            onStart={onComment ? start : undefined}
                          />
                          {cell(r.new ?? r.old, !r.new, hi, false)}
                        </>
                      )}
                    </tr>,
                    commentRow(removed, true),
                    commentRow(r.new, false)
                  ]
                })}
              </tbody>
            ))}
          </table>
        ))}
    </div>
  )
})

function LineNumber({
  side,
  oldSide,
  tone,
  onStart
}: {
  side: Side | null
  oldSide: boolean
  tone: string
  onStart?: (side: Side, oldSide: boolean) => void
}) {
  // In the side-by-side view an unchanged line appears twice; only its new
  // side takes comments.
  const base = 'align-top text-right select-none tabular-nums text-[11px] text-[var(--wf-text-muted)]'
  if (!side) return <td className={cn(base, tone, tone === '' && 'wf-diff-none')} />
  return (
    <td className={cn(base, tone)}>
      {onStart ? (
        <button
          type="button"
          onClick={() => onStart(side, oldSide)}
          aria-label={`Comment on line ${side.num}`}
          title="Comment on this line"
          className="relative w-full pr-2 text-right hover:text-[var(--wf-text-primary)] group/num"
        >
          <MessageSquarePlus
            size={12}
            className="absolute left-1 top-1/2 -translate-y-1/2 text-fire-400 opacity-0 group-hover/line:opacity-60 group-hover/num:opacity-100 group-focus-visible/num:opacity-100"
          />
          {side.num}
        </button>
      ) : (
        <span className="pr-2">{side.num}</span>
      )}
    </td>
  )
}

function Code({ tokens, text }: { tokens?: Token[]; text: string }) {
  if (!tokens || tokens.length === 0) return <>{text}</>
  return (
    <>
      {tokens.map((t, i) => (t.cls ? <span key={i} className={t.cls}>{t.text}</span> : t.text))}
    </>
  )
}

function CommentEditor({
  initial,
  label,
  onSave,
  onCancel
}: {
  initial: string
  label: string
  onSave: (text: string) => void
  onCancel: () => void
}) {
  const [text, setText] = useState(initial)
  return (
    <div>
      <textarea
        autoFocus
        value={text}
        aria-label={label}
        placeholder="What should change here?"
        rows={3}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={(e) => {
          e.stopPropagation()
          if (e.key === 'Escape') onCancel()
          if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) onSave(text)
        }}
        className="w-full px-3 py-2 rounded-[var(--wf-radius-md)] text-sm bg-[var(--wf-bg-primary)] border border-[var(--wf-border)] focus:outline-none focus:border-fire-500"
      />
      <div className="flex items-center gap-2 mt-1">
        <button type="button" onClick={() => onSave(text)} className="px-2.5 py-1 text-xs font-medium rounded-[var(--wf-radius-md)] bg-fire-500 text-white hover:bg-fire-400">
          Add comment
        </button>
        <button type="button" onClick={onCancel} className="px-2.5 py-1 text-xs text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]">
          Cancel
        </button>
      </div>
    </div>
  )
}
