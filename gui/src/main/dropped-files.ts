import { copyFileSync, mkdirSync, readdirSync, realpathSync, rmSync, statSync, writeFileSync } from 'fs'
import { basename, extname, isAbsolute, join, relative } from 'path'

// Files dropped on (or pasted into) an agent's terminal. The agent is handed a
// path, and it must be able to read it: a sandboxed agent cannot read the
// Desktop, where screenshots land, and the file behind a dragged screenshot
// thumbnail is gone moments later. So an image from outside the project is
// copied into a folder every agent can read. Other files keep their own path.

/** A file with a path, or the bytes of one that has none (dragged out of a browser, or on the clipboard). */
export interface DroppedFile {
  path: string
  name: string
  bytes?: Uint8Array
}

const IMAGE = /\.(png|jpe?g|gif|webp|bmp|tiff?|heic)$/i
const KEEP_MS = 7 * 24 * 60 * 60 * 1000

export function isImage(name: string): boolean {
  return IMAGE.test(name)
}

/** A name without the spaces and odd characters screenshot names have. */
export function safeName(name: string): string {
  const ext = extname(name).replace(/[^.A-Za-z0-9]/g, '')
  const stem = basename(name, extname(name))
    .replace(/[^A-Za-z0-9._-]+/g, '-')
    .replace(/^[-.]+|-+$/g, '')
    .slice(0, 60)
  return (stem || 'file') + ext
}

function inside(dir: string, path: string): boolean {
  if (!dir) return false
  try {
    const rel = relative(realpathSync(dir), realpathSync(path))
    return rel !== '' && !rel.startsWith('..') && !isAbsolute(rel)
  } catch {
    return false
  }
}

/** The paths to hand to the agent, one for each file, in order. */
export function keepDropped(files: DroppedFile[], projectDir: string, dir: string, now = Date.now()): string[] {
  mkdirSync(dir, { recursive: true, mode: 0o700 })
  for (const name of readdirSync(dir)) {
    const old = join(dir, name)
    try {
      if (now - statSync(old).mtimeMs > KEEP_MS) rmSync(old, { force: true })
    } catch {
      // Another window removed it.
    }
  }
  return files.map((file, i) => {
    const target = join(dir, `${now}-${i + 1}-${safeName(file.name || basename(file.path))}`)
    if (file.path === '') {
      if (!file.bytes) throw new Error(`${file.name || 'The file'} is empty`)
      writeFileSync(target, file.bytes, { mode: 0o600 })
      return target
    }
    if (!isImage(file.path) || inside(projectDir, file.path)) return file.path
    copyFileSync(file.path, target)
    return target
  })
}
