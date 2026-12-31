import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import toast from 'react-hot-toast'

import { libraryAPI, mediaAPI } from '../api/library'
import type { Library, Media } from '../types'
import { invalidateLibraries, peekLibrary, rememberLibrary, resolveLibrary } from '../utils/libraryCache'
import { groupSeries, isEpisodeLike, type SeriesCard } from '../utils/groupSeries'
import {
  EMPTY_LIBRARY_FILTERS,
  serializeLibraryFilters,
  type LibraryFilterParams,
} from '../utils/libraryFilters'
import { libraryMediaSortField, type SortField, type SortOrder } from '../utils/mediaSort'
import { MAX_RESTORE_PAGES, readListPosition, writeListPosition } from '../hooks/useListPositionMemory'
import { isSeriesLibraryType } from './librariesPageModel'

export function useLibraryData(
  libraryID: string,
  selectedSeries: SeriesCard | null,
  sortField: SortField,
  sortOrder: SortOrder,
  filters: LibraryFilterParams = EMPTY_LIBRARY_FILTERS,
) {
  const [library, setLibrary] = useState<Library | null>(null)
  const [items, setItems] = useState<Media[]>([])
  const [serverSeriesCards, setServerSeriesCards] = useState<SeriesCard[]>([])
  const [seriesDetail, setSeriesDetail] = useState<{ series: SeriesCard; items: Media[]; cast?: Media['cast'] }>()
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [hasMore, setHasMore] = useState(false)
  const [loadingSeriesEpisodes, setLoadingSeriesEpisodes] = useState(false)

  const isSeriesLibrary = isSeriesLibraryType(library?.type)
  const hasEpisodicItems = useMemo(() => items.some(isEpisodeLike), [items])
  const isSeries = isSeriesLibrary || serverSeriesCards.length > 0 || hasEpisodicItems

  const seriesCards = useMemo(() => {
    if (isSeriesLibrary) return serverSeriesCards
    if (!isSeries || items.length === 0) return []
    return groupSeries(items)
  }, [isSeries, isSeriesLibrary, items, serverSeriesCards])

  const [reloadTick, setReloadTick] = useState(0)
  const requestSeqRef = useRef(0)
  const nextPageRef = useRef(2)
  const loadedCountRef = useRef(0)
  const totalRef = useRef(0)
  const hasMoreRef = useRef(false)
  const libraryRef = useRef<Library | null>(null)
  const modeRef = useRef<'media' | 'series'>('media')
  const moreInFlightRef = useRef(false)

  // 分页位置按「媒体库 + 排序 + 筛选」记忆：详情页返回、甚至换完排序或筛选后
  // 再切回来，都能回到上次加载到的页数。
  const filterKey = serializeLibraryFilters(filters)
  const getListRequest = useCallback((seriesMode: boolean) => {
    const sort = libraryMediaSortField(sortField, seriesMode)
    return {
      options: { sort, order: sortOrder, filters },
      positionKey: `library:${libraryID}:${sort}:${sortOrder}:${filterKey}`,
    }
  }, [filterKey, filters, libraryID, sortField, sortOrder])

  // 拉取并追加下一页。滚动哨兵、按钮和首屏分页恢复共用这一条路径，
  // 避免两套分页逻辑各自算页码。
  const appendNextPage = useCallback(async () => {
    const lib = libraryRef.current
    if (!lib || !hasMoreRef.current) return false
    const seq = requestSeqRef.current
    const page = nextPageRef.current
    const seriesMode = modeRef.current === 'series'
    const { options, positionKey } = getListRequest(seriesMode)
    try {
      if (seriesMode) {
        const data = await libraryAPI.listSeries(libraryID, page, LIBRARY_PAGE_SIZE, options)
        if (seq !== requestSeqRef.current) return false
        const pageItems = data.items ?? []
        setServerSeriesCards((prev) => [...prev, ...pageItems])
        loadedCountRef.current += pageItems.length
        totalRef.current = data.total ?? totalRef.current
        nextPageRef.current = page + 1
        hasMoreRef.current = pageItems.length > 0 && loadedCountRef.current < totalRef.current
      } else {
        const data = await libraryAPI.listMedia(libraryID, page, LIBRARY_PAGE_SIZE, options)
        if (seq !== requestSeqRef.current) return false
        const pageItems = data.items ?? []
        setItems((prev) => [...prev, ...pageItems])
        loadedCountRef.current += pageItems.length
        totalRef.current = data.total ?? totalRef.current
        nextPageRef.current = page + 1
        hasMoreRef.current = pageItems.length > 0 && loadedCountRef.current < totalRef.current
      }
      setTotal(totalRef.current)
      setHasMore(hasMoreRef.current)
      writeListPosition(positionKey, page)
      return true
    } catch {
      if (seq === requestSeqRef.current) {
        toast.error('媒体库加载失败')
        hasMoreRef.current = false
        setHasMore(false)
      }
      return false
    }
  }, [getListRequest, libraryID])

  const loadMore = useCallback(async () => {
    if (moreInFlightRef.current || !hasMoreRef.current) return
    moreInFlightRef.current = true
    setLoadingMore(true)
    try {
      await appendNextPage()
    } finally {
      moreInFlightRef.current = false
      setLoadingMore(false)
    }
  }, [appendNextPage])

  useEffect(() => {
    if (!libraryID) return
    const seq = ++requestSeqRef.current
    let cancelled = false
    nextPageRef.current = 2
    loadedCountRef.current = 0
    totalRef.current = 0
    hasMoreRef.current = false
    moreInFlightRef.current = false
    setLoading(true)
    setLoadingMore(false)
    setHasMore(false)
    setLibrary(null)
    setItems([])
    setServerSeriesCards([])
    setSeriesDetail(undefined)
    setTotal(0)

    const bootstrap = async () => {
      let lib = peekLibrary(libraryID) ?? null
      if (lib) {
        libraryRef.current = lib
        setLibrary(lib)
      }
      try {
        const resolved = await resolveLibrary(libraryID)
        if (cancelled || seq !== requestSeqRef.current) return
        if (resolved !== lib) {
          lib = resolved
          libraryRef.current = lib
          setLibrary(lib)
        }
      } catch {
        if (!cancelled && seq === requestSeqRef.current) {
          libraryRef.current = null
          setLibrary(null)
          setLoading(false)
          toast.error('媒体库不存在或无权限')
        }
        return
      }
      if (!lib || cancelled || seq !== requestSeqRef.current) return

      const seriesMode = isSeriesLibraryType(lib.type)
      modeRef.current = seriesMode ? 'series' : 'media'
      const { options, positionKey } = getListRequest(seriesMode)
      const pageSize = LIBRARY_PAGE_SIZE
      try {
        if (seriesMode) {
          const data = await libraryAPI.listSeries(libraryID, 1, pageSize, options)
          if (cancelled || seq !== requestSeqRef.current) return
          const pageItems = data.items ?? []
          setServerSeriesCards(pageItems)
          loadedCountRef.current = pageItems.length
          totalRef.current = data.total ?? pageItems.length
        } else {
          const data = await libraryAPI.listMedia(libraryID, 1, pageSize, options)
          if (cancelled || seq !== requestSeqRef.current) return
          const pageItems = data.items ?? []
          setItems(pageItems)
          loadedCountRef.current = pageItems.length
          totalRef.current = data.total ?? pageItems.length
        }
        setTotal(totalRef.current)
        hasMoreRef.current = loadedCountRef.current < totalRef.current
        setHasMore(hasMoreRef.current)

        // 按记忆的分页位置把后续页补回来：从详情页返回时直接回到上次翻到的
        // 位置，而不是只剩第一页。超出上限的部分继续交给底部哨兵按需加载。
        const restoreTarget = Math.min(readListPosition(positionKey, 1), MAX_RESTORE_PAGES)
        while (
          !cancelled &&
          seq === requestSeqRef.current &&
          hasMoreRef.current &&
          nextPageRef.current <= restoreTarget
        ) {
          const advanced = await appendNextPage()
          if (!advanced) break
        }
      } catch {
        if (!cancelled && seq === requestSeqRef.current) {
          toast.error('媒体库加载失败')
        }
      } finally {
        if (!cancelled && seq === requestSeqRef.current) {
          setLoading(false)
        }
      }
    }

    void bootstrap()
    return () => {
      cancelled = true
      libraryRef.current = null
      requestSeqRef.current += 1
    }
  }, [appendNextPage, getListRequest, libraryID, reloadTick])

  useEffect(() => {
    setSeriesDetail(undefined)
    if (!libraryID || library?.id !== libraryID || !selectedSeries) {
      setLoadingSeriesEpisodes(false)
      return
    }
    let cancelled = false
    setLoadingSeriesEpisodes(isSeriesLibrary)
    // 混合库在本地分组，分集已在列表中，只需取代表条目的演员表。
    const request = isSeriesLibrary
      ? libraryAPI.listSeriesEpisodes(libraryID, selectedSeries.key, selectedSeries.rep.id, { includeCast: true })
      : mediaAPI.get(selectedSeries.rep.id).then(({ cast }) => ({ items: [], cast }))
    request
      .then(({ items, cast }) => {
        if (!cancelled) setSeriesDetail({ series: selectedSeries, items, cast })
      })
      .catch(() => {
        if (!cancelled && isSeriesLibrary) toast.error('剧集列表加载失败')
      })
      .finally(() => {
        if (!cancelled) setLoadingSeriesEpisodes(false)
      })
    return () => { cancelled = true }
  }, [libraryID, library?.id, isSeriesLibrary, selectedSeries])

  const reloadCurrentLibrary = useCallback(() => {
    invalidateLibraries(libraryID)
    setReloadTick((tick) => tick + 1)
  }, [libraryID])

  const updateLibrary = useCallback((updated: Library) => {
    if (libraryRef.current?.id !== updated.id) return
    rememberLibrary(updated)
    libraryRef.current = updated
    setLibrary(updated)
  }, [])

  const loadedCount = isSeriesLibrary ? serverSeriesCards.length : items.length
  const loadingAllText =
    !loading && hasMore
      ? `已加载 ${loadedCount} / ${total}，向下滚动继续加载`
      : ''

  const detail = seriesDetail?.series === selectedSeries ? seriesDetail : undefined
  return {
    library,
    items,
    seriesEpisodeItems: detail?.items ?? [],
    detailSeries: detail?.cast?.length
      ? { ...detail.series, rep: { ...detail.series.rep, cast: detail.cast } }
      : selectedSeries,
    total,
    loading,
    loadingMore,
    hasMore,
    loadMore,
    loadingSeriesEpisodes,
    isSeriesLibrary,
    isSeries,
    seriesCards,
    loadingAllText,
    reloadCurrentLibrary,
    updateLibrary,
  }
}

// Keep the initial request small; the sentinel loads subsequent pages.
const LIBRARY_PAGE_SIZE = 60
