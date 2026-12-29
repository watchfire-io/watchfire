import type { ReactNode } from 'react'

/** A titled block of related settings. Global and project settings share it. */
export function SettingsGroup({ title, description, children }: { title?: string; description?: ReactNode; children: ReactNode }) {
  return (
    <section aria-label={title}>
      {title && <h3 className="text-sm font-semibold text-[var(--wf-text-primary)]">{title}</h3>}
      {description && <p className="mt-1 text-xs text-[var(--wf-text-muted)] max-w-[70ch]">{description}</p>}
      <div className={`${title || description ? 'mt-2.5 ' : ''}rounded-[var(--wf-radius-lg)] border border-[var(--wf-border)] divide-y divide-[var(--wf-border)] bg-[var(--wf-bg-secondary)]`}>
        {children}
      </div>
    </section>
  )
}

interface RowProps {
  label: string
  /** The control's id, so that the label names it. */
  htmlFor?: string
  description?: ReactNode
  /** Where the settings search scrolls to. */
  fieldId?: string
  /** The control takes a line of its own. */
  wide?: boolean
  error?: string | null
  children: ReactNode
}

export function SettingsRow({ label, htmlFor, description, fieldId, wide, error, children }: RowProps) {
  const text = (
    <div className="min-w-0 flex-1">
      {htmlFor ? (
        <label htmlFor={htmlFor} className="text-sm font-medium">
          {label}
        </label>
      ) : (
        <span className="text-sm font-medium">{label}</span>
      )}
      {description && <p className="mt-0.5 text-xs text-[var(--wf-text-muted)] max-w-[60ch]">{description}</p>}
    </div>
  )
  return (
    <div data-setting-field-id={fieldId} className="px-4 py-3">
      <div className={wide ? 'space-y-2' : 'flex items-center gap-6'}>
        {text}
        <div className={wide ? '' : 'shrink-0'}>{children}</div>
      </div>
      {error && (
        <p role="alert" className="mt-1.5 text-xs text-[var(--wf-error)]">
          {error}
        </p>
      )}
    </div>
  )
}
