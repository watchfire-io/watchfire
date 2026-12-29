import { useEffect, useState } from 'react'
import { Send } from 'lucide-react'
import type {
  WebhookIntegration,
  SlackIntegration,
  DiscordIntegration,
  IntegrationEvents
} from '../../generated/watchfire_pb'
import { IntegrationKind } from '../../generated/watchfire_pb'
import { useIntegrationsStore } from '../../stores/integrations-store'
import { Button } from '../../components/ui/Button'
import { WebhookDetail } from './integrations/WebhookDetail'
import { SlackDetail } from './integrations/SlackDetail'
import { DiscordDetail } from './integrations/DiscordDetail'
import { GitHubDetail } from './integrations/GitHubDetail'
import { TelegramDetail } from './integrations/TelegramDetail'

type DetailTarget =
  | { kind: IntegrationKind.WEBHOOK; id: string | null }
  | { kind: IntegrationKind.SLACK; id: string | null }
  | { kind: IntegrationKind.DISCORD; id: string | null }
  | { kind: IntegrationKind.GITHUB }
  | { kind: IntegrationKind.TELEGRAM }
  | null

function formatEvents(events?: IntegrationEvents): string {
  if (!events) return ''
  const parts: string[] = []
  if (events.taskFailed) parts.push('Failed tasks')
  if (events.runComplete) parts.push('Finished runs')
  if (events.weeklyDigest) parts.push('Weekly digest')
  return parts.length === 0 ? 'Nothing selected' : parts.join(', ')
}

interface CardProps {
  kind: string
  label: string
  urlLabel: string
  events?: IntegrationEvents
  muteCount: number
  onEdit: () => void
  /** Optional settings-search anchor (data-setting-field-id). */
  fieldId?: string
}

function IntegrationCard({ kind, label, urlLabel, events, muteCount, onEdit, fieldId }: CardProps) {
  return (
    <div
      data-setting-field-id={fieldId}
      className="flex flex-col gap-1 p-3 rounded-[var(--wf-radius-md)] border border-[var(--wf-border)] hover:border-fire-500/50 cursor-pointer bg-[var(--wf-bg-primary)]"
      onClick={onEdit}
      role="button"
      tabIndex={0}
      onKeyDown={(e) => {
        if (e.key === 'Enter' || e.key === ' ') onEdit()
      }}
    >
      <div className="flex items-center gap-2">
        <span className="text-sm font-medium text-[var(--wf-text-primary)]">
          {kind}
        </span>
        <span className="text-sm text-[var(--wf-text-muted)]">{label || 'No name'}</span>
      </div>
      {urlLabel && <div className="text-xs text-[var(--wf-text-muted)] truncate font-mono">{urlLabel}</div>}
      <div className="flex items-center gap-2">
        {formatEvents(events) !== '' && (
          <span className="text-xs px-2 py-0.5 rounded-full bg-[var(--wf-bg-elevated)] text-[var(--wf-text-secondary)]">
            {formatEvents(events)}
          </span>
        )}
        {muteCount > 0 && (
          <span className="text-xs px-2 py-0.5 rounded-full bg-[var(--wf-bg-elevated)] text-[var(--wf-text-muted)]">
            {muteCount} muted
          </span>
        )}
      </div>
    </div>
  )
}

export function IntegrationsSection() {
  const config = useIntegrationsStore((s) => s.config)
  const fetchConfig = useIntegrationsStore((s) => s.fetch)
  const loading = useIntegrationsStore((s) => s.loading)
  const [target, setTarget] = useState<DetailTarget>(null)
  const [pickerOpen, setPickerOpen] = useState(false)

  useEffect(() => {
    fetchConfig()
  }, [fetchConfig])

  const closeDetail = () => setTarget(null)

  const telegramConfigured = !!config?.telegram?.enabled && !!config?.telegram?.tokenSet
  const telegramMutedCount = (config?.telegram?.pairedChats ?? []).filter((c) => c.muted).length

  const renderDetail = () => {
    if (!target) return null
    if (target.kind === IntegrationKind.GITHUB) {
      const gh = config?.github ?? { $typeName: 'watchfire.GitHubIntegration', enabled: false, draftDefault: false, projectScopes: [] }
      return <GitHubDetail initial={gh as never} onClose={closeDetail} />
    }
    if (target.kind === IntegrationKind.WEBHOOK) {
      const initial = target.id
        ? (config?.webhooks ?? []).find((w) => w.id === target.id) as WebhookIntegration | undefined
        : undefined
      return <WebhookDetail initial={initial} onClose={closeDetail} />
    }
    if (target.kind === IntegrationKind.SLACK) {
      const initial = target.id
        ? (config?.slack ?? []).find((s) => s.id === target.id) as SlackIntegration | undefined
        : undefined
      return <SlackDetail initial={initial} onClose={closeDetail} />
    }
    if (target.kind === IntegrationKind.DISCORD) {
      const initial = target.id
        ? (config?.discord ?? []).find((d) => d.id === target.id) as DiscordIntegration | undefined
        : undefined
      return <DiscordDetail initial={initial} onClose={closeDetail} />
    }
    if (target.kind === IntegrationKind.TELEGRAM) {
      // Single-instance; `telegram` is unset when unconfigured (or when
      // the daemon predates v10 Telegram support) — the panel renders
      // its blank state in both cases.
      return <TelegramDetail initial={config?.telegram} onClose={closeDetail} />
    }
    return null
  }

  return (
    <section>
      <h3 className="text-sm font-semibold mb-1">Send notifications elsewhere</h3>
      <p className="text-xs text-[var(--wf-text-muted)] mb-3">
        Failed tasks, finished runs and the weekly digest, where you already read things.
      </p>

      <div className="space-y-3 mb-3" data-setting-field-id="integrations-list">
        {(config?.webhooks ?? []).map((w) => (
          <IntegrationCard
            key={`w-${w.id}`}
            kind="Webhook"
            label={w.label}
            urlLabel={w.urlLabel}
            events={w.enabledEvents}
            muteCount={w.projectMuteIds?.length ?? 0}
            onEdit={() => setTarget({ kind: IntegrationKind.WEBHOOK, id: w.id })}
          />
        ))}
        {(config?.slack ?? []).map((s) => (
          <IntegrationCard
            key={`s-${s.id}`}
            kind="Slack"
            label={s.label}
            urlLabel={s.urlLabel}
            events={s.enabledEvents}
            muteCount={s.projectMuteIds?.length ?? 0}
            onEdit={() => setTarget({ kind: IntegrationKind.SLACK, id: s.id })}
          />
        ))}
        {(config?.discord ?? []).map((d) => (
          <IntegrationCard
            key={`d-${d.id}`}
            kind="Discord"
            label={d.label}
            urlLabel={d.urlLabel}
            events={d.enabledEvents}
            muteCount={d.projectMuteIds?.length ?? 0}
            onEdit={() => setTarget({ kind: IntegrationKind.DISCORD, id: d.id })}
          />
        ))}
        {/* Telegram is single-instance and always listed — hiding it until it
            existed in the config left setup buried in the Add-integration
            picker. Unconfigured (or a pre-v10 daemon) gets an explicit
            call-to-action; a configured bridge gets a status pill. */}
        <div
          data-setting-field-id="integrations-telegram"
          className="flex items-center justify-between gap-3 p-3 rounded-[var(--wf-radius-md)] border border-[var(--wf-border)] hover:border-fire-500/50 cursor-pointer bg-[var(--wf-bg-primary)]"
          onClick={() => setTarget({ kind: IntegrationKind.TELEGRAM })}
          role="button"
          tabIndex={0}
          onKeyDown={(e) => {
            if (e.key === 'Enter' || e.key === ' ') setTarget({ kind: IntegrationKind.TELEGRAM })
          }}
        >
          <div className="flex flex-col gap-1 min-w-0">
            <div className="flex items-center gap-2">
              <Send size={13} className="text-[var(--wf-text-muted)] shrink-0" />
              <span className="text-sm font-medium text-[var(--wf-text-primary)]">
                Telegram
              </span>
              <span className="text-sm text-[var(--wf-text-muted)]">
                {telegramConfigured
                  ? 'Bot bridge'
                  : config?.telegram
                    ? 'Setup incomplete'
                    : 'Supervise from your phone'}
              </span>
            </div>
            {telegramConfigured ? (
              <div className="flex items-center gap-2 mt-1">
                <span className="text-xs px-2 py-0.5 rounded-full bg-[var(--wf-bg-elevated)] text-[var(--wf-text-secondary)]">
                  {formatEvents(config?.telegram?.enabledEvents)}
                </span>
                <span className="text-xs px-2 py-0.5 rounded-full bg-[var(--wf-bg-elevated)] text-[var(--wf-text-muted)]">
                  {config?.telegram?.pairedChats?.length ?? 0} paired
                </span>
                {telegramMutedCount > 0 && (
                  <span className="text-xs px-2 py-0.5 rounded-full bg-[var(--wf-bg-elevated)] text-[var(--wf-text-muted)]">
                    {telegramMutedCount} muted
                  </span>
                )}
              </div>
            ) : (
              <div className="text-xs text-[var(--wf-text-muted)]">
                Pair a chat to watch runs live, start tasks, and get failure alerts.
              </div>
            )}
          </div>
          {telegramConfigured ? (
            <span className="shrink-0 text-xs px-2 py-0.5 rounded-full bg-emerald-500/15 text-emerald-400 font-medium">
              Connected
            </span>
          ) : (
            <Button
              variant="primary"
              size="sm"
              className="shrink-0"
              onClick={(e) => {
                e.stopPropagation()
                setTarget({ kind: IntegrationKind.TELEGRAM })
              }}
            >
              {config?.telegram ? 'Finish setup' : 'Set up Telegram'}
            </Button>
          )}
        </div>
        <IntegrationCard
          kind="GitHub"
          label={config?.github?.enabled ? 'Opens a pull request for finished work' : 'Can open a pull request for finished work'}
          urlLabel={
            config?.github?.enabled
              ? `${config.github.draftDefault ? 'as draft, ' : ''}${(config.github.projectScopes?.length ?? 0) > 0 ? `${config.github.projectScopes.length} projects` : 'all projects'}`
              : ''
          }
          muteCount={0}
          onEdit={() => setTarget({ kind: IntegrationKind.GITHUB })}
        />
      </div>

      {!target && (
        <div className="relative">
          <Button variant="secondary" size="sm" onClick={() => setPickerOpen((o) => !o)}>
            Add Slack, Discord or a webhook
          </Button>
          {pickerOpen && (
            <div className="absolute z-10 mt-1 bg-[var(--wf-bg-elevated)] border border-[var(--wf-border)] rounded-[var(--wf-radius-md)] shadow-lg">
              {[
                { label: 'Webhook', kind: IntegrationKind.WEBHOOK },
                { label: 'Slack', kind: IntegrationKind.SLACK },
                { label: 'Discord', kind: IntegrationKind.DISCORD },
                { label: 'Telegram', kind: IntegrationKind.TELEGRAM, icon: Send },
                { label: 'GitHub pull requests', kind: IntegrationKind.GITHUB }
              ].map((p) => (
                <button
                  key={p.label}
                  className="flex items-center gap-1.5 w-full text-left px-3 py-1.5 text-sm hover:bg-[var(--wf-bg-primary)] text-[var(--wf-text-primary)]"
                  onClick={() => {
                    setPickerOpen(false)
                    setTarget(
                      p.kind === IntegrationKind.GITHUB || p.kind === IntegrationKind.TELEGRAM
                        ? ({ kind: p.kind } as DetailTarget)
                        : ({ kind: p.kind, id: null } as DetailTarget)
                    )
                  }}
                >
                  {'icon' in p && p.icon ? <p.icon size={13} className="shrink-0" /> : null}
                  {p.label}
                </button>
              ))}
            </div>
          )}
        </div>
      )}

      {target && <div className="mt-3">{renderDetail()}</div>}

      {loading && (config?.webhooks ?? []).length === 0 && (
        <p className="text-xs text-[var(--wf-text-muted)] mt-2">Loading…</p>
      )}
    </section>
  )
}
