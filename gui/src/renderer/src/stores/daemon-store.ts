import { create } from 'zustand'
import { getDaemonClient } from '../lib/grpc-client'
import { supportsSessions } from '../lib/api-level'
import { supportsChecks } from '../lib/checks'

// v11 — what the connected daemon can serve. `apiLevel` is read from
// DaemonService.GetStatus once connected (and again on every reconnect, since
// a reconnect may land on a restarted, newer daemon). It is the single gate
// for every v11 surface: sessions, finish actions, workflow settings, GitHub
// issue import. See lib/api-level.ts.
interface DaemonState {
  // null = not read yet. A pre-v11 daemon reports 0 (the field is absent).
  apiLevel: number | null
  version: string

  // Returns true when the status was read. A failure leaves the previous
  // value untouched so a transient blip never flips the gate.
  refresh: () => Promise<boolean>
}

export const useDaemonStore = create<DaemonState>((set) => ({
  apiLevel: null,
  version: '',

  refresh: async () => {
    try {
      const status = await getDaemonClient().getStatus({})
      set({ apiLevel: status.apiLevel ?? 0, version: status.version ?? '' })
      return true
    } catch {
      return false
    }
  }
}))

/** Non-reactive read for stores / event handlers. */
export function sessionsSupported(): boolean {
  return supportsSessions(useDaemonStore.getState().apiLevel)
}

export function checksSupported(): boolean {
  return supportsChecks(useDaemonStore.getState().apiLevel)
}

/** Reactive gate for components: true only against a v12+ daemon. */
export function useChecksSupported(): boolean {
  return useDaemonStore((s) => supportsChecks(s.apiLevel))
}

/** Reactive gate for components: true only against a v11+ daemon. */
export function useSessionsSupported(): boolean {
  return useDaemonStore((s) => supportsSessions(s.apiLevel))
}
