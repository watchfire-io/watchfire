import { test } from 'node:test'
import assert from 'node:assert/strict'
import { carriesFiles, quotePath } from './terminal-files.ts'

test('paths are escaped as a terminal does', () => {
  assert.equal(quotePath('/a/b-c_d.png'), '/a/b-c_d.png')
  assert.equal(quotePath("/a/it's (1) $x.png"), "/a/it\\'s\\ \\(1\\)\\ \\$x.png")
  assert.equal(quotePath('/a/ação.png'), '/a/ação.png')
  assert.equal(quotePath('C:\\My Files\\a.png', true), '"C:\\My Files\\a.png"')
})

test('only a drag of files counts', () => {
  assert.equal(carriesFiles(['text/plain']), false)
  assert.equal(carriesFiles(['Files']), true)
  assert.equal(carriesFiles(undefined), false)
})
