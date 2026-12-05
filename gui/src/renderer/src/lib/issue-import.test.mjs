// v11 — GitHub issue import selection logic. Imports the real .ts module via
// node's type stripping.

import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import {
  isImportable,
  importableNumbers,
  toggleIssue,
  allSelected,
  toggleAll,
  pruneSelection,
  selectedInListOrder,
  parseLabels,
  importSummary
} from './issue-import.ts'

const fresh = (number) => ({ number, importedTaskNumber: 0 })
const imported = (number, task) => ({ number, importedTaskNumber: task })
const issues = [fresh(12), imported(15, 3), fresh(20), fresh(31)]

describe('issue import selection', () => {
  test('already-imported issues are not importable', () => {
    assert.equal(isImportable(fresh(1)), true)
    assert.equal(isImportable(imported(1, 9)), false)
    assert.deepEqual(importableNumbers(issues), [12, 20, 31])
  })

  test('toggle adds and removes', () => {
    assert.deepEqual(toggleIssue([], fresh(12)), [12])
    assert.deepEqual(toggleIssue([12, 20], fresh(12)), [20])
  })

  test('toggling an imported issue is a no-op', () => {
    const selected = [12]
    assert.equal(toggleIssue(selected, imported(15, 3)), selected)
  })

  test('select all covers only importable issues and toggles back to none', () => {
    assert.equal(allSelected(issues, []), false)
    const all = toggleAll(issues, [20])
    assert.deepEqual(all, [12, 20, 31])
    assert.equal(allSelected(issues, all), true)
    assert.deepEqual(toggleAll(issues, all), [])
  })

  test('nothing importable: select-all is never "all selected"', () => {
    const only = [imported(1, 2), imported(3, 4)]
    assert.equal(allSelected(only, []), false)
    assert.deepEqual(toggleAll(only, []), [])
    assert.equal(allSelected([], []), false)
  })

  test('a re-fetch drops selections that vanished or became imported', () => {
    const next = [fresh(12), imported(20, 8)]
    assert.deepEqual(pruneSelection([12, 20, 31], next), [12])
  })

  test('numbers are sent in list order, whatever the click order', () => {
    assert.deepEqual(selectedInListOrder(issues, [31, 12]), [12, 31])
    assert.deepEqual(selectedInListOrder(issues, [15]), []) // imported never sent
  })

  test('labels: comma separated, trimmed, de-duplicated', () => {
    assert.deepEqual(parseLabels('bug, help wanted ,bug,,'), ['bug', 'help wanted'])
    assert.deepEqual(parseLabels('   '), [])
    assert.deepEqual(parseLabels(''), [])
  })

  test('summary', () => {
    assert.equal(importSummary(1, []), 'Imported 1 issue')
    assert.equal(importSummary(3, []), 'Imported 3 issues')
    assert.equal(importSummary(2, [15, 20]), 'Imported 2 issues · skipped #15 #20 (already imported)')
  })
})
