import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import { sleep, start, until } from './harness.mjs'

let app
before(async () => {
  app = await start()
})
after(() => app?.stop())

/** Nothing sticks out of the window sideways. */
const fits = (page) => page.eval('document.documentElement.scrollWidth <= innerWidth')

test('without projects, the app explains itself and leads to the first one', async () => {
  const page = await app.newPage()
  await page.see('Hand work to coding agents')
  await page.click('Add a project', 'button')
  await until('the next step', async () => !(await page.shows('Hand work to coding agents')))
  assert.deepEqual(page.errors, [])
})

test('every page of a project opens', async () => {
  const { PROJECT_TABS } = await app.load('/src/lib/project-nav.ts')
  const { id } = await app.project('pages')
  const page = await app.newPage(`?project=${id}`)
  for (const { label, pages } of PROJECT_TABS) {
    await page.click(label, '[role=tab]')
    for (const p of pages.length > 1 ? pages : []) {
      await page.click(p.label, '[role=tab], nav button')
      await sleep(200)
      assert.ok(await fits(page), `${label} → ${p.label} is wider than the window`)
      assert.equal(await page.shows('Something went wrong'), false, `${label} → ${p.label} crashed`)
    }
  }
  assert.deepEqual(page.errors, [])
})

test('every category of Settings opens, with all integrations in place', async () => {
  const { SETTINGS_CATEGORIES } = await app.load('/src/views/Settings/searchIndex.ts')
  const page = await app.newPage()
  await page.click('Settings', 'button')
  for (const { label } of SETTINGS_CATEGORIES) {
    await page.click(label, 'aside button')
    await sleep(200)
    assert.equal(await page.shows('Something went wrong'), false, `${label} crashed`)
  }
  await page.click('Integrations', 'aside button')
  for (const name of ['Webhook', 'Slack', 'Discord', 'Telegram', 'GitHub', 'GitLab', 'Bitbucket']) {
    await until(name, () => page.eval(`[...document.querySelectorAll('main, body')].some((e) => e.textContent.includes(${JSON.stringify(name)}))`))
  }
  assert.deepEqual(page.errors, [])
})

test('a change made elsewhere shows at once', async () => {
  const { id } = await app.project('live')
  const page = await app.newPage(`?project=${id}`)
  await page.click('Plan', '[role=tab]')
  await sleep(1000)
  const started = Date.now()
  await app.addTask(id, { title: 'Added from the terminal', prompt: 'x', status: 'draft' })
  await page.see('Added from the terminal', 'body', 3000)
  // Without reported changes this list is read every few seconds.
  assert.ok(Date.now() - started < 1500, `took ${Date.now() - started} ms`)
  assert.deepEqual(page.errors, [])
})

test('many open terminals do not block the rest of the app', async () => {
  const page = await app.newPage()
  const answered = await page.eval(`(async () => {
    const grpc = await import('/src/lib/grpc-client.ts')
    const stop = new AbortController()
    let open = 0
    for (let i = 0; i < 12; i++) {
      void (async () => {
        for await (const _ of grpc.getDaemonClient().subscribeChanges({}, { signal: stop.signal })) open++
      })().catch(() => {})
    }
    await new Promise((r) => setTimeout(r, 1500))
    const answer = await Promise.race([grpc.getProjectClient().listProjects({}).then(() => 'answered'), new Promise((r) => setTimeout(() => r('blocked'), 3000))])
    stop.abort()
    return answer + ' with ' + open + ' open'
  })()`)
  assert.equal(answered, 'answered with 12 open')
})

test('saving inbound settings keeps what the form does not show', async () => {
  const client = app.grpc.getIntegrationsClient()
  await client.saveInboundConfig({ config: { disabled: true, gitHost: 'gitlab', gitHostBaseUrl: 'https://git.example.com', slackClientId: 'A1' } })
  const page = await app.newPage()
  await page.click('Settings', 'button')
  await page.click('Integrations', 'aside button')
  await page.see('Disabled')
  await page.click('Save and restart listening', 'button')
  await page.see('Inbound listener restarted')
  const { config } = await client.getInboundStatus({})
  assert.deepEqual([config.gitHost, config.gitHostBaseUrl, config.slackClientId], ['gitlab', 'https://git.example.com', 'A1'])
})

test('a finished task arrives in the Inbox, and can be reviewed there', async () => {
  const { id } = await app.project('review', { tasks: [{ title: 'Add the answer', prompt: 'write answer.ts' }] })
  const page = await app.newPage()
  await page.see('review')
  await app.grpc.getAgentClient().startAgent({ projectId: id, mode: 'task', taskNumber: 1, rows: 24, cols: 80 })
  await until('the result', async () => (await app.grpc.getReviewClient().listInbox({ projectId: id })).items.some((i) => i.kind === 'review'), 20000)
  await page.click('Inbox', 'aside button')
  await page.see('Add the answer')
  await sleep(300) // the row changes from running to finished
  await page.click('Add the answer')
  await page.see('answer.ts', 'body', 10000)
  await page.see('export const answer = 42')
  assert.ok(await fits(page))
  await page.size(900, 640)
  await sleep(300)
  assert.ok(await fits(page), 'the review is wider than a small window')
  if (process.env.SHOT) await page.shot(process.env.SHOT)
  assert.deepEqual(page.errors, [])
})

test('Home, Inbox, Sessions and Insights each have their own page', async () => {
  const { id } = await app.project('home', { tasks: [{ title: 'Add home', prompt: 'write home.ts' }] })
  const page = await app.newPage()
  const open = (name) => page.click(name, 'aside nav button')
  const check = async (name) => {
    for (const [w, h] of [[900, 640], [1360, 860]]) {
      await page.size(w, h)
      await sleep(200)
      assert.ok(await fits(page), `${name} is wider than the window at ${w}`)
    }
    if (process.env.SHOTS) await page.shot(`${process.env.SHOTS}/${name}.png`)
  }

  await page.see('Projects', 'main h3')
  await open('Inbox')
  await page.see('home: 1 task ready to run', '[aria-label=Next]')

  await app.grpc.getAgentClient().startAgent({ projectId: id, mode: 'task', taskNumber: 1, rows: 24, cols: 80 })
  await until('the result', async () => (await app.grpc.getReviewClient().listInbox({ projectId: id })).items.some((i) => i.kind === 'review'), 20000)
  await page.see('Add home', '[aria-label="To review"]')
  await check('Inbox')
  const back = () => page.see('Add home', 'main [aria-label="To review"] button.block')
  await page.click('Add home', '[aria-label="To review"] button')
  await page.see('home.ts')
  await open('Inbox')
  await back()
  await page.click('Add home', '[aria-label="To review"] button')
  await page.see('home.ts')
  await page.eval(`document.activeElement.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))`)
  await back()

  await app.grpc.getAgentClient().startAgent({ projectId: id, mode: 'chat', rows: 24, cols: 80 })
  await open('Sessions')
  await page.see('Agent at work', 'main li') // the end of its screen
  await page.see('home', 'main li')
  await check('Sessions')

  await open('Insights')
  await page.see('SESSIONS PER DAY')
  await page.see('home', '[aria-label=Projects]')
  await page.see('claude-code', '[aria-label=Agents]')
  await page.click('W', '[aria-label="Chart granularity"] button')
  await page.see('SESSIONS PER WEEK')
  await page.see('SESSIONS PER DAY')
  await check('Insights')

  await open('Home')
  await page.see('SESSIONS PER DAY')
  await page.see('home', '[aria-label=Projects]')
  assert.equal(await page.shows('SESSIONS PER WEEK'), false)
  await check('Home')
  await page.click('result', 'main p button')
  await back()
  assert.deepEqual(page.errors, [])
})
