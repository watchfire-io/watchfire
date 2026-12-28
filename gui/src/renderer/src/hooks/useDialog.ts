import { useEffect, useRef, type RefObject } from 'react'

const FOCUSABLE =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), summary, [contenteditable="true"], [tabindex]:not([tabindex="-1"])'

// Open dialogs, innermost last: Escape and Tab belong to the last one only.
const stack: symbol[] = []

/** True while any dialog is open, for page-wide shortcuts. */
export function dialogOpen(): boolean {
  return stack.length > 0
}

/**
 * What a dialog owes the keyboard: focus moves in, stays in, and returns to
 * where it was; Escape closes. Put the ref on the element with role="dialog".
 */
export function useDialog(open: boolean, onClose: () => void): RefObject<HTMLDivElement | null> {
  const ref = useRef<HTMLDivElement | null>(null)
  const close = useRef(onClose)
  close.current = onClose

  useEffect(() => {
    if (!open) return
    const id = Symbol('dialog')
    stack.push(id)
    const before = document.activeElement as HTMLElement | null
    const inside = (): HTMLElement[] =>
      Array.from(ref.current?.querySelectorAll<HTMLElement>(FOCUSABLE) ?? []).filter((el) => el.offsetParent !== null)
    if (!ref.current?.contains(document.activeElement)) ref.current?.focus()

    const onKey = (e: KeyboardEvent): void => {
      if (stack[stack.length - 1] !== id) return
      if (e.key === 'Escape') {
        e.preventDefault()
        close.current()
        return
      }
      if (e.key !== 'Tab') return
      const els = inside()
      if (els.length === 0) {
        e.preventDefault()
        return
      }
      const active = document.activeElement as HTMLElement | null
      const at = active ? els.indexOf(active) : -1
      if (e.shiftKey && at <= 0) {
        e.preventDefault()
        els[els.length - 1].focus()
      } else if (!e.shiftKey && (at === els.length - 1 || !ref.current?.contains(active))) {
        e.preventDefault()
        els[0].focus()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('keydown', onKey)
      stack.splice(stack.indexOf(id), 1)
      if (before?.isConnected) before.focus()
    }
  }, [open])

  return ref
}
