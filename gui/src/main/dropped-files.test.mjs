import { test } from 'node:test'
import assert from 'node:assert/strict'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, utimesSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { keepDropped, safeName } from './dropped-files.ts'

function setup() {
  const root = mkdtempSync(join(tmpdir(), 'wf-drop-'))
  const project = join(root, 'project')
  const desktop = join(root, 'Desktop')
  mkdirSync(project)
  mkdirSync(desktop)
  return { project, desktop, dir: join(root, 'dropped') }
}

test('an image from elsewhere is copied where every agent can read it', () => {
  const { project, desktop, dir } = setup()
  const shot = join(desktop, 'Screenshot 2026-12-29 at 9.41.00\u202fAM.png')
  writeFileSync(shot, 'pixels')
  const [path] = keepDropped([{ path: shot, name: 'Screenshot 2026-12-29 at 9.41.00\u202fAM.png' }], project, dir)
  assert.ok(path.startsWith(dir))
  assert.match(path, /^\S+$/)
  assert.equal(readFileSync(path, 'utf8'), 'pixels')
  assert.ok(existsSync(shot))
})

test('an image of the project, and any other file, keep their own path', () => {
  const { project, desktop, dir } = setup()
  const logo = join(project, 'logo.png')
  const notes = join(desktop, 'notes.txt')
  writeFileSync(logo, 'x')
  writeFileSync(notes, 'x')
  assert.deepEqual(keepDropped([{ path: logo, name: 'logo.png' }, { path: notes, name: 'notes.txt' }], project, dir), [logo, notes])
})

test('a file without a path is written from its bytes; two of one name do not collide', () => {
  const { project, dir } = setup()
  const file = (text) => ({ path: '', name: 'image.png', bytes: new TextEncoder().encode(text) })
  const got = keepDropped([file('a'), file('b')], project, dir)
  assert.deepEqual(got.map((p) => readFileSync(p, 'utf8')), ['a', 'b'])
  assert.throws(() => keepDropped([{ path: '', name: 'image.png' }], project, dir))
})

test('copies older than a week go', () => {
  const { project, dir } = setup()
  mkdirSync(dir)
  const old = join(dir, 'old.png')
  const recent = join(dir, 'recent.png')
  writeFileSync(old, 'x')
  writeFileSync(recent, 'x')
  const then = Date.now() / 1000 - 8 * 24 * 60 * 60
  utimesSync(old, then, then)
  keepDropped([], project, dir)
  assert.equal(existsSync(old), false)
  assert.equal(existsSync(recent), true)
})

test('safeName', () => {
  assert.equal(safeName('a b/../c d.PNG'), 'c-d.PNG')
  assert.equal(safeName('€€.png'), 'file.png')
})
