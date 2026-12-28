import type { ReactNode } from 'react'
import { tabKeyTarget } from '../../lib/project-nav'
import { cn } from '../../lib/utils'

export interface TabItem<K extends string> {
  key: K
  label: string
  extra?: ReactNode
}

interface Props<K extends string> {
  label: string
  items: TabItem<K>[]
  active: K
  onSelect: (key: K) => void
  /** Pages within a tab are quieter than the tabs themselves. */
  small?: boolean
}

/** A row of tabs that arrow keys move through. */
export function Tabs<K extends string>({ label, items, active, onSelect, small }: Props<K>) {
  return (
    <div role="tablist" aria-label={label} className="flex items-center gap-1">
      {items.map((t, i) => {
        const selected = t.key === active
        return (
          <button
            key={t.key}
            type="button"
            role="tab"
            aria-selected={selected}
            tabIndex={selected ? 0 : -1}
            onClick={() => onSelect(t.key)}
            onKeyDown={(e) => {
              const to = tabKeyTarget(e.key, i, items.length)
              if (to < 0) return
              e.preventDefault()
              onSelect(items[to].key)
              const row = e.currentTarget.parentElement
              row?.querySelectorAll<HTMLElement>('[role="tab"]')[to]?.focus()
            }}
            className={cn(
              'flex items-center gap-1.5 font-medium rounded-[var(--wf-radius-md)] transition-colors',
              small ? 'px-2 py-1 text-xs' : 'px-3 py-1.5 text-sm',
              selected
                ? 'bg-[var(--wf-bg-elevated)] text-[var(--wf-text-primary)]'
                : 'text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]'
            )}
          >
            {t.label}
            {t.extra}
          </button>
        )
      })}
    </div>
  )
}

/** A count next to a tab or menu entry. */
export function CountBadge({ count, urgent, title }: { count: number; urgent?: boolean; title: string }) {
  if (count === 0) return null
  return (
    <span
      title={title}
      aria-label={title}
      className={cn(
        'min-w-[18px] px-1 rounded-full text-[11px] leading-[18px] text-center font-semibold tabular-nums',
        urgent ? 'bg-[var(--wf-warning)] text-black' : 'bg-[var(--wf-border)] text-[var(--wf-text-primary)]'
      )}
    >
      {count > 99 ? '99+' : count}
    </span>
  )
}
