import { test } from 'node:test'
import assert from 'node:assert/strict'
import { countLines, pairedRows, unifiedRows, withComment } from './diff-rows.ts'

const hunk = {
  oldStart: 10,
  newStart: 20,
  lines: [
    { kind: 0, text: 'a' },
    { kind: 2, text: 'b' },
    { kind: 2, text: 'c' },
    { kind: 1, text: 'B' },
    { kind: 0, text: 'd' }
  ]
}

test('numbers run on each side by themselves', () => {
  const rows = unifiedRows(hunk)
  assert.deepEqual(rows.map((r) => [r.old?.num, r.new?.num]), [[10, 20], [11, undefined], [12, undefined], [undefined, 21], [13, 22]])
})

test('side by side pairs removed lines with the added ones after them', () => {
  const rows = pairedRows(hunk)
  assert.deepEqual(rows.map((r) => [r.old?.text, r.new?.text]), [['a', 'a'], ['b', 'B'], ['c', undefined], ['d', 'd']])
  assert.equal(rows[1].new.index, 3)
})

test('a comment is replaced per line and side, and removed when emptied', () => {
  const at = { path: 'x', line: 3, oldSide: false, code: 'k' }
  let c = withComment([], { ...at, text: 'one' })
  c = withComment(c, { ...at, oldSide: true, text: 'other side' })
  c = withComment(c, { ...at, text: 'two' })
  assert.deepEqual(c.map((x) => x.text), ['other side', 'two'])
  assert.equal(withComment(c, { ...at, text: ' ' }).length, 1)
})

test('counts', () => assert.deepEqual(countLines([hunk]), { adds: 1, dels: 2, total: 5 }))
