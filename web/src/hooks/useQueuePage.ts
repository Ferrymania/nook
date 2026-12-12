import { useCallback, useEffect, useRef, useState } from 'react'
import { watchQueue, type QueueKind, type QueuePage } from './queueRefresh'

export function useQueuePage<T extends QueuePage>(
  kind: QueueKind,
  load: (signal: AbortSignal) => Promise<T>,
  page: number,
  setPage: (page: number) => void,
) {
  const [snapshot, setSnapshot] = useState<T | null>(null)
  const [loading, setLoading] = useState(true)
  const [failures, setFailures] = useState(0)
  const [error, setError] = useState<unknown>(null)
  const [live, setLive] = useState(false)
  const current = useRef<ReturnType<typeof watchQueue> | null>(null)

  useEffect(() => {
    const watcher = watchQueue(kind, async signal => {
      try {
        const data = await load(signal)
        if (signal.aborted) return null
        setFailures(0)
        setError(null)
        const last = countPages(data)
        if (page > last) setPage(last)
        else setSnapshot(data)
        return data
      } catch (err) {
        if (!signal.aborted) {
          setError(err)
          setFailures(n => n + 1)
        }
        return null
      } finally {
        if (!signal.aborted) setLoading(false)
      }
    }, setLive)
    current.current = watcher
    return () => {
      current.current = null
      watcher.stop()
    }
  }, [kind, load, page, setPage])

  const refresh = useCallback(() => current.current?.refresh() ?? Promise.resolve(), [])
  return { snapshot, refresh, loading, failures, error, live, totalPages: countPages(snapshot) }
}

function countPages(data: QueuePage | null) {
  if (!data) return 1
  return Math.max(1, Math.ceil((data.total ?? data.tasks.length) / (data.page_size || 50)))
}
