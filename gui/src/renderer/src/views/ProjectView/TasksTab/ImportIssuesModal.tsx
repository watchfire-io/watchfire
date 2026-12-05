import { useEffect, useState } from 'react'
import { Github, RefreshCw } from 'lucide-react'
import type { GitHubIssue } from '../../../generated/watchfire_pb'
import { SlidePanel } from '../../../components/ui/SlidePanel'
import { Button } from '../../../components/ui/Button'
import { Input } from '../../../components/ui/Input'
import { Toggle } from '../../../components/ui/Toggle'
import { useToast } from '../../../components/ui/Toast'
import { useTasksStore } from '../../../stores/tasks-store'
import { daemonErrorText } from '../../../lib/finish-actions'
import {
  allSelected,
  importSummary,
  importableNumbers,
  isImportable,
  parseLabels,
  pruneSelection,
  selectedInListOrder,
  toggleAll,
  toggleIssue
} from '../../../lib/issue-import'
import { cn, formatTaskNumber } from '../../../lib/utils'

interface Props {
  open: boolean
  onClose: () => void
  projectId: string
}

/**
 * v11 — import GitHub issues as tasks. The daemon shells out to the `gh`
 * CLI for both the listing and the import, so any failure (gh missing, not
 * authenticated, no GitHub remote) comes back as text and is shown inline.
 *
 * Imported tasks default to DRAFT: issue text is written by other people and
 * becomes an agent prompt, so it should be read before it is made runnable.
 */
export function ImportIssuesModal({ open, onClose, projectId }: Props) {
  const listGitHubIssues = useTasksStore((s) => s.listGitHubIssues)
  const importGitHubIssues = useTasksStore((s) => s.importGitHubIssues)
  const { toast } = useToast()

  const [query, setQuery] = useState('')
  const [labels, setLabels] = useState('')
  // What the user typed (optional) vs what the daemon resolved and listed.
  const [repoInput, setRepoInput] = useState('')
  const [repo, setRepo] = useState('')
  // The repo the current listing came from — the import must target the same.
  const [listedRepoInput, setListedRepoInput] = useState('')
  const [issues, setIssues] = useState<GitHubIssue[] | null>(null)
  const [selected, setSelected] = useState<number[]>([])
  const [status, setStatus] = useState<'draft' | 'ready'>('draft')
  const [includeComments, setIncludeComments] = useState(false)
  const [fetching, setFetching] = useState(false)
  const [importing, setImporting] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const fetchIssues = async () => {
    setFetching(true)
    setError(null)
    try {
      const requestedRepo = repoInput.trim()
      const resp = await listGitHubIssues(projectId, {
        repo: requestedRepo,
        query: query.trim(),
        labels: parseLabels(labels)
      })
      setRepo(resp.repo)
      setListedRepoInput(requestedRepo)
      setIssues(resp.issues)
      setSelected((prev) => pruneSelection(prev, resp.issues))
    } catch (err) {
      setError(daemonErrorText(err))
    } finally {
      setFetching(false)
    }
  }

  // Fetch the default listing when the panel opens; reset when it closes.
  useEffect(() => {
    if (open) {
      void fetchIssues()
    } else {
      setQuery('')
      setLabels('')
      setRepoInput('')
      setListedRepoInput('')
      setRepo('')
      setIssues(null)
      setSelected([])
      setStatus('draft')
      setIncludeComments(false)
      setError(null)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, projectId])

  const list = issues ?? []
  const numbers = selectedInListOrder(list, selected)
  const importableCount = importableNumbers(list).length

  const handleImport = async () => {
    if (numbers.length === 0) return
    setImporting(true)
    setError(null)
    try {
      const resp = await importGitHubIssues(projectId, numbers, {
        // The repo the checklist was fetched from, not a since-edited input.
        repo: listedRepoInput,
        status,
        includeComments
      })
      toast(importSummary(resp.tasks.length, resp.skipped), 'success')
      onClose()
    } catch (err) {
      setError(daemonErrorText(err))
    } finally {
      setImporting(false)
    }
  }

  return (
    <SlidePanel
      open={open}
      onClose={onClose}
      title="Import GitHub Issues"
      footer={
        <>
          <span className="text-xs text-[var(--wf-text-muted)] mr-auto">
            {numbers.length === 0
              ? 'Nothing selected'
              : `${numbers.length} issue${numbers.length === 1 ? '' : 's'} selected`}
          </span>
          <Button variant="ghost" onClick={onClose}>Cancel</Button>
          <Button onClick={handleImport} disabled={importing || numbers.length === 0}>
            {importing
              ? 'Importing...'
              : numbers.length > 1
                ? `Import ${numbers.length} Issues`
                : 'Import'}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-4 h-full">
        <div>
          <Input
            label="Repository (owner/name)"
            id="issue-import-repo"
            value={repoInput}
            onChange={(e) => setRepoInput(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !fetching) void fetchIssues()
            }}
            placeholder="owner/name (optional)"
            spellCheck={false}
          />
          <p className="mt-1.5 text-xs text-[var(--wf-text-muted)]">
            Leave empty to use the project's PR base repo or push remote
          </p>
        </div>

        <form
          className="flex items-end gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            if (!fetching) void fetchIssues()
          }}
        >
          <div className="flex-1 min-w-0">
            <Input
              label="Search"
              id="issue-import-query"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Free-text search (optional)"
            />
          </div>
          <div className="w-40 shrink-0">
            <Input
              label="Labels"
              id="issue-import-labels"
              value={labels}
              onChange={(e) => setLabels(e.target.value)}
              placeholder="bug, help wanted"
            />
          </div>
          <Button type="submit" variant="secondary" disabled={fetching} className="h-[38px]">
            <RefreshCw size={14} className={cn(fetching && 'animate-spin')} />
            Fetch
          </Button>
        </form>

        {repo && (
          <p className="flex items-center gap-1.5 text-xs text-[var(--wf-text-muted)]">
            <Github size={12} className="shrink-0" />
            <span className="font-mono break-all">{repo}</span>
            <span className="shrink-0">· open issues</span>
          </p>
        )}

        {error && (
          <p
            className="rounded-[var(--wf-radius-md)] border border-red-500/30 bg-red-900/20 px-3 py-2 text-xs text-red-300 break-words whitespace-pre-wrap"
            role="alert"
          >
            {error}
          </p>
        )}

        <div className="flex-1 min-h-[200px] overflow-y-auto rounded-[var(--wf-radius-md)] border border-[var(--wf-border)]">
          {issues === null ? (
            <p className="p-4 text-xs text-[var(--wf-text-muted)]">
              {fetching ? 'Fetching issues…' : 'No issues loaded.'}
            </p>
          ) : list.length === 0 ? (
            <p className="p-4 text-xs text-[var(--wf-text-muted)]">No issues match.</p>
          ) : (
            <>
              <label
                className={cn(
                  'flex items-center gap-2 px-3 py-2 border-b border-[var(--wf-border)] text-xs text-[var(--wf-text-secondary)]',
                  importableCount === 0 ? 'opacity-50' : 'cursor-pointer'
                )}
              >
                <input
                  type="checkbox"
                  className="accent-fire-500"
                  checked={allSelected(list, selected)}
                  disabled={importableCount === 0}
                  onChange={() => setSelected(toggleAll(list, selected))}
                />
                Select all ({importableCount})
              </label>
              <ul className="divide-y divide-[var(--wf-border)]/60">
                {list.map((issue) => {
                  const importable = isImportable(issue)
                  return (
                    <li key={issue.number}>
                      <label
                        className={cn(
                          'flex items-start gap-2 px-3 py-2 text-sm',
                          importable
                            ? 'cursor-pointer hover:bg-[var(--wf-bg-elevated)]'
                            : 'opacity-60'
                        )}
                      >
                        <input
                          type="checkbox"
                          className="accent-fire-500 mt-1"
                          checked={importable && selected.includes(issue.number)}
                          disabled={!importable}
                          onChange={() => setSelected(toggleIssue(selected, issue))}
                        />
                        <span className="shrink-0 font-mono text-xs text-[var(--wf-text-muted)] mt-0.5">
                          #{issue.number}
                        </span>
                        <span className="flex-1 min-w-0">
                          <span className="block truncate" title={issue.title}>
                            {issue.title}
                          </span>
                          {issue.labels.length > 0 && (
                            <span className="block truncate text-[11px] text-[var(--wf-text-muted)]">
                              {issue.labels.join(' · ')}
                            </span>
                          )}
                        </span>
                        {!importable && (
                          <span className="shrink-0 px-1.5 py-0.5 rounded-full bg-[var(--wf-bg-elevated)] text-[10px] font-medium text-[var(--wf-text-secondary)]">
                            Imported as {formatTaskNumber(issue.importedTaskNumber)}
                          </span>
                        )}
                      </label>
                    </li>
                  )
                })}
              </ul>
            </>
          )}
        </div>

        <div>
          <label className="block text-sm font-medium text-[var(--wf-text-secondary)] mb-1.5">
            Create as
          </label>
          <div className="flex gap-3">
            {(['draft', 'ready'] as const).map((s) => (
              <label key={s} className="flex items-center gap-2 cursor-pointer">
                <input
                  type="radio"
                  name="issue-import-status"
                  checked={status === s}
                  onChange={() => setStatus(s)}
                  className="accent-fire-500"
                />
                <span className="text-sm">{s === 'draft' ? 'Todo (Draft)' : 'Ready (In Dev)'}</span>
              </label>
            ))}
          </div>
          <p className="mt-1.5 text-xs text-[var(--wf-text-muted)]">
            Issue text is written by other people — review drafts before letting an agent run them.
          </p>
        </div>

        <Toggle
          checked={includeComments}
          onChange={setIncludeComments}
          label="Include comments"
          description="Append each issue's comment thread to the task prompt"
        />
      </div>
    </SlidePanel>
  )
}
