// v11 — old-daemon gate.
//
// The GUI can be newer than the daemon it connects to (the daemon outlives app
// updates until it is restarted). `DaemonStatus.apiLevel` is 11 on a daemon
// that serves sessions, finish actions and GitHub issue import, and 0 on any
// older one (the field does not exist there). Every v11 surface is gated on
// this so a pre-v11 daemon never receives a SessionService / import RPC.

export const SESSIONS_API_LEVEL = 11

export const DAEMON_OUTDATED_MESSAGE =
  'The Watchfire daemon is older than this app — restart it to use sessions.'

/**
 * True when the connected daemon serves the v11 surfaces. `null` / `undefined`
 * means "not read yet" (still connecting, or the status call failed): treated
 * as unsupported so nothing new renders or fires until the level is known.
 */
export function supportsSessions(apiLevel: number | null | undefined): boolean {
  return typeof apiLevel === 'number' && apiLevel >= SESSIONS_API_LEVEL
}

/**
 * True when the daemon's level is KNOWN and too old — the only case that shows
 * the "daemon is older than this app" banner. An unknown level shows nothing.
 */
export function daemonIsOutdated(apiLevel: number | null | undefined): boolean {
  return typeof apiLevel === 'number' && apiLevel < SESSIONS_API_LEVEL
}
