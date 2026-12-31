import { existsSync, readFileSync } from 'fs'
import { join, resolve } from 'path'
import { homedir } from 'os'
import { spawn, execSync } from 'child_process'
import { createConnection } from 'net'
import { parse } from 'yaml'
import { app } from 'electron'
import { loginShellEnv } from './login-shell'

export interface DaemonInfo {
  host: string
  port: number
  pid: number
  started_at: string
  /** Bearer token for every RPC (v12+); absent from an older daemon. */
  token?: string
}

const DAEMON_YAML = join(homedir(), '.watchfire', 'daemon.yaml')

/** Read daemon.yaml to get connection info */
export function getDaemonInfo(): DaemonInfo | null {
  try {
    if (!existsSync(DAEMON_YAML)) return null
    const raw = readFileSync(DAEMON_YAML, 'utf-8')
    const info = parse(raw) as DaemonInfo
    if (!info.port) return null

    // Verify the process is actually running
    try {
      process.kill(info.pid, 0)
      return info
    } catch {
      return null
    }
  } catch {
    return null
  }
}

/** Ensure daemon is running, start it if not */
export async function ensureDaemon(): Promise<DaemonInfo> {
  const existing = getDaemonInfo()
  if (existing) return existing

  // Try to find and start the daemon binary
  const daemonPath = findDaemonBinary()
  if (!daemonPath) {
    throw new Error('watchfired binary not found')
  }

  // Start daemon in background with the user's full shell environment.
  // Without this, macOS GUI apps pass a minimal env that breaks agent auth.
  // Shares the cached login-shell env with the in-app terminal (issue #32)
  // so we only pay the login-shell exec cost once per Electron process.
  const env = await loginShellEnv()
  const child = spawn(daemonPath, [], {
    detached: true,
    stdio: 'ignore',
    env: env as NodeJS.ProcessEnv
  })
  child.unref()

  // Wait for daemon to be ready (daemon.yaml + port accepting connections)
  for (let i = 0; i < 50; i++) {
    await sleep(100)
    const info = getDaemonInfo()
    if (info) {
      // Verify the port is actually accepting connections
      const ready = await waitForPort(info.port, 2000)
      if (ready) return info
    }
  }

  throw new Error('Daemon failed to start within timeout')
}

const DAEMON_BINARY = process.platform === 'win32' ? 'watchfired.exe' : 'watchfired'

function findDaemonBinary(): string | null {
  // 0. Dev mode: prefer this checkout's own build. Otherwise a released
  // daemon on PATH is started in its place, and the app under development
  // talks to an older daemon ("daemon is older than this app").
  if (!app.isPackaged) {
    const candidates = [
      resolve(process.cwd(), '..', 'build', DAEMON_BINARY),
      resolve(process.cwd(), 'build', DAEMON_BINARY),
      resolve(app.getAppPath(), '..', 'build', DAEMON_BINARY),
      resolve(app.getAppPath(), '..', '..', 'build', DAEMON_BINARY)
    ]
    for (const c of candidates) {
      if (existsSync(c)) return c
    }
  }

  // 1. Try PATH
  try {
    const find = process.platform === 'win32' ? 'where' : 'which'
    const p = execSync(`${find} ${DAEMON_BINARY}`, { encoding: 'utf-8' }).trim().split(/\r?\n/)[0]
    if (p && existsSync(p)) return p
  } catch { /* not in PATH */ }

  // 2. Try relative to this executable (bundled in app or dev mode)
  const exePath = app.isPackaged
    ? join(process.resourcesPath, DAEMON_BINARY)
    : resolve(app.getAppPath(), '..', '..', 'build', DAEMON_BINARY)
  if (existsSync(exePath)) return exePath

  // 3. Try ./build/watchfired from cwd
  const buildPath = join(process.cwd(), 'build', DAEMON_BINARY)
  if (existsSync(buildPath)) return buildPath

  // 4. Try ../build/watchfired (if cwd is gui/)
  const parentBuild = resolve(process.cwd(), '..', 'build', DAEMON_BINARY)
  if (existsSync(parentBuild)) return parentBuild

  // 5. /opt/homebrew/bin fallback (Apple Silicon Homebrew)
  if (existsSync('/opt/homebrew/bin/watchfired')) return '/opt/homebrew/bin/watchfired'

  // 6. /usr/local/bin fallback
  if (existsSync('/usr/local/bin/watchfired')) return '/usr/local/bin/watchfired'

  return null
}

/** Stop the running daemon by sending SIGTERM and waiting for it to exit */
export async function stopDaemon(): Promise<void> {
  const info = getDaemonInfo()
  if (!info) return

  try {
    process.kill(info.pid, 'SIGTERM')
  } catch {
    return // process already gone
  }

  // Poll until daemon is gone (max 35s: it finishes a merge in progress)
  for (let i = 0; i < 350; i++) {
    await sleep(100)
    if (!getDaemonInfo()) return
  }
}

function sleep(ms: number): Promise<void> {
  return new Promise((r) => setTimeout(r, ms))
}

/** Check if a port is accepting TCP connections, with a timeout. */
function waitForPort(port: number, timeoutMs: number): Promise<boolean> {
  return new Promise((resolve) => {
    const deadline = Date.now() + timeoutMs

    function attempt(): void {
      if (Date.now() >= deadline) {
        resolve(false)
        return
      }
      const socket = createConnection({ host: '127.0.0.1', port }, () => {
        socket.destroy()
        resolve(true)
      })
      socket.on('error', () => {
        socket.destroy()
        setTimeout(attempt, 50)
      })
      socket.setTimeout(100, () => {
        socket.destroy()
        setTimeout(attempt, 50)
      })
    }

    attempt()
  })
}
