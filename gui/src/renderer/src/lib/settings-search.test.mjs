// The settings search, and that everything it finds is really there.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync, readdirSync } from 'node:fs'
import {
  SETTINGS_SEARCH_INDEX as SEARCH_INDEX,
  SETTINGS_CATEGORIES,
  categoryForHash,
  matchCategories,
  matchSearchEntries
} from '../views/Settings/searchIndex.ts'

test('an empty query finds no setting and keeps every category', () => {
  assert.deepEqual(matchSearchEntries('  '), [])
  assert.equal(matchCategories('').length, SETTINGS_CATEGORIES.length)
})

test('every word has to match, in the name or its other names', () => {
  assert.equal(matchSearchEntries('volume')[0].fieldId, 'notifications-volume')
  assert.equal(matchSearchEntries('MUTE')[0].fieldId, 'notifications-quiet-hours')
  assert.deepEqual(matchSearchEntries('auto-merge').map((e) => e.fieldId), ['auto-merge'])
  assert.deepEqual(matchSearchEntries('volume zzz'), [])
  assert.deepEqual(matchCategories('agen').map((c) => c.id), ['agents'])
})

test('every result leads to a category and to a row on the page', () => {
  const dir = new URL('../views/Settings/', import.meta.url)
  const source = readdirSync(dir)
    .filter((f) => f.endsWith('.tsx'))
    .map((f) => readFileSync(new URL(f, dir), 'utf8'))
    .join('\n')
  const categories = SETTINGS_CATEGORIES.map((c) => c.id)
  for (const entry of SEARCH_INDEX) {
    assert.ok(categories.includes(entry.category), entry.category)
    assert.ok(source.includes(`"${entry.fieldId}"`) || source.includes(`'${entry.fieldId}'`), `${entry.fieldId} is on no page`)
  }
  for (const c of categories) assert.ok(SEARCH_INDEX.some((e) => e.category === c), `${c} cannot be found by search`)
})

test('links from before v12 still open the right page', () => {
  assert.equal(categoryForHash('#inbound'), 'integrations')
  assert.equal(categoryForHash('#agent-paths'), 'agents')
  assert.equal(categoryForHash('#general'), 'general')
  assert.equal(categoryForHash('#nope'), null)
  assert.equal(categoryForHash(''), null)
})
