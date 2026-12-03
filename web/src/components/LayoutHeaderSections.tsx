import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Link, useLocation, useNavigate } from 'react-router-dom'
import { ArrowLeft, Film, LoaderCircle, Menu, Search, Star, X } from 'lucide-react'

import { ARTWORK, imageURL } from '../api/client'
import { mediaAPI, type MediaSearchPage } from '../api/library'
import type { LibraryPerson } from '../api/people'
import type { Media, User } from '../types'
import { favouriteMediaLink } from '../utils/mediaNavigation'
import { MEDIA_NAV_ITEMS, resolveHeaderBack, isSidebarLinkActive } from './layoutNavigation'
import { LayoutThemeToggle } from './LayoutThemeToggle'
import { LayoutUserMenu } from './LayoutUserMenu'
import { PersonAvatar } from './PersonAvatar'
import type { ThemeMode, useThemeMode } from './useThemeMode'

type LayoutThemeState = ReturnType<typeof useThemeMode>

type LayoutPermissionState = {
  can: (key: string) => boolean
  isAdmin: boolean
}

type LayoutHeaderProps = {
  permissions: LayoutPermissionState
  theme: LayoutThemeState
  onOpenMobileDrawer: () => void
  user: User | null | undefined
  onLogout: () => void
  showSidebar?: boolean
  hideSearch?: boolean
  pathname?: string
}

export function LayoutHeader({
  permissions,
  theme,
  onOpenMobileDrawer,
  user,
  onLogout,
  showSidebar,
  hideSearch,
  pathname = '',
}: LayoutHeaderProps) {
  const navigate = useNavigate()
  const { search, state } = useLocation()
  const [isProfileOpen, setIsProfileOpen] = useState(false)
  const headerBack = resolveHeaderBack(pathname, search, state?.segmentReturnTo)

  return (
    <header className="nook-header relative z-30 flex h-16 shrink-0 items-center justify-between gap-2 border-b border-(--app-border) bg-(--app-header-bg) px-3 sm:h-18 sm:gap-4 sm:px-4 md:px-8">
      {/* Left: back / menu / brand */}
      <div className="flex items-center gap-2 shrink-0 sm:gap-3">
        {headerBack ? (
          <button
            type="button"
            onClick={() => navigate(headerBack.to)}
            className="inline-flex items-center gap-1.5 rounded-xl border border-(--app-border) px-2.5 py-2 text-xs font-semibold text-(--app-subtle) transition-colors hover:bg-(--app-hover) hover:text-(--app-text) lg:hidden"
            title={headerBack.label}
          >
            <ArrowLeft size={16} />
            <span className="max-w-18 truncate sm:max-w-none">{headerBack.label}</span>
          </button>
        ) : null}
        <button
          onClick={onOpenMobileDrawer}
          className="rounded-xl border border-(--app-border) p-2.5 text-(--app-muted) hover:bg-(--app-hover) hover:text-(--app-text) transition-colors lg:hidden"
          title="打开菜单"
        >
          <Menu size={18} />
        </button>
        <Link to="/" className={`nook-brand flex items-center gap-2.5 ${showSidebar ? 'lg:hidden' : 'hidden sm:flex'}`}>
          <img
            src="/brand/logo-192.png?v=2"
            alt="Nook"
            className="h-9 w-9 rounded-lg object-contain"
          />
          <span className="hidden font-display text-lg font-black tracking-tight text-(--app-text) sm:inline-block">
            Nook
          </span>
        </Link>
      </div>

      {!showSidebar && <LayoutMediaNavigation />}

      {/* Middle: Search Box */}
      <div className="nook-header-search flex min-w-0 flex-1 max-w-xl mx-auto">
        {!hideSearch && <LayoutHeaderSearch />}
      </div>

      {/* Right: Actions (Theme Toggle & User Menu) */}
      <LayoutHeaderActions
        permissions={permissions}
        themeMode={theme.mode}
        onThemeChange={theme.setMode}
        user={user}
        isProfileOpen={isProfileOpen}
        onToggleProfile={() => setIsProfileOpen((open) => !open)}
        onCloseProfile={() => setIsProfileOpen(false)}
        onLogout={onLogout}
      />
    </header>
  )
}

function LayoutMediaNavigation() {
  const location = useLocation()

  return (
    <nav className="nook-media-navigation hidden lg:flex" aria-label="影视导航">
      {MEDIA_NAV_ITEMS.slice(0, 4).map((item) => {
        const active = isSidebarLinkActive(item.to, location.pathname, location.search, item.end)
        return (
          <Link key={item.to} to={item.to} aria-current={active ? 'page' : undefined}>
            {item.label}
          </Link>
        )
      })}
    </nav>
  )
}

const SEARCH_PAGE_SIZE = 8
const HEADER_SEARCH_OPTIONS = { groupSeries: true, includePeople: true }

type HeaderSearchResult =
  | { kind: 'person'; item: LibraryPerson }
  | { kind: 'media'; item: Media }

function headerResults(page: MediaSearchPage): HeaderSearchResult[] {
  const people = (page.people ?? []).map(item => ({ kind: 'person' as const, item }))
  const media = (page.items ?? []).map(item => ({ kind: 'media' as const, item }))
  return [...people.slice(0, 1), ...media, ...people.slice(1)]
}

function headerResultsHaveMore(response: MediaSearchPage, page: number): boolean {
  return page * SEARCH_PAGE_SIZE < Math.max(response.total ?? 0, response.people_total ?? 0)
}

function headerResultKey(result: HeaderSearchResult): string {
  return `${result.kind}:${result.item.id}`
}

function LayoutHeaderSearch() {
  const [query, setQuery] = useState('')
  const [isOpen, setIsOpen] = useState(false)
  const [loading, setLoading] = useState(false)
  const [loadingMore, setLoadingMore] = useState(false)
  const [searchFailed, setSearchFailed] = useState(false)
  const [retry, setRetry] = useState(0)
  const [results, setResults] = useState<HeaderSearchResult[]>([])
  const [hasMore, setHasMore] = useState(false)
  const containerRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLInputElement>(null)
  const isOpenRef = useRef(false)
  const suppressInputRef = useRef(false)
  // 递增序号守卫：快速连续输入时丢弃过期响应
  const searchSeqRef = useRef(0)
  const pageRef = useRef(0)
  const loadingMoreRef = useRef(false)
  const resultsRef = useRef<HeaderSearchResult[]>([])
  const hasMoreRef = useRef(false)
  const navigate = useNavigate()
  const location = useLocation()
  const locationKey = `${location.pathname}${location.search}`
  const prevLocationKeyRef = useRef(locationKey)

  const setSearchOpen = useCallback((open: boolean) => {
    isOpenRef.current = open
    setIsOpen(open)
  }, [])

  const dismissSearch = useCallback((clearQuery: boolean) => {
    suppressInputRef.current = true
    setSearchOpen(false)
    if (clearQuery) {
      searchSeqRef.current += 1
      pageRef.current = 0
      loadingMoreRef.current = false
      resultsRef.current = []
      hasMoreRef.current = false
      setQuery('')
      setResults([])
      setLoading(false)
      setLoadingMore(false)
      setSearchFailed(false)
      setHasMore(false)
    }
    inputRef.current?.blur()
    window.setTimeout(() => {
      suppressInputRef.current = false
    }, 0)
  }, [setSearchOpen])
  const dismissSearchRef = useRef(dismissSearch)
  useEffect(() => {
    dismissSearchRef.current = dismissSearch
  }, [dismissSearch])

  useEffect(() => {
    const trimmed = query.trim()
    if (!trimmed) {
      searchSeqRef.current += 1
      pageRef.current = 0
      loadingMoreRef.current = false
      resultsRef.current = []
      hasMoreRef.current = false
      setResults([])
      setLoading(false)
      setLoadingMore(false)
      setSearchFailed(false)
      setHasMore(false)
      isOpenRef.current = false
      setIsOpen(false)
      return
    }

    const seq = ++searchSeqRef.current
    pageRef.current = 0
    loadingMoreRef.current = false
    resultsRef.current = []
    hasMoreRef.current = false
    setResults([])
    setHasMore(false)
    setLoading(true)
    setLoadingMore(false)
    setSearchFailed(false)
    const timer = setTimeout(async () => {
      try {
        const res = await mediaAPI.searchPage(trimmed, 1, SEARCH_PAGE_SIZE, HEADER_SEARCH_OPTIONS)
        if (seq !== searchSeqRef.current) return
        const items = headerResults(res)
        const more = headerResultsHaveMore(res, 1)
        pageRef.current = 1
        resultsRef.current = items
        hasMoreRef.current = more
        setResults(items)
        setHasMore(more)
        if (isOpenRef.current && !suppressInputRef.current) setIsOpen(true)
      } catch {
        if (seq === searchSeqRef.current) setSearchFailed(true)
      } finally {
        if (seq === searchSeqRef.current) setLoading(false)
      }
    }, 250)

    return () => clearTimeout(timer)
  }, [query, retry])

  useLayoutEffect(() => {
    if (prevLocationKeyRef.current === locationKey) return
    prevLocationKeyRef.current = locationKey
    dismissSearchRef.current(true)
  }, [locationKey])

  useEffect(() => {
    function handlePointerDown(e: PointerEvent) {
      if (!isOpenRef.current) return
      const root = containerRef.current
      if (root && e.composedPath().includes(root)) return
      dismissSearchRef.current(false)
    }
    document.addEventListener('pointerdown', handlePointerDown, true)
    return () => document.removeEventListener('pointerdown', handlePointerDown, true)
  }, [])

  const loadMore = async () => {
    const trimmed = query.trim()
    if (!trimmed || loading || loadingMoreRef.current || !hasMoreRef.current) return

    const seq = searchSeqRef.current
    const nextPage = pageRef.current + 1
    loadingMoreRef.current = true
    setLoadingMore(true)

    try {
      const res = await mediaAPI.searchPage(trimmed, nextPage, SEARCH_PAGE_SIZE, HEADER_SEARCH_OPTIONS)
      if (seq !== searchSeqRef.current) return

      const incoming = headerResults(res)
      const currentResults = resultsRef.current
      const known = new Set(currentResults.map(headerResultKey))
      const nextResults = [...currentResults, ...incoming.filter(item => !known.has(headerResultKey(item)))]
      const more = headerResultsHaveMore(res, nextPage)
      pageRef.current = nextPage
      resultsRef.current = nextResults
      hasMoreRef.current = more
      setResults(nextResults)
      setHasMore(more)
    } catch {
      // 请求失败时保留当前结果，继续滚动可重试
    } finally {
      if (seq === searchSeqRef.current) {
        loadingMoreRef.current = false
        setLoadingMore(false)
      }
    }
  }

  const handleSelect = (result: HeaderSearchResult) => {
    if (suppressInputRef.current) return
    dismissSearch(true)
    if (result.kind === 'person') {
      navigate(`/people/${encodeURIComponent(result.item.id)}`, { state: { from: locationKey } })
    } else {
      navigate(favouriteMediaLink(result.item))
    }
  }

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.nativeEvent.isComposing) return
    if (e.key === 'Escape') {
      dismissSearch(false)
    } else if (e.key === 'Enter' && results.length > 0) {
      handleSelect(results[0])
    }
  }

  return (
    <div ref={containerRef} className="relative w-full">
      <div className="relative flex items-center">
        <Search
          size={15}
          className="absolute left-3 text-(--app-muted) pointer-events-none transition-colors group-focus-within:text-brand-500 sm:left-3.5 sm:text-[16px]"
        />
        <input
          ref={inputRef}
          type="text"
          value={query}
          onChange={(e) => {
            if (suppressInputRef.current) return
            const nextQuery = e.target.value
            setQuery(nextQuery)
            if (nextQuery.trim() && document.activeElement === inputRef.current) {
              setSearchOpen(true)
            } else if (!nextQuery.trim()) {
              setSearchOpen(false)
            }
          }}
          onFocus={() => {
            if (suppressInputRef.current) return
            if (query.trim()) setSearchOpen(true)
          }}
          onKeyDown={handleKeyDown}
          aria-label="搜索影片或人物"
          placeholder="搜索影片或人物…"
          className="w-full h-9 sm:h-10 pl-8 sm:pl-10 pr-8 sm:pr-9 rounded-xl sm:rounded-2xl border border-(--app-border) bg-(--app-panel) text-xs sm:text-sm text-(--app-text) placeholder:text-(--app-muted) shadow-xs outline-hidden transition-all duration-200 focus:border-brand-500 focus:ring-2 focus:ring-brand-500/20 focus:bg-(--app-panel-elevated)"
        />
        {loading ? (
          <LoaderCircle size={15} className="absolute right-3.5 text-brand-500 animate-spin" />
        ) : query ? (
          <button
            type="button"
            onClick={() => {
              dismissSearch(true)
            }}
            className="absolute right-3 text-(--app-muted) hover:text-(--app-text) p-0.5 rounded-lg"
          >
            <X size={15} />
          </button>
        ) : null}
      </div>

      {/* Search Dropdown Results */}
      {isOpen && query.trim() && typeof document !== 'undefined'
        ? createPortal(
            <div
              aria-hidden="true"
              className="fixed inset-0 z-25"
              onPointerDown={() => dismissSearch(false)}
            />,
            document.body,
          )
        : null}
      {isOpen && query.trim() ? (
          <div
            onScroll={(e) => {
              const target = e.currentTarget
              if (target.scrollHeight - target.scrollTop - target.clientHeight < 80) {
                void loadMore()
              }
            }}
            className="absolute top-full left-0 right-0 mt-2 max-h-96 overflow-y-auto overscroll-contain rounded-2xl border border-(--app-border) bg-(--app-panel) p-2 shadow-2xl z-50 backdrop-blur-xl max-sm:fixed max-sm:inset-x-3 max-sm:top-16"
          >
            {results.length === 0 && loading ? (
              <div className="flex items-center justify-center gap-2 py-8 text-xs text-(--app-muted)">
                <LoaderCircle size={14} className="text-brand-500 animate-spin" />
                正在搜索…
              </div>
            ) : searchFailed ? (
              <div role="alert" className="flex flex-wrap items-center justify-center gap-2 py-6 text-xs text-(--app-muted)">
                搜索失败 <button type="button" className="btn-outline min-h-8" onClick={() => setRetry(value => value + 1)}>重试</button>
              </div>
            ) : results.length === 0 ? (
              <div className="py-8 text-center text-xs text-(--app-muted)">
                未搜索到与 “{query}” 相关的影片或人物
              </div>
            ) : (
              <div className="space-y-1">
                {results.map((result) => (
                  <button
                    key={headerResultKey(result)}
                    type="button"
                    onPointerDown={(e) => {
                      if (e.button !== 0) return
                      e.preventDefault()
                      handleSelect(result)
                    }}
                    onClick={() => handleSelect(result)}
                    className="flex w-full items-center gap-3 rounded-xl p-2 text-left transition-colors hover:bg-(--app-hover) group"
                  >
                    {result.kind === 'person' ? (
                      <>
                        <PersonAvatar name={result.item.name} src={result.item.image_url} compact className="h-12 w-9 rounded-lg" />
                        <span className="min-w-0 flex-1">
                          <span className="block truncate text-xs font-bold text-(--app-text) group-hover:text-brand-500">{result.item.name}</span>
                          <span className="text-[10px] text-(--app-muted)">人物</span>
                        </span>
                      </>
                    ) : <HeaderSearchMedia item={result.item} />}
                  </button>
                ))}
                {loadingMore && (
                  <div className="flex items-center justify-center gap-2 py-3 text-[10px] text-(--app-muted)">
                    <LoaderCircle size={12} className="text-brand-500 animate-spin" />
                    正在加载更多…
                  </div>
                )}
                {!loadingMore && !hasMore && results.length > 0 && (
                  <div className="py-2 text-center text-[10px] text-(--app-muted)">
                    已显示全部 {results.length} 条结果
                  </div>
                )}
              </div>
            )}
          </div>
        ) : null}
    </div>
  )
}

function HeaderSearchMedia({ item }: { item: Media }) {
  return (
    <>
      <div className="relative h-12 w-9 shrink-0 overflow-hidden rounded-lg bg-(--app-panel-soft)">
        {item.poster_url ? (
          <img
            src={imageURL(item.poster_url, item.updated_at, ARTWORK.posterCard)}
            alt=""
            className="h-full w-full object-cover"
            loading="lazy"
          />
        ) : (
          <div className="flex h-full w-full items-center justify-center text-(--app-muted)">
            <Film size={14} />
          </div>
        )}
      </div>

      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-1.5">
          <p className="truncate text-xs font-bold text-(--app-text) group-hover:text-brand-500">
            {item.title}
          </p>
          {(item.display_library_name || item.library_name) && (
            <span className="shrink-0 text-[9px] px-1.5 py-0.5 rounded-sm bg-(--app-panel-elevated) border border-(--app-border) text-(--app-muted) max-w-[130px] truncate">
              {item.display_library_name || item.library_name}
            </span>
          )}
        </div>
        <div className="flex items-center gap-2 text-[10px] text-(--app-muted) mt-0.5">
          {item.year > 0 && <span>{item.year}</span>}
          {item.rating > 0 && (
            <span className="flex items-center gap-0.5 text-[#c9954a]">
              <Star size={9} fill="currentColor" />
              {item.rating.toFixed(1)}
            </span>
          )}
          {item.video_codec && (
            <span className="uppercase text-[9px] px-1 py-0.2 rounded-sm border border-(--app-border)">
              {item.video_codec}
            </span>
          )}
        </div>
      </div>
    </>
  )
}

type LayoutHeaderActionsProps = {
  permissions: LayoutPermissionState
  themeMode: ThemeMode
  onThemeChange: (mode: ThemeMode) => void
  user: User | null | undefined
  isProfileOpen: boolean
  onToggleProfile: () => void
  onCloseProfile: () => void
  onLogout: () => void
}

function LayoutHeaderActions({
  themeMode,
  onThemeChange,
  user,
  isProfileOpen,
  onToggleProfile,
  onCloseProfile,
  onLogout,
}: LayoutHeaderActionsProps) {
  return (
    <div className="flex shrink-0 items-center gap-2 sm:gap-3 md:gap-4">
      <div className="hidden items-center gap-3 sm:flex md:gap-4">
        <LayoutThemeToggle mode={themeMode} onChange={onThemeChange} />
        <span className="h-6 w-px bg-(--app-border)" />
      </div>
      <LayoutUserMenu
        user={user}
        isOpen={isProfileOpen}
        onToggle={onToggleProfile}
        onClose={onCloseProfile}
        onLogout={onLogout}
        themeMode={themeMode}
        onThemeChange={onThemeChange}
      />
    </div>
  )
}
