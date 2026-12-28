import { test } from 'node:test'
import assert from 'node:assert/strict'
import { filterPalette } from './palette.ts'

const entries = [
  { id: '1', label: 'Fix login page', hint: '#0042', group: 'Tasks' },
  { id: '2', label: 'Settings', keywords: 'preferences', group: 'Go to' },
  { id: '3', label: 'Reset settings page', group: 'Tasks' }
]
const ids = (q) => filterPalette(entries, q).map((e) => e.id)

test('nothing typed keeps the order', () => assert.deepEqual(ids(''), ['1', '2', '3']))
test('a match at the start comes first', () => assert.deepEqual(ids('sett'), ['2', '3']))
test('every word has to match, in label, hint or keywords', () => {
  assert.deepEqual(ids('login 42'), ['1'])
  assert.deepEqual(ids('preferences'), ['2'])
  assert.deepEqual(ids('login settings'), [])
})
test('letters in order find it too', () => assert.deepEqual(ids('stgs')[0], '2'))
