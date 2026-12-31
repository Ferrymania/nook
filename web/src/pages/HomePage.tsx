import { useCallback, useEffect, useMemo, useState } from 'react'

import { historyAPI } from '../api/history'
import type { Library } from '../types'
import type { ResumeItem } from '../utils/continueWatching'
import { fetchLibraries, peekLibraries, fetchPreviews, useLibraryPreviews } from '../utils/libraryCache'
import { usePinnedLibraries } from '../hooks/usePinnedLibraries'
import { useLibraryListSort } from '../hooks/useLibraryListSort'
import { sortLibrariesByField } from '../utils/libraryListSort'
import { selectHomeCarouselMedia } from '../utils/homeCarousel'
import {
  ContinueWatchingSection,
  ContinueWatchingSkeleton,
  HomeCarouselSection,
  HomeEmptyState,
  HomeLibrariesSection,
  HomeLoadingState,
} from './HomePageSections'

export function HomePage() {
  const [libraries, setLibraries] = useState<Library[]>(() => peekLibraries() ?? [])
  const libraryData = useLibraryPreviews()
  const [history, setHistory] = useState<ResumeItem[]>([])
  // 两个请求独立渐进加载：库列表控制整页首屏，播放记录区块自行渲染，
  // 避免整页被 Promise.all 里最慢的那个请求拖住。
  const [librariesLoading, setLibrariesLoading] = useState(() => peekLibraries() === null)
  const [historyLoading, setHistoryLoading] = useState(true)
  const [historyFailed, setHistoryFailed] = useState(false)
  const [historyAttempt, setHistoryAttempt] = useState(0)
  const removeHistoryItem = useCallback((id: string) => {
    setHistory((current) => current.filter((item) => item.id !== id))
  }, [])
  const { pinnedIds } = usePinnedLibraries()
  const { field: sortField, order: sortOrder } = useLibraryListSort()

  // 1. 先渲染会话内的库列表，缓存过期时后台刷新。
  useEffect(() => {
    let cancelled = false

    fetchLibraries()
      .then(libs => { if (!cancelled) setLibraries(libs) })
      .catch(() => undefined) // 仅请求失败时保留旧列表，合法空列表应清空。
      .finally(() => { if (!cancelled) setLibrariesLoading(false) })

    return () => {
      cancelled = true
    }
  }, [])

  // 2. 继续观看记录独立渐进加载
  useEffect(() => {
    let cancelled = false

    historyAPI.continueWatching(12)
      .then((rows) => {
        if (cancelled) return
        setHistory((rows ?? [])
          .filter(({ history, media }) => !history.completed && media?.id)
          .map(({ history, media }) => ({ ...history, media })))
      })
      .catch(() => { if (!cancelled) setHistoryFailed(true) })
      .finally(() => { if (!cancelled) setHistoryLoading(false) })

    return () => { cancelled = true }
  }, [historyAttempt])

  // 与 /libraries 共用同一份排序偏好（默认库名倒序）：置顶库始终在前，
  // 组内按偏好排序字段排。这样在媒体库页改过排序后，首页顺序也一致。
  const sortedLibraries = useMemo(
    () => sortLibrariesByField(libraries, pinnedIds, sortField, sortOrder),
    [libraries, pinnedIds, sortField, sortOrder],
  )

  // 3. 首屏只预取轮播所需的预览；入口卡片进入视口后自行按批加载。
  useEffect(() => {
    const carouselLibIds = sortedLibraries
      .filter((l) => l.carousel_enabled === true)
      .map((l) => l.id)
    void fetchPreviews(carouselLibIds, 10)
  }, [sortedLibraries])

  // Quick lookup map for libraries
  const libraryMap = useMemo(() => {
    const map = new Map<string, Library>()
    for (const lib of libraries) {
      map.set(lib.id, lib)
    }
    return map
  }, [libraries])

  // Counts lookup
  const libraryCounts = useMemo(() => {
    const counts: Record<string, number> = {}
    for (const lib of libraries) {
      counts[lib.id] = lib.total ?? libraryData[lib.id]?.total ?? 0
    }
    return counts
  }, [libraries, libraryData])

  const carouselItems = useMemo(
    () => selectHomeCarouselMedia(sortedLibraries, libraryData),
    [sortedLibraries, libraryData],
  )

  // 库列表还没回来先展示整页 loading；库为空时再等一下播放记录，
  // 以免在"空站点"和"有观看记录"两个终态之间闪空白。
  if (librariesLoading || (libraries.length === 0 && historyLoading)) {
    return <HomeLoadingState />
  }
  const empty =
    libraries.length === 0 &&
    history.length === 0

  if (empty && !historyFailed) {
    return <HomeEmptyState />
  }

  return (
    <div className="nook-home pb-10">
      <h1 className="sr-only">首页</h1>
      {/* 1. 顶部海报轮播区 */}
      {carouselItems.length > 0 && (
        <HomeCarouselSection items={carouselItems} libraryMap={libraryMap} />
      )}

      {/* 2. 继续观看（独立加载，未回来前展示同构骨架） */}
      {historyLoading && <ContinueWatchingSkeleton />}
      {historyFailed && (
        <div role="alert" className="flex items-center gap-3 text-sm text-(--app-muted)">
          继续观看加载失败
          <button type="button" className="btn-outline" onClick={() => {
            setHistoryFailed(false)
            setHistoryLoading(true)
            setHistoryAttempt(attempt => attempt + 1)
          }}>重试</button>
        </div>
      )}
      {!historyLoading && history.length > 0 && <ContinueWatchingSection history={history} onHistoryChanged={removeHistoryItem} />}

      {sortedLibraries.length > 0 && (
        <HomeLibrariesSection
          libraries={sortedLibraries}
          libraryData={libraryData}
          libraryCounts={libraryCounts}
          onNeedPreviews={fetchPreviews}
        />
      )}
    </div>
  )
}
