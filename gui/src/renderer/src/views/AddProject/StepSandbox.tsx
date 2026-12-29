import { cn } from '../../lib/utils'

interface Props {
  on: boolean
  onChange: (on: boolean) => void
}

const CHOICES = [
  {
    on: false,
    title: 'No sandbox',
    text: 'Agents run with your permissions, as they do in your own terminal. They can read and change any file you can.'
  },
  {
    on: true,
    title: 'Sandbox',
    text: 'Agents can write only to the project and to caches, and cannot read your credentials or your Desktop, Documents and Downloads. Some tools may not work in it.'
  }
]

export function StepSandbox({ on, onChange }: Props) {
  return (
    <div className="max-w-md">
      <h3 id="sandbox-question" className="text-sm font-medium">
        Should agents run in a sandbox?
      </h3>
      <div role="radiogroup" aria-labelledby="sandbox-question" className="mt-3 space-y-2">
        {CHOICES.map((c) => (
          <label
            key={c.title}
            className={cn(
              'flex items-start gap-3 p-3 rounded-[var(--wf-radius-md)] border cursor-pointer transition-colors focus-within:ring-2 focus-within:ring-fire-500/50',
              on === c.on ? 'border-fire-500 bg-fire-500/5' : 'border-[var(--wf-border)] hover:border-[var(--wf-text-muted)]'
            )}
          >
            <input type="radio" name="sandbox" checked={on === c.on} onChange={() => onChange(c.on)} className="accent-fire-500 mt-1" />
            <span>
              <span className="block text-sm font-medium">{c.title}</span>
              <span className="block mt-0.5 text-xs text-[var(--wf-text-muted)]">{c.text}</span>
            </span>
          </label>
        ))}
      </div>
      <p className="mt-3 text-xs text-[var(--wf-text-muted)]">You can change this at any time in the project&apos;s settings.</p>
    </div>
  )
}
