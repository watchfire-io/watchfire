import type { Terminal } from '@xterm/xterm'

/** Escapes a path the way a terminal does when a file is dropped on it. */
export function quotePath(path: string, windows = false): string {
  if (windows) return /\s/.test(path) ? `"${path}"` : path
  return path.replace(/[^\w@%+=:,./\u0080-\uffff-]/g, '\\$&')
}

/** True for a drag that carries files; dragging a task or a tab does not. */
export function carriesFiles(types: readonly string[] | undefined): boolean {
  return types?.includes('Files') ?? false
}

interface Options {
  /** False while nothing reads what is typed. */
  enabled: () => boolean
  /**
   * The project of the agent in this terminal: images are then put where the
   * agent can read them. Null for a shell, which gets the paths themselves.
   */
  agentProjectDir: () => string | null
  onError: (message: string) => void
}

/**
 * Lets files be dropped on a terminal, and images be pasted into it. Every
 * file goes in as a paste of its own: that is how agents recognise an image.
 */
export function acceptFiles(container: HTMLElement, term: Terminal, opts: Options): () => void {
  const insert = async (files: File[]): Promise<void> => {
    try {
      const dropped = await Promise.all(
        files.map(async (file) => {
          const path = window.watchfire.getPathForFile(file)
          return path !== ''
            ? { path, name: file.name }
            : { path: '', name: file.name || 'image.png', bytes: new Uint8Array(await file.arrayBuffer()) }
        })
      )
      const project = opts.agentProjectDir()
      const paths =
        project === null && dropped.every((d) => d.path !== '')
          ? dropped.map((d) => d.path)
          : await window.watchfire.keepDroppedFiles(dropped, project ?? '')
      if (!opts.enabled()) return
      const windows = navigator.userAgent.includes('Windows')
      for (const path of paths) term.paste(quotePath(path, windows) + ' ')
      term.focus()
    } catch (err) {
      opts.onError(`Could not add the file: ${err instanceof Error ? err.message : String(err)}`)
    }
  }

  const mark = (on: boolean): void => {
    container.style.outline = on ? '2px dashed var(--wf-fire)' : ''
    container.style.outlineOffset = on ? '-4px' : ''
  }
  const over = (e: DragEvent): void => {
    if (!carriesFiles(e.dataTransfer?.types)) return
    e.preventDefault()
    e.stopPropagation()
    const ok = opts.enabled()
    e.dataTransfer!.dropEffect = ok ? 'copy' : 'none'
    mark(ok)
  }
  const leave = (e: DragEvent): void => {
    if (!container.contains(e.relatedTarget as Node | null)) mark(false)
  }
  const drop = (e: DragEvent): void => {
    mark(false)
    if (!carriesFiles(e.dataTransfer?.types)) return
    e.preventDefault()
    e.stopPropagation()
    const files = [...e.dataTransfer!.files]
    if (files.length > 0 && opts.enabled()) void insert(files)
  }
  // Text is left to xterm, also when a copied picture comes along with it, as
  // it does from a spreadsheet.
  const paste = (e: ClipboardEvent): void => {
    const files = [...(e.clipboardData?.files ?? [])]
    if (files.length === 0 || e.clipboardData?.getData('text/plain')) return
    e.preventDefault()
    e.stopPropagation()
    if (opts.enabled()) void insert(files)
  }

  container.addEventListener('dragover', over, true)
  container.addEventListener('dragleave', leave, true)
  container.addEventListener('drop', drop, true)
  container.addEventListener('paste', paste, true)
  return () => {
    mark(false)
    container.removeEventListener('dragover', over, true)
    container.removeEventListener('dragleave', leave, true)
    container.removeEventListener('drop', drop, true)
    container.removeEventListener('paste', paste, true)
  }
}

/** A file dropped anywhere else would replace the whole window with itself. */
export function ignoreStrayFiles(): void {
  const stop = (e: DragEvent): void => {
    if (!carriesFiles(e.dataTransfer?.types)) return
    e.preventDefault()
    if (e.type === 'dragover') e.dataTransfer!.dropEffect = 'none'
  }
  window.addEventListener('dragover', stop)
  window.addEventListener('drop', stop)
}
