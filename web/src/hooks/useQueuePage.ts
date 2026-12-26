import { useCallback, useEffect, useRef, useState } from 'react'
import { watchQueue, type QueueKind, type QueuePage } from './queueRefresh'

export function useQueuePage<T extends QueuePage>(
  kind: QueueKind,
  load: (signal: AbortSignal) => Promise<T>,
  page: number,
  setPage: (page: number) => void,
) {
  // A new page or filter must never expose rows from a previous request.
  // Keep the current rows during background refreshes of the same query.
  const [result, setResult] = useState<{
    load: typeof load
    snapshot: T | null
    failures: number
    error: unknown
  } | null>(null)
  const [live, setLive] = useState(false)
  const current = useRef<ReturnType<typeof watchQueue> | null>(null)

  useEffect(() => {
    const watcher = watchQueue(kind, async signal => {
      try {
        const data = await load(signal)
        if (signal.aborted) return null
        const last = countPages(data)
        if (page > last) setPage(last)
        else setResult({ load, snapshot: data, failures: 0, error: null })
        return data
      } catch (err) {
        if (!signal.aborted) {
          setResult(prev => prev?.load === load
            ? { ...prev, error: err, failures: prev.failures + 1 }
            : { load, snapshot: null, error: err, failures: 1 })
        }
        return null
      }
    }, setLive)
    current.current = watcher
    return () => {
      current.current = null
      watcher.stop()
    }
  }, [kind, load, page, setPage])

  const refresh = useCallback(() => current.current?.refresh() ?? Promise.resolve(), [])
  const active = result?.load === load ? result : null
  const snapshot = active?.snapshot ?? null
  return {
    snapshot, refresh, loading: !active, failures: active?.failures ?? 0,
    error: active?.error, live, totalPages: countPages(snapshot),
    counts: result?.snapshot?.counts as T['counts'] | undefined,
  }
}

function countPages(data: QueuePage | null) {
  if (!data) return 1
  return Math.max(1, Math.ceil((data.total ?? data.tasks.length) / (data.page_size || 50)))
}
