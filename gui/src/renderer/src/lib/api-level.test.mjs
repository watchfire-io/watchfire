// v11 — old-daemon gate. Imports the real .ts module via node's type
// stripping, same as qr.test.mjs / telegram-pairing.test.mjs.

import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import {
  SESSIONS_API_LEVEL,
  DAEMON_OUTDATED_MESSAGE,
  supportsSessions,
  daemonIsOutdated
} from './api-level.ts'

describe('api-level gate', () => {
  test('a v11 daemon (or newer) supports sessions', () => {
    assert.equal(SESSIONS_API_LEVEL, 11)
    assert.equal(supportsSessions(11), true)
    assert.equal(supportsSessions(12), true)
  })

  test('a pre-v11 daemon reports 0 and supports nothing new', () => {
    assert.equal(supportsSessions(0), false)
    assert.equal(supportsSessions(10), false)
  })

  test('an unknown level (not read yet) hides the new surfaces…', () => {
    assert.equal(supportsSessions(null), false)
    assert.equal(supportsSessions(undefined), false)
  })

  test('…but shows no banner: only a KNOWN old level is "outdated"', () => {
    assert.equal(daemonIsOutdated(null), false)
    assert.equal(daemonIsOutdated(undefined), false)
    assert.equal(daemonIsOutdated(0), true)
    assert.equal(daemonIsOutdated(10), true)
    assert.equal(daemonIsOutdated(11), false)
  })

  test('supported and outdated are never both true', () => {
    for (const level of [null, undefined, 0, 5, 10, 11, 12]) {
      assert.equal(supportsSessions(level) && daemonIsOutdated(level), false)
    }
  })

  test('banner copy', () => {
    assert.equal(
      DAEMON_OUTDATED_MESSAGE,
      'The Watchfire daemon is older than this app — restart it to use sessions.'
    )
  })
})
