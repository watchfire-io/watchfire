import {
  Bell,
  Bot,
  FolderPlus,
  Plug,
  Sliders,
  Webhook,
  type LucideIcon
} from 'lucide-react'

export type SettingsCategoryId = 'general' | 'agents' | 'new-projects' | 'notifications' | 'integrations' | 'mcp'

export interface SettingsCategory {
  id: SettingsCategoryId
  label: string
  icon: LucideIcon
}

export interface SettingsSearchEntry {
  category: SettingsCategoryId
  fieldId: string
  label: string
  keywords: string[]
}

export const SETTINGS_CATEGORIES: SettingsCategory[] = [
  { id: 'general', label: 'General', icon: Sliders },
  { id: 'agents', label: 'Agents', icon: Bot },
  { id: 'new-projects', label: 'New projects', icon: FolderPlus },
  { id: 'notifications', label: 'Notifications', icon: Bell },
  { id: 'integrations', label: 'Integrations', icon: Webhook },
  { id: 'mcp', label: 'MCP server', icon: Plug }
]

export const CATEGORY_LABELS: Record<SettingsCategoryId, string> =
  SETTINGS_CATEGORIES.reduce(
    (acc, c) => ({ ...acc, [c.id]: c.label }),
    {} as Record<SettingsCategoryId, string>
  )

// Source of truth for in-settings search. Each entry maps a single editable
// control to its category + a stable fieldId that the section template echoes
// back via `data-setting-field-id="<id>"` so the layout can scroll to and
// pulse the matched element. Keep this in sync with internal/tui/globalsettings.go.
export const SETTINGS_SEARCH_INDEX: SettingsSearchEntry[] = [
  { category: 'general', fieldId: 'theme', label: 'Theme', keywords: ['light', 'dark', 'system', 'mode', 'color scheme'] },

  { category: 'agents', fieldId: 'default-agent', label: 'Agent for new projects', keywords: ['agent', 'claude', 'codex', 'opencode', 'gemini', 'copilot', 'cursor'] },
  { category: 'new-projects', fieldId: 'auto-merge', label: 'Merge finished work', keywords: ['auto-merge', 'merge', 'branch', 'task'] },
  { category: 'new-projects', fieldId: 'auto-delete-branch', label: 'Delete branches once merged', keywords: ['auto-delete', 'delete', 'cleanup', 'branch', 'worktree'] },
  { category: 'agents', fieldId: 'sandbox', label: 'Sandbox', keywords: ['sandbox', 'seatbelt', 'landlock', 'bwrap', 'isolation', 'security'] },
  { category: 'general', fieldId: 'terminal-shell', label: 'Terminal shell', keywords: ['shell', 'bash', 'zsh', 'fish', 'terminal'] },

  { category: 'agents', fieldId: 'agent-paths', label: 'Agent program paths', keywords: ['path', 'binary', 'executable', 'claude', 'codex'] },

  { category: 'notifications', fieldId: 'notifications-enabled', label: 'Enable notifications', keywords: ['notify', 'alert', 'master'] },
  { category: 'notifications', fieldId: 'notifications-task-failed', label: 'Notify on task failure', keywords: ['fail', 'error', 'task'] },
  { category: 'notifications', fieldId: 'notifications-run-complete', label: 'Notify on run complete', keywords: ['done', 'finished', 'wildfire'] },
  { category: 'notifications', fieldId: 'notifications-weekly-digest', label: 'Send weekly digest', keywords: ['digest', 'summary', 'weekly'] },
  { category: 'notifications', fieldId: 'notifications-digest-schedule', label: 'Digest schedule', keywords: ['cron', 'schedule', 'time'] },
  { category: 'notifications', fieldId: 'notifications-sounds', label: 'Play sounds', keywords: ['sound', 'audio'] },
  { category: 'notifications', fieldId: 'notifications-sound-task-failed', label: 'Sound on task failure', keywords: ['sound', 'fail'] },
  { category: 'notifications', fieldId: 'notifications-sound-run-complete', label: 'Sound on run complete', keywords: ['sound', 'done'] },
  { category: 'notifications', fieldId: 'notifications-volume', label: 'Volume', keywords: ['loud', 'audio', 'sound'] },
  { category: 'notifications', fieldId: 'notifications-quiet-hours', label: 'Quiet hours', keywords: ['mute', 'do not disturb', 'dnd'] },

  { category: 'integrations', fieldId: 'integrations-list', label: 'Integrations', keywords: ['webhook', 'slack', 'discord', 'github', 'telegram'] },
  // The Telegram card carries data-setting-field-id="integrations-telegram"
  // when configured; unconfigured installs fall back to opening the
  // category (the scroll helper null-checks missing anchors).
  { category: 'integrations', fieldId: 'integrations-telegram', label: 'Telegram', keywords: ['telegram', 'bot', 'bridge', 'pair', 'pairing', 'qr'] },
  { category: 'integrations', fieldId: 'integrations-telegram', label: 'Telegram bot token', keywords: ['telegram', 'bot token', 'botfather', 'token'] },
  { category: 'integrations', fieldId: 'integrations-telegram', label: 'Telegram paired chats', keywords: ['telegram', 'pair', 'chat', 'revoke', 'watch', 'mute'] },

  { category: 'integrations', fieldId: 'inbound-listen-addr', label: 'Inbound listen address', keywords: ['port', 'host', 'echo', 'http'] },
  { category: 'integrations', fieldId: 'inbound-public-url', label: 'Public URL', keywords: ['ngrok', 'tunnel', 'url', 'https'] },
  { category: 'integrations', fieldId: 'inbound-rate-limit', label: 'Inbound rate limit', keywords: ['rate limit', 'throttle', 'token bucket', 'ip', 'per minute', '429'] },
  { category: 'integrations', fieldId: 'inbound-enabled', label: 'Enable inbound', keywords: ['echo', 'webhook', 'receiver'] },
  { category: 'integrations', fieldId: 'inbound-github-secret', label: 'GitHub webhook secret', keywords: ['github', 'hmac', 'secret'] },
  { category: 'integrations', fieldId: 'inbound-gitlab-secret', label: 'GitLab webhook token', keywords: ['gitlab', 'token', 'secret', 'webhook'] },
  { category: 'integrations', fieldId: 'inbound-bitbucket-secret', label: 'Bitbucket webhook secret', keywords: ['bitbucket', 'secret', 'webhook'] },
  { category: 'integrations', fieldId: 'inbound-slack-secret', label: 'Slack signing secret', keywords: ['slack', 'signing', 'secret'] },
  { category: 'integrations', fieldId: 'inbound-discord-public-key', label: 'Discord public key', keywords: ['discord', 'ed25519', 'key'] },
  { category: 'integrations', fieldId: 'inbound-discord-app-id', label: 'Discord application ID', keywords: ['discord', 'app id'] },
  { category: 'integrations', fieldId: 'inbound-discord-bot-token', label: 'Discord bot token', keywords: ['discord', 'bot', 'token'] },

  { category: 'mcp', fieldId: 'mcp-clients', label: 'MCP clients', keywords: ['mcp', 'model context protocol', 'claude code', 'codex', 'gemini', 'opencode', 'copilot', 'install', 'onboarding'] },
  { category: 'mcp', fieldId: 'mcp-custom-snippet', label: 'Custom MCP snippet', keywords: ['mcp', 'snippet', 'json', 'custom', 'copy', 'stdio'] },

  { category: 'general', fieldId: 'updates-auto-download', label: 'Download updates automatically', keywords: ['download', 'update'] },
  { category: 'general', fieldId: 'updates-frequency', label: 'Look for updates', keywords: ['updates', 'daily', 'weekly', 'launch', 'startup'] },
  { category: 'general', fieldId: 'updates-check-now', label: 'Check for updates', keywords: ['update', 'manual'] },

  { category: 'general', fieldId: 'about-version', label: 'Version', keywords: ['version', 'build', 'about'] }
]

// matchSearchEntries returns entries whose label or keywords contain every
// whitespace-delimited token from the query (case-insensitive). Empty
// queries return an empty list — the caller decides whether to render the
// full sidebar instead.
export function matchSearchEntries(
  query: string,
  index: SettingsSearchEntry[] = SETTINGS_SEARCH_INDEX
): SettingsSearchEntry[] {
  const tokens = query.trim().toLowerCase().split(/\s+/).filter(Boolean)
  if (tokens.length === 0) return []
  return index.filter((entry) => {
    const haystack = (entry.label + ' ' + entry.keywords.join(' ')).toLowerCase()
    return tokens.every((t) => haystack.includes(t))
  })
}

// matchCategories returns the category subset whose label matches the query.
// Used to filter the sidebar list itself; entries also surface their own
// matched controls below the category list via matchSearchEntries.
export function matchCategories(
  query: string,
  categories: SettingsCategory[] = SETTINGS_CATEGORIES
): SettingsCategory[] {
  const tokens = query.trim().toLowerCase().split(/\s+/).filter(Boolean)
  if (tokens.length === 0) return categories
  return categories.filter((c) =>
    tokens.every((t) => c.label.toLowerCase().includes(t))
  )
}

// Names that links and saved windows from before v12 may still carry.
const OLD_CATEGORIES: Record<string, SettingsCategoryId> = {
  appearance: 'general',
  updates: 'general',
  about: 'general',
  defaults: 'agents',
  'agent-paths': 'agents',
  inbound: 'integrations'
}

/** The category a `#name` in the address means, or null. */
export function categoryForHash(hash: string): SettingsCategoryId | null {
  const name = hash.replace(/^#/, '').trim().toLowerCase()
  return SETTINGS_CATEGORIES.find((c) => c.id === name)?.id ?? OLD_CATEGORIES[name] ?? null
}
