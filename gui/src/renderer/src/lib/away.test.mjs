import { test } from 'node:test'
import assert from 'node:assert/strict'

const minute = 60 * 1000

test('away means having left the app, not a page or a window', async (t) => {
  t.mock.timers.enable({ apis: ['Date'], now: 1_000_000_000 })
  const stored = new Map()
  globalThis.localStorage = {
    getItem: (k) => stored.get(k) ?? null, setItem: (k, v) => stored.set(k, v), removeItem: (k) => stored.delete(k)
  }
  const open = async (name) => {
    const w = new EventTarget()
    globalThis.window = w
    const lib = await import(`./away.ts?${name}`)
    lib.trackAway()
    return { since: lib.awaySince, hide: lib.hideAway, fire: (e) => w.dispatchEvent(new Event(e)) }
  }
  const home = await open('home')
  const project = await open('project')

  t.mock.timers.tick(30 * minute) // in the app all along
  assert.equal(home.since(), 0)

  home.fire('blur') // half an hour in a project's window
  project.fire('focus')
  t.mock.timers.tick(30 * minute)
  project.fire('blur')
  home.fire('focus')
  assert.equal(home.since(), 0)

  home.fire('blur')
  t.mock.timers.tick(5 * minute)
  home.fire('focus')
  assert.equal(home.since(), 0, 'a short while does not count')

  const left = Date.now()
  home.fire('blur')
  t.mock.timers.tick(11 * minute)
  home.fire('focus')
  assert.equal(home.since(), left)
  home.hide()
  assert.equal(home.since(), 0)

  home.fire('pagehide')
  const quit = Date.now()
  t.mock.timers.tick(60 * minute)
  assert.equal((await open('restarted')).since(), quit)
})
