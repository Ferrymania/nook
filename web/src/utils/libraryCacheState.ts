import type { libraryAPI } from '../api/library'
import type { Library, User } from '../types'
import type { SeriesCard } from './groupSeries'

type LibraryAPI = Pick<typeof libraryAPI, 'list' | 'get' | 'listPreviews'>
type Preview = { at: number; limit: number; cards: SeriesCard[]; total: number }

const TTL_MS = 30_000

// 访问范围不随令牌轮换、昵称或头像更新而改变。
export function libraryAccessScope({ user, token }: { user: User | null; token: string | null }) {
  if (!user || !token) return ''
  return JSON.stringify([user.id, user.role, user.is_active, !!user.web_access_disabled, user.allowed_library_ids ?? []])
}

export function createLibraryCache(api: LibraryAPI) {
  let list: Library[] | null = null
  let listAt = 0
  let listing: Promise<Library[]> | null = null
  const byId = new Map<string, { at: number; data: Library }>()
  const resolving = new Map<string, Promise<Library>>()

  let previews: Record<string, Preview> = {}
  const pending = new Map<string, { limit: number; request: Promise<void> }>()
  const subscribers = new Set<() => void>()

  function notify() {
    subscribers.forEach(listener => listener())
  }

  function dropLibraries(ids: Iterable<string>) {
    let next = previews
    for (const id of ids) {
      byId.delete(id)
      resolving.delete(id)
      pending.delete(id)
      if (!previews[id]) continue
      if (next === previews) next = { ...previews }
      delete next[id]
    }
    if (next !== previews) {
      previews = next
      notify()
    }
  }

  function invalidateLibraries(...ids: string[]) {
    list = null
    listing = null
    if (ids.length) {
      dropLibraries(ids)
      return
    }
    byId.clear()
    resolving.clear()
    pending.clear()
    previews = {}
    notify()
  }

  function rememberLibrary(library: Library) {
    listing = null
    resolving.delete(library.id)
    byId.set(library.id, { at: Date.now(), data: library })
    if (list) list = list.map(row => row.id === library.id ? library : row)
  }

  // 只允许仍登记在缓存里的请求写回。切换账号或强制刷新时，旧请求
  // 既不能覆盖新数据，也不能在 finally 中清掉新请求。
  function fetchLibraries(): Promise<Library[]> {
    if (list && Date.now() - listAt < TTL_MS) return Promise.resolve(list)
    if (listing) return listing
    const request = api.list().then(rows => {
      if (listing !== request) throw new DOMException('媒体库缓存已失效', 'AbortError')
      list = Array.isArray(rows) ? rows : []
      listAt = Date.now()
      const visible = new Set(list.map(row => row.id))
      const known = new Set([...byId.keys(), ...resolving.keys(), ...pending.keys(), ...Object.keys(previews)])
      dropLibraries([...known].filter(id => !visible.has(id)))
      for (const row of list) byId.set(row.id, { at: listAt, data: row })
      return list
    }).finally(() => {
      if (listing === request) listing = null
    })
    listing = request
    return request
  }

  function resolveLibrary(id: string): Promise<Library> {
    const entry = byId.get(id)
    if (entry && Date.now() - entry.at < TTL_MS) return Promise.resolve(entry.data)
    const inflight = resolving.get(id)
    if (inflight) return inflight
    const request = api.get(id).then(lib => {
      if (resolving.get(id) !== request) throw new DOMException('媒体库缓存已失效', 'AbortError')
      byId.set(id, { at: Date.now(), data: lib })
      return lib
    }).finally(() => {
      if (resolving.get(id) === request) resolving.delete(id)
    })
    resolving.set(id, request)
    return request
  }

  // 首页入口请求 2 张，轮播和媒体库货架请求 10 张。按库复用较大的结果，
  // 保留批量请求，且较小请求迟到时不能覆盖已经升级的档位。
  function fetchPreviews(ids: string[], limit = 10) {
    const missing: string[] = []
    const waiting = new Set<Promise<void>>()
    for (const id of new Set(ids)) {
      if (!id) continue
      const cached = previews[id]
      if (cached && Date.now() - cached.at < TTL_MS && cached.limit >= limit) continue
      const inflight = pending.get(id)
      if (inflight && inflight.limit >= limit) waiting.add(inflight.request)
      else missing.push(id)
    }
    if (missing.length) {
      const request = api.listPreviews(missing, limit).then(rows => {
        const next = { ...previews }
        let changed = false
        // 接口会省略已隐藏或已删除的库，不能继续展示此前的海报。
        const byLibrary = new Map(rows.map(row => [row.id, row]))
        for (const id of missing) {
          if (pending.get(id)?.request !== request) continue
          const row = byLibrary.get(id)
          next[id] = { at: Date.now(), limit, cards: row?.cards ?? [], total: row?.total ?? 0 }
          changed = true
        }
        if (changed) {
          previews = next
          notify()
        }
      }).finally(() => {
        for (const id of missing) {
          if (pending.get(id)?.request === request) pending.delete(id)
        }
      })
      for (const id of missing) pending.set(id, { limit, request })
      waiting.add(request)
    }
    return Promise.all(waiting)
  }

  return {
    fetchLibraries,
    peekLibraries: () => list,
    peekLibrary: (id: string) => byId.get(id)?.data ?? null,
    rememberLibrary,
    resolveLibrary,
    invalidateLibraries,
    fetchPreviews,
    peekPreviews: () => previews,
    subscribePreviews(listener: () => void) {
      subscribers.add(listener)
      return () => subscribers.delete(listener)
    },
  }
}
