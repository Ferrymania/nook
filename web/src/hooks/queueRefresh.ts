const queues = ['scraper', 'segment', 'download', 'upload'] as const
export type QueueKind = typeof queues[number]
type Versions = Record<QueueKind, number>
let versions: Versions | null = null
let heartbeat: number | undefined
const listeners = new Set<() => void>()

// The global socket sends a snapshot on connection and every 30s, including
// when a change was dropped. A silent half-open connection must also fall back.
export function queueDisconnected() {
  window.clearTimeout(heartbeat)
  if (!versions) return
  versions = null
  listeners.forEach(notify => notify())
}

export function receiveQueueVersions(payload: Record<string, unknown>) {
  if (!queues.every(key => Number.isSafeInteger(payload[key]))) return
  versions = payload as Versions
  window.clearTimeout(heartbeat)
  heartbeat = window.setTimeout(queueDisconnected, 65_000)
  listeners.forEach(notify => notify())
}

export interface QueuePage {
  version: number
  counts: { pending?: number; running?: number }
  tasks: { status: string; started_at?: string | null }[]
  total: number
  page_size: number
}

// One scheduler per mounted query. Automatic updates never interrupt a slow
// request. Compare the version read BEFORE the server queried the page with
// the latest notification again when the request finishes.
export function watchQueue(
  kind: QueueKind,
  load: (signal: AbortSignal) => Promise<QueuePage | null>,
  setLive: (live: boolean) => void,
) {
  const controller = new AbortController()
  const { signal } = controller
  let timer: number | undefined
  let pending: Promise<void> | undefined
  let force = false
  let version = versions?.[kind]
  let connectedBefore = version !== undefined
  let page: QueuePage | null = null
  let nextUpdate = 0
  let failures = 0

  function schedule() {
    window.clearTimeout(timer)
    if (signal.aborted || document.hidden || pending) return
    const active = !!(page?.counts.pending || page?.counts.running)
    if (failures) {
      timer = window.setTimeout(refresh, Math.min(5_000 * 2 ** (failures - 1), 60_000))
    } else if (version === undefined || page?.version === undefined) {
      timer = window.setTimeout(refresh, active ? 5_000 : 60_000)
    } else if (version > page.version) {
      timer = window.setTimeout(() => {
        nextUpdate = Date.now() + 2_000
        void refresh()
      }, Math.max(0, nextUpdate - Date.now()))
    } else if (kind === 'segment' && active) {
      // The list endpoint recovers interrupted lookups after two minutes.
      let delay = 120_000
      for (const task of page.tasks) {
        if (task.status !== 'running' || !task.started_at) continue
        const remaining = Date.parse(task.started_at) + 120_000 - Date.now()
        if (remaining > 0) delay = Math.min(delay, remaining + 500)
      }
      timer = window.setTimeout(refresh, delay)
    }
  }

  function refresh(): Promise<void> {
    if (signal.aborted || document.hidden) return Promise.resolve()
    window.clearTimeout(timer)
    if (pending) {
      force = true
      return pending
    }
    pending = load(signal).then(result => {
      if (result) page = result
      failures = result ? 0 : failures + 1
      pending = undefined
      if (force) {
        force = false
        return refresh()
      }
      schedule()
    })
    return pending
  }

  function changed() {
    const next = versions?.[kind]
    if (next === version) return
    const reconnected = connectedBefore && version === undefined && next !== undefined
    version = next
    if (next !== undefined) connectedBefore = true
    setLive(next !== undefined)
    // The process may have restarted and reset its in-memory counters.
    if (reconnected) void refresh()
    else if (!failures) schedule()
  }

  function visibilityChanged() {
    if (document.hidden) window.clearTimeout(timer)
    else void refresh()
  }

  listeners.add(changed)
  document.addEventListener('visibilitychange', visibilityChanged)
  setLive(version !== undefined)
  queueMicrotask(refresh)
  return {
    refresh,
    stop() {
      controller.abort()
      window.clearTimeout(timer)
      listeners.delete(changed)
      document.removeEventListener('visibilitychange', visibilityChanged)
    },
  }
}
