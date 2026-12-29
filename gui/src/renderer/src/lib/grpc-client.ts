import { createGrpcWebTransport } from '@connectrpc/connect-web'
import { createClient, type Client, type Interceptor, type Transport } from '@connectrpc/connect'
import {
  ProjectService,
  TaskService,
  DaemonService,
  AgentService,
  ReviewService,
  SessionService,
  LogService,
  BranchService,
  SettingsService,
  InsightsService,
  IntegrationsService
} from '../generated/watchfire_pb'

let transport: Transport | null = null

// The daemon refuses calls without the token it wrote to daemon.yaml. A
// pre-v12 daemon has none and expects none.
function withToken(token: string): Interceptor {
  return (next) => (req) => {
    req.header.set('Authorization', `Bearer ${token}`)
    return next(req)
  }
}

export function initTransport(port: number, host = 'localhost', token?: string): void {
  const interceptors = token ? [withToken(token)] : []
  const to = (name: string): Transport => createGrpcWebTransport({ baseUrl: `http://${name}:${port}`, interceptors })
  const calls = to(host)
  let streams = 0
  transport = {
    unary: (...args) => calls.unary(...args),
    // The browser opens at most six connections to one host name, for all
    // windows together, and a stream holds one for as long as it runs: a few
    // terminals would block every other call. So each stream gets a name of
    // its own; all names under localhost lead to this computer.
    stream: (...args) => to(`s${Date.now().toString(36)}-${++streams}.localhost`).stream(...args)
  }
}

export function getTransport(): Transport {
  if (!transport) throw new Error('gRPC transport not initialized')
  return transport
}

export function getProjectClient(): Client<typeof ProjectService> {
  return createClient(ProjectService, getTransport())
}

export function getTaskClient(): Client<typeof TaskService> {
  return createClient(TaskService, getTransport())
}

export function getDaemonClient(): Client<typeof DaemonService> {
  return createClient(DaemonService, getTransport())
}

export function getAgentClient(): Client<typeof AgentService> {
  return createClient(AgentService, getTransport())
}

// v11 — sessions (list / start / stop / finish). Only ever called once the
// daemon reported apiLevel >= 11 (see lib/api-level.ts); a pre-v11 daemon has
// no such service.
export function getSessionClient(): Client<typeof SessionService> {
  return createClient(SessionService, getTransport())
}

export function getLogClient(): Client<typeof LogService> {
  return createClient(LogService, getTransport())
}

export function getBranchClient(): Client<typeof BranchService> {
  return createClient(BranchService, getTransport())
}

export function getSettingsClient(): Client<typeof SettingsService> {
  return createClient(SettingsService, getTransport())
}

export function getInsightsClient(): Client<typeof InsightsService> {
  return createClient(InsightsService, getTransport())
}

export function getIntegrationsClient(): Client<typeof IntegrationsService> {
  return createClient(IntegrationsService, getTransport())
}

// v12 — the Inbox and the Review screen. Only called against apiLevel >= 12.
export function getReviewClient(): Client<typeof ReviewService> {
  return createClient(ReviewService, getTransport())
}
