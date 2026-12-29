// v11.1 — sandbox setting helpers. Imports the real .ts module via node's type stripping.

import { describe, test } from 'node:test'
import assert from 'node:assert/strict'
import {
  effectiveSandboxOn,
  globalSandboxOn,
  globalSandboxValue,
  projectSandboxChoice,
  projectSandboxOptions,
  projectSandboxValue
} from './sandbox.ts'

describe('sandbox settings', () => {
  test('global default is off until it is turned on', () => {
    assert.equal(globalSandboxOn(''), false)
    assert.equal(globalSandboxOn(undefined), false)
    assert.equal(globalSandboxOn('auto'), true)
    assert.equal(globalSandboxOn('bwrap'), true)
    assert.equal(globalSandboxOn('none'), false)
    assert.equal(globalSandboxOn('off'), false)
    assert.equal(globalSandboxValue(true), 'auto')
    assert.equal(globalSandboxValue(false), 'none')
  })

  test('project values map onto the three choices, legacy included', () => {
    assert.equal(projectSandboxChoice('auto'), 'auto')
    assert.equal(projectSandboxChoice(''), 'auto')
    assert.equal(projectSandboxChoice('sandbox-exec'), 'auto')
    assert.equal(projectSandboxChoice('on'), 'on')
    assert.equal(projectSandboxChoice('seatbelt'), 'on')
    assert.equal(projectSandboxChoice('none'), 'none')
    assert.equal(projectSandboxChoice('off'), 'none')
  })

  test('a project following the global setting takes its value; overrides win', () => {
    assert.equal(effectiveSandboxOn('auto', 'none'), false)
    assert.equal(effectiveSandboxOn('auto', 'auto'), true)
    assert.equal(effectiveSandboxOn('on', 'none'), true)
    assert.equal(effectiveSandboxOn('none', 'auto'), false)
  })

  test('a choice that equals the global setting follows it', () => {
    assert.equal(projectSandboxValue(false, 'none'), 'auto')
    assert.equal(projectSandboxValue(true, undefined), 'on')
    assert.equal(projectSandboxValue(false, 'auto'), 'none')
    assert.equal(projectSandboxValue(true, 'auto'), 'auto')
  })

  test('the follow-global option names what the global setting is', () => {
    assert.equal(projectSandboxOptions('none')[0].label, 'Like the global setting (off)')
    assert.equal(projectSandboxOptions('auto')[0].label, 'Like the global setting (on)')
  })
})
