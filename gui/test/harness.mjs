// Runs the real interface against a real daemon, for the rendered tests: a
// daemon with a home of its own and a scripted agent, the renderer served by
// Vite, and a headless Chrome driven over its debugging protocol. Nothing of
// the user's Watchfire is read or touched, and no coding agent is started.
import { execFileSync, spawn } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import react from '@vitejs/plugin-react'
import { createServer } from 'vite'

const gui = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const repo = path.dirname(gui)
export const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

export async function until(what, check, ms = 15000) {
  const end = Date.now() + ms
  for (;;) {
    const got = await check()
    if (got) return got
    if (Date.now() > end) throw new Error(`timed out waiting for ${what}`)
    await sleep(100)
  }
}

const chromes = [
  process.env.CHROME_PATH,
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/usr/bin/google-chrome',
  '/usr/bin/chromium',
  '/usr/bin/chromium-browser'
]

// Does what a task asks for in its prompt: "write <file>", then reports it done.
const agentScript = `#!/bin/sh
n=$(basename "$PWD"); task="$WATCHFIRE_PROJECT_ROOT/.watchfire/tasks/$n.yaml"
echo "Agent at work"
[ -f "$task" ] || exec sleep 600
file=$(sed -n 's/.*write \\([a-z.]*\\).*/\\1/p' "$task" | head -1)
echo "export const answer = 42" > "$file"
git add -A; git commit -qm "Add $file"
sed "s/^status: ready/status: done/" "$task" > "$task.new"; echo "success: true" >> "$task.new"; mv "$task.new" "$task"
exec sleep 600
`

export async function start() {
  const cleanup = []
  const stop = async () => {
    // A step that hangs must not keep the rest from being cleaned up.
    for (const f of cleanup.reverse()) await Promise.race([Promise.resolve().then(f).catch(() => {}), sleep(10000)])
  }
  try {
    return await startAll(cleanup, stop)
  } catch (err) {
    await stop()
    throw err
  }
}

async function startAll(cleanup, stop) {
  const chrome = chromes.find((p) => p && existsSync(p))
  if (!chrome) throw new Error('Chrome not found; set CHROME_PATH')

  const home = realpathSync(mkdtempSync(path.join(tmpdir(), 'watchfire-gui-test-')))
  cleanup.push(() => rmSync(home, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 }))
  const bin = path.join(home, 'bin')
  mkdirSync(bin)
  mkdirSync(path.join(home, '.watchfire'))
  let daemonPath = process.env.WATCHFIRE_DAEMON
  if (!daemonPath) {
    daemonPath = path.join(bin, 'watchfired')
    // Without cgo there is no tray icon.
    execFileSync('go', ['build', '-o', daemonPath, './cmd/watchfired'], { cwd: repo, env: { ...process.env, CGO_ENABLED: '0' }, stdio: 'inherit' })
  }
  writeFileSync(path.join(bin, 'claude'), agentScript, { mode: 0o755 })
  writeFileSync(
    path.join(home, '.watchfire', 'settings.yaml'),
    `version: 1\nagents:\n  claude-code:\n    path: ${bin}/claude\ndefaults:\n  default_agent: claude-code\n  default_sandbox: none\nupdates:\n  check_on_startup: false\n`
  )
  // The port for incoming webhooks is a fixed one; a daemon in use has it.
  writeFileSync(path.join(home, '.watchfire', 'integrations.yaml'), 'version: 1\ninbound:\n  disabled: true\n')

  const env = {
    PATH: `${bin}:/usr/bin:/bin:/usr/local/bin:/opt/homebrew/bin`,
    HOME: home,
    TERM: 'xterm-256color',
    LANG: 'en_US.UTF-8',
    GIT_CONFIG_NOSYSTEM: '1',
    GIT_AUTHOR_NAME: 'Test',
    GIT_AUTHOR_EMAIL: 'test@example.com',
    GIT_COMMITTER_NAME: 'Test',
    GIT_COMMITTER_EMAIL: 'test@example.com'
  }
  const daemon = spawn(daemonPath, ['--foreground'], { env, cwd: home, stdio: 'ignore' })
  cleanup.push(async () => {
    const gone = new Promise((r) => daemon.once('exit', r))
    if (daemon.exitCode === null) {
      daemon.kill('SIGTERM')
      await Promise.race([gone, sleep(8000).then(() => daemon.kill('SIGKILL'))])
    }
  })
  const infoFile = path.join(home, '.watchfire', 'daemon.yaml')
  const info = await until('the daemon', () => {
    if (!existsSync(infoFile)) return null
    const text = readFileSync(infoFile, 'utf8')
    const field = (k) => (text.match(new RegExp(`^${k}: *"?([^"\\n]*)`, 'm')) ?? [])[1]
    return field('port') && field('token') ? { host: 'localhost', port: Number(field('port')), pid: Number(field('pid')), started_at: '', token: field('token') } : null
  })

  const renderer = path.join(gui, 'src/renderer')
  const vite = await createServer({
    configFile: false,
    root: renderer,
    cacheDir: path.join(home, 'vite'),
    logLevel: 'error',
    css: { postcss: gui },
    server: { port: 0, host: 'localhost', watch: null, hmr: false },
    plugins: [react(), { name: 'bridge', transformIndexHtml: () => [{ tag: 'script', children: bridge(info), injectTo: 'head-prepend' }] }]
  })
  await vite.listen()
  cleanup.push(() => vite.close())
  const url = vite.resolvedUrls.local[0]

  // The app's own client code, for what the tests set up and look up.
  const grpc = await vite.ssrLoadModule('/src/lib/grpc-client.ts')
  grpc.initTransport(info.port, '127.0.0.1', info.token)
  const load = (file) => vite.ssrLoadModule(file)

  // In the app, the main process follows the daemon and tells the windows.
  const follow = new AbortController()
  cleanup.push(() => follow.abort())
  const pages = new Set()
  let live = false
  const tell = (c) => Promise.all([...pages].map((p) => p.eval(`window.__change?.(${JSON.stringify(c)})`)))
  void (async () => {
    for await (const c of grpc.getDaemonClient().subscribeChanges({}, { signal: follow.signal })) {
      live = true
      await tell({ live, projectId: c.projectId, topics: c.topics })
    }
  })().catch(() => {})
  await until('the change stream', () => live)

  const browser = spawn(
    chrome,
    ['--headless=new', '--remote-debugging-port=0', '--no-first-run', '--disable-gpu', ...(process.env.CI ? ['--no-sandbox'] : []), `--user-data-dir=${path.join(home, 'chrome')}`, 'about:blank'],
    { stdio: ['ignore', 'ignore', 'pipe'] }
  )
  cleanup.push(async () => {
    const gone = new Promise((r) => browser.once('exit', r))
    browser.kill()
    await Promise.race([gone, sleep(3000)])
  })
  const debug = await new Promise((resolve, reject) => {
    let out = ''
    browser.once('exit', () => reject(new Error(`Chrome ended: ${out.slice(-500)}`)))
    browser.stderr.on('data', (d) => {
      const m = (out += d).match(/ws:\/\/([^/]+)\//)
      if (m) resolve(m[1])
    })
  })

  const newPage = async (query = '') => {
    const target = await (await fetch(`http://${debug}/json/new?about:blank`, { method: 'PUT' })).json()
    const page = await connect(target.webSocketDebuggerUrl)
    pages.add(page)
    await page.goto(url + query)
    return page
  }

  const project = async (name, { tasks = [] } = {}) => {
    const dir = path.join(home, name)
    mkdirSync(dir)
    const git = (...args) => execFileSync('git', args, { cwd: dir, env })
    git('init', '-qb', 'main')
    writeFileSync(path.join(dir, 'README.md'), `# ${name}\n`)
    git('add', '-A')
    git('commit', '-qm', 'Start')
    const p = await grpc.getProjectClient().createProject({ path: dir, name, autoMerge: true, autoDeleteBranch: true, autoStartTasks: true })
    for (const t of tasks) await addTask(p.projectId, t)
    return { id: p.projectId, dir }
  }
  const addTask = (projectId, t) => grpc.getTaskClient().createTask({ projectId, status: 'ready', acceptanceCriteria: '', ...t })

  return { stop, newPage, project, addTask, load, grpc, home }
}

// What the preload script offers the page in the app.
function bridge(info) {
  return `(() => {
    const info = ${JSON.stringify(info)}
    const known = {
      getDaemonInfo: async () => info, ensureDaemon: async () => info, getVersion: async () => '0.0.0',
      checkCLIStatus: async () => ({ needed: false, reason: 'none' }), listProjectWindows: async () => [], listDigests: async () => [],
      checkProjectExists: async () => false, isDaemonLive: async () => true,
      onDaemonChange: (f) => { window.__change = f; return () => {} }
    }
    window.watchfire = new Proxy(known, { get: (t, k) => t[k] ?? (() => (/^(on|off)/.test(String(k)) ? () => {} : Promise.resolve(null))) })
  })()`
}

async function connect(wsUrl) {
  const ws = new WebSocket(wsUrl)
  await new Promise((resolve, reject) => {
    ws.onopen = resolve
    ws.onerror = reject
  })
  const waiting = new Map()
  const errors = []
  let next = 0
  ws.onmessage = (e) => {
    const m = JSON.parse(e.data)
    if (m.id) {
      waiting.get(m.id)?.(m)
      waiting.delete(m.id)
    } else if (m.method === 'Runtime.exceptionThrown') {
      errors.push(m.params.exceptionDetails.exception?.description ?? m.params.exceptionDetails.text)
    } else if (m.method === 'Runtime.consoleAPICalled' && m.params.type === 'error') {
      errors.push(m.params.args.map((a) => a.value ?? a.description).join(' '))
    }
  }
  ws.onclose = () => {
    for (const answer of waiting.values()) answer({ error: { message: 'Chrome closed the page' } })
    waiting.clear()
  }
  const send = (method, params = {}) =>
    new Promise((resolve, reject) => {
      if (ws.readyState !== WebSocket.OPEN) return reject(new Error(`${method}: Chrome closed the page`))
      const id = ++next
      waiting.set(id, (m) => (m.error ? reject(new Error(`${method}: ${m.error.message}`)) : resolve(m.result)))
      ws.send(JSON.stringify({ id, method, params }))
    })
  await send('Runtime.enable')
  await send('Page.enable')

  const page = {
    errors,
    async eval(expression) {
      const r = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true })
      if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description ?? r.exceptionDetails.text)
      return r.result.value
    },
    async goto(to) {
      await page.size(1360, 860)
      await send('Page.navigate', { url: to })
      await page.see('', '#root > *', 60000)
    },
    size: (width, height) => send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: false }),
    /** Waits until an element that matches shows the text. */
    async see(text, selector = 'body', ms = 15000) {
      const found = `[...document.querySelectorAll(${JSON.stringify(selector)})].some((e) => e.innerText.includes(${JSON.stringify(text)}))`
      try {
        await until(`“${text}”`, () => page.eval(found), ms)
      } catch (err) {
        throw new Error(`${err.message}; the page shows:\n${await page.eval('document.body.innerText.slice(0, 1500)')}\n${errors.join('\n')}`)
      }
    },
    shows: (text) => page.eval(`document.body.innerText.includes(${JSON.stringify(text)})`),
    /** Clicks the smallest visible control with the text, or a selector. */
    async click(text, selector = 'button, a, [role=button], [role=tab], summary, li') {
      const find = `(() => {
        const label = (e) => (e.innerText || e.getAttribute('aria-label') || '').trim()
        const e = [...document.querySelectorAll(${JSON.stringify(selector)})]
          .filter((e) => e.offsetParent && !e.disabled && label(e).includes(${JSON.stringify(text)}))
          .sort((a, b) => label(a).length - label(b).length)[0]
        if (!e) return null
        e.scrollIntoView({ block: 'nearest' })
        const b = e.getBoundingClientRect()
        return [b.x + b.width / 2, b.y + b.height / 2]
      })()`
      // Where it is once it stays there: what loads around it can move it.
      let last = ''
      const settled = async () => {
        const at = await page.eval(find)
        const same = at !== null && String(at) === last
        last = String(at)
        return same ? at : null
      }
      const [x, y] = await until(`a control “${text}”`, settled).catch(async (err) => {
        throw new Error(`${err.message}; the page shows:\n${await page.eval('document.body.innerText.slice(0, 1500)')}`)
      })
      for (const type of ['mouseMoved', 'mousePressed', 'mouseReleased']) {
        await send('Input.dispatchMouseEvent', { type, x, y, button: type === 'mouseMoved' ? 'none' : 'left', clickCount: 1 })
      }
      await sleep(150)
    },
    async type(text, selector) {
      if (selector) await page.eval(`document.querySelector(${JSON.stringify(selector)}).focus()`)
      await send('Input.insertText', { text })
    },
    async shot(file) {
      const r = await send('Page.captureScreenshot', { format: 'png' })
      writeFileSync(file, Buffer.from(r.data, 'base64'))
    }
  }
  return page
}
