import { useEffect } from 'react'
import { acquireAgentPreview, previewKey, useAgentPreviewStore } from '../stores/agent-preview-store'

const lastLine = (screen: string): string => screen.slice(screen.lastIndexOf('\n') + 1).trim()

/**
 * The last line on the screen of a project's primary agent while `enabled`,
 * '' when there is none. Callers for the same agent share one stream.
 */
export function useAgentPreview(projectId: string, enabled: boolean): string {
  const line = useAgentPreviewStore((s) => lastLine(s.previews[previewKey(projectId)] ?? ''))
  useEffect(() => (enabled ? acquireAgentPreview(projectId) : undefined), [projectId, enabled])
  return enabled ? line : ''
}

/** The end of a running agent's screen, as it changes. */
export function useAgentScreen(projectId: string, sessionId: string): string {
  const screen = useAgentPreviewStore((s) => s.previews[previewKey(projectId, sessionId)] ?? '')
  useEffect(() => acquireAgentPreview(projectId, sessionId), [projectId, sessionId])
  return screen
}
