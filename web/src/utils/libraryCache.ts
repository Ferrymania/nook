import { useSyncExternalStore } from 'react'

import { libraryAPI } from '../api/library'
import { useAuthStore } from '../stores/auth'
import { createLibraryCache, libraryAccessScope } from './libraryCacheState'

// 只保留当前账号的会话缓存。订阅也覆盖跨标签页登录、退出和会话失效。
const cache = createLibraryCache(libraryAPI)
useAuthStore.subscribe((state, previous) => {
  if (libraryAccessScope(state) !== libraryAccessScope(previous)) cache.invalidateLibraries()
})

export const {
  fetchLibraries,
  peekLibraries,
  peekLibrary,
  rememberLibrary,
  resolveLibrary,
  invalidateLibraries,
} = cache

export function useLibraryPreviews() {
  return useSyncExternalStore(cache.subscribePreviews, cache.peekPreviews)
}

export function fetchPreviews(ids: string[], limit?: number) {
  // 请求失败不标记为已获取，下次进入时可重试。
  return cache.fetchPreviews(ids, limit).catch(() => undefined)
}
