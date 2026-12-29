import { create } from 'zustand'
import { withComment, type DraftComment } from '../lib/diff-rows'

// v12 — what the user is writing about a task, kept while they look at
// another one or close the window.
export interface ReviewDraft {
  message: string
  comments: DraftComment[]
}

interface DraftState {
  drafts: Record<string, ReviewDraft>
  setMessage: (key: string, message: string) => void
  setComment: (key: string, comment: DraftComment) => void
  clear: (key: string) => void
}

export const EMPTY_DRAFT: ReviewDraft = { message: '', comments: [] }
const STORAGE_KEY = 'wf-review-drafts'

export const draftKey = (projectId: string, taskNumber: number): string => `${projectId}:${taskNumber}`

function read(): Record<string, ReviewDraft> | null {
  try {
    return JSON.parse(localStorage.getItem(STORAGE_KEY) ?? '{}') as Record<string, ReviewDraft>
  } catch {
    return null
  }
}

export const useReviewDraftStore = create<DraftState>((set, get) => {
  const put = (key: string, draft: ReviewDraft | null): void => {
    // Another window may have written since: change only this task's draft.
    const drafts = { ...(read() ?? get().drafts) }
    if (!draft || (draft.message === '' && draft.comments.length === 0)) delete drafts[key]
    else drafts[key] = draft
    set({ drafts })
    try {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(drafts))
    } catch {
      /* storage unavailable — the draft lives as long as the window */
    }
  }
  const draft = (key: string): ReviewDraft => get().drafts[key] ?? EMPTY_DRAFT
  return {
    drafts: read() ?? {},
    setMessage: (key, message) => put(key, { ...draft(key), message }),
    setComment: (key, comment) => put(key, { ...draft(key), comments: withComment(draft(key).comments, comment) }),
    clear: (key) => put(key, null)
  }
})
