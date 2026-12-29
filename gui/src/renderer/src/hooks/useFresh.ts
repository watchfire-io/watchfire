import { useEffect, useRef } from 'react'
import { keepFresh, type LiveOptions } from '../lib/live'

/** Keeps what `read` loads up to date while mounted and `enabled`. */
export function useFresh(read: () => unknown, options: LiveOptions, enabled = true): void {
  const latest = useRef(read)
  latest.current = read
  const { projectId, every, everyLive } = options
  const topics = options.topics.join(',')
  useEffect(() => {
    if (!enabled) return
    return keepFresh(() => latest.current(), {
      topics: topics.split(',') as LiveOptions['topics'],
      projectId,
      every,
      everyLive
    })
  }, [enabled, topics, projectId, every, everyLive])
}
