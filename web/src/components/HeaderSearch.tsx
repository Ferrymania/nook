import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react'
import { createPortal } from 'react-dom'
import { useLocation, useNavigate, useNavigationType } from 'react-router-dom'
import { ArrowUpRight, History, LoaderCircle, Search, Star, X } from 'lucide-react'

import { ARTWORK, imageURL } from '../api/client'
import { mediaAPI } from '../api/library'
import { artworkSources } from '../utils/artworkSources'
import {
  mergeSearchPage, recentSearches, searchCategories, searchHasMore,
  type SearchCategory, type SearchResult,
} from '../utils/headerSearch'
import { ArtworkImage } from './ArtworkImage'
import { PersonAvatar } from './PersonAvatar'

const PAGE_SIZE = 12
const EMPTY = { rows: [] as SearchResult[], page: 0, total: 0, people: 0 }
const categories = Object.keys(searchCategories) as SearchCategory[]
type SavedSearch = {
  origin: string
  query: string
  category: SearchCategory
  data: typeof EMPTY
  scrollTop: number
  active: string
}

export function HeaderSearch({ userId }: { userId?: string }) {
  const { key, state } = useLocation()
  const action = useNavigationType()
  // 只为打开结果的那次导航留一份快照，不把媒体资料写入浏览器存储。
  const [saved, setSaved] = useState<SavedSearch>()
  const restore = action === 'POP' && saved?.origin === key ? saved : undefined
  useEffect(() => {
    // 在路由切换后消费快照。首页首次载入同样是 POP，不能在点击结果时清空。
    if (!state?.fromHeaderSearch) setSaved(undefined)
  }, [key, state])

  return <SearchBox key={key} initial={restore} userId={userId} onSave={setSaved} />
}

function SearchBox({ initial, userId, onSave }: {
  initial?: SavedSearch
  userId?: string
  onSave: (saved: SavedSearch) => void
}) {
  const navigate = useNavigate()
  const location = useLocation()
  const storageKey = userId && 'nook.search.recent.' + userId
  const [recent, setRecent] = useState<string[]>(() => {
    try {
      return storageKey ? recentSearches(JSON.parse(localStorage.getItem(storageKey) ?? '[]')) : []
    } catch { return [] }
  })
  const [mobile, setMobile] = useState(() => window.matchMedia('(max-width: 639px)').matches)
  const [open, setOpen] = useState(Boolean(initial))
  const [query, setQuery] = useState(initial?.query ?? '')
  const [category, setCategory] = useState<SearchCategory>(initial?.category ?? 'all')
  const [data, setData] = useState(initial?.data ?? EMPTY)
  const [requested, setRequested] = useState(0)
  const [failed, setFailed] = useState(false)
  const [composing, setComposing] = useState(false)
  const [active, setActive] = useState(initial?.active ?? '')
  const root = useRef<HTMLDivElement>(null)
  const backdrop = useRef<HTMLDivElement>(null)
  const dialog = useRef<HTMLDialogElement>(null)
  const input = useRef<HTMLInputElement>(null)
  const list = useRef<HTMLDivElement>(null)
  const scrollTop = useRef(initial?.scrollTop ?? 0)
  const listId = useId()
  const term = query.trim()
  const rows = category === 'all' ? data.rows : data.rows.filter(row => row.kind === category)
  const more = searchHasMore(category, data.page * PAGE_SIZE, data.total, data.people)
  const activeIndex = term ? rows.findIndex(row => row.key === active) : recent.indexOf(active)

  useEffect(() => {
    const media = window.matchMedia('(max-width: 639px)')
    const resize = () => setMobile(media.matches)
    media.addEventListener('change', resize)
    return () => media.removeEventListener('change', resize)
  }, [])

  useLayoutEffect(() => {
    if (!open) return
    const modal = dialog.current
    modal?.showModal()
    input.current?.focus({ preventScroll: true })
    if (list.current) list.current.scrollTop = scrollTop.current
    return () => modal?.close()
  }, [mobile, open])

  useEffect(() => {
    if (mobile || !open) return
    const outside = (event: PointerEvent) => {
      if (event.target === backdrop.current) return
      if (root.current && !event.composedPath().includes(root.current)) {
        setOpen(false)
        setComposing(false)
        input.current?.blur()
      }
    }
    document.addEventListener('pointerdown', outside, true)
    return () => document.removeEventListener('pointerdown', outside, true)
  }, [mobile, open])

  useEffect(() => {
    if (!term || !requested || !open || composing) return
    const controller = new AbortController()
    const { signal } = controller
    const timer = window.setTimeout(async () => {
      try {
        const page = await mediaAPI.searchPage(term, requested, PAGE_SIZE, {
          groupSeries: true, includePeople: true, signal,
        })
        if (signal.aborted) return
        setData(current => ({
          rows: mergeSearchPage(current.rows, term, page.items ?? [], page.people ?? []),
          page: requested,
          total: page.total ?? 0,
          people: page.people_total ?? 0,
        }))
      } catch {
        if (!signal.aborted) setFailed(true)
      } finally {
        if (!signal.aborted) setRequested(0)
      }
    }, requested === 1 ? 250 : 0)
    return () => {
      window.clearTimeout(timer)
      controller.abort()
    }
  }, [term, requested, open, composing])

  function updateRecent(values: string[]) {
    const next = recentSearches(values)
    setRecent(next)
    if (!storageKey) return
    try {
      if (next.length) localStorage.setItem(storageKey, JSON.stringify(next))
      else localStorage.removeItem(storageKey)
    } catch { /* 隐私模式下仅保留本次搜索记录。 */ }
  }

  function changeCategory(next: SearchCategory) {
    setCategory(next)
    setActive('')
    scrollTop.current = 0
    if (list.current) list.current.scrollTop = 0
  }

  function changeQuery(value: string) {
    setQuery(value)
    setOpen(true)
    if (value.trim() === term) return
    changeCategory('all')
    setData(EMPTY)
    setFailed(false)
    setRequested(value.trim() ? 1 : 0)
  }

  function dismiss() {
    setOpen(false)
    setComposing(false)
    input.current?.blur()
  }

  function select(row: SearchResult) {
    updateRecent([term, ...recent])
    onSave({ origin: location.key, query, category, data, scrollTop: list.current?.scrollTop ?? 0, active: row.key })
    dismiss()
    navigate(row.to, { state: { fromHeaderSearch: true } })
  }

  function repeat(value: string) {
    changeQuery(value)
    input.current?.focus()
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (composing || event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229) return
    if (event.key === 'Escape') {
      event.preventDefault()
      dismiss()
      return
    }
    const count = term ? rows.length : recent.length
    if (!count) return
    if (event.key === 'Enter') {
      event.preventDefault()
      if (!term && activeIndex >= 0) repeat(recent[activeIndex])
      else if (term && activeIndex >= 0) select(rows[activeIndex])
      else if (term && rows[0].exact) select(rows[0])
      else if (term) highlight(0)
    } else if (event.key === 'ArrowUp' || event.key === 'ArrowDown') {
      event.preventDefault()
      const next = event.key === 'ArrowDown' ? activeIndex + 1 : activeIndex < 0 ? count - 1 : activeIndex - 1
      highlight((next + count) % count)
    }
  }

  function highlight(index: number) {
    setActive(term ? rows[index].key : recent[index])
    document.getElementById(listId + '-' + index)?.scrollIntoView({ block: 'nearest' })
  }

  const field = (
    <div className="relative flex min-w-0 flex-1 items-center">
      <Search size={16} className="pointer-events-none absolute left-3.5 text-(--app-muted)" />
      <input ref={input} type="text" role="combobox" autoComplete="off" enterKeyHint="search"
        aria-label="搜索影片或人物" placeholder="搜索电影、剧集或人物…" value={query}
        aria-expanded={open} aria-autocomplete="list" aria-controls={open ? listId : undefined}
        aria-activedescendant={open && activeIndex >= 0 ? listId + '-' + activeIndex : undefined}
        onFocus={() => setOpen(true)} onChange={event => changeQuery(event.target.value)}
        onCompositionStart={() => setComposing(true)} onCompositionEnd={() => setComposing(false)}
        onKeyDown={onKeyDown}
        className="h-10 w-full rounded-full border border-transparent bg-(--app-control-bg) px-10 text-base text-(--app-text) placeholder:text-(--app-muted) focus:outline-2 focus:outline-(--app-brand-border) sm:text-sm" />
      {query && (
        <button type="button" aria-label="清空搜索" onClick={() => repeat('')}
          className="absolute right-0 grid size-10 place-items-center rounded-full text-(--app-muted) hover:text-(--app-text)"><X size={16} /></button>
      )}
    </div>
  )

  const panel = (
    <div className={mobile ? 'flex min-h-0 flex-1 flex-col' : 'absolute top-full right-0 z-50 mt-2 flex max-h-[min(32rem,calc(100dvh-6rem))] w-full min-w-80 flex-col overflow-hidden rounded-2xl border border-(--app-border) bg-(--app-panel-elevated) shadow-xl'}>
      {term ? (
        <div role="group" aria-label="搜索分类" className="flex shrink-0 gap-1 border-b border-(--app-border) p-2">
          {categories.map(value => (
            <button type="button" key={value} aria-pressed={category === value}
              onClick={() => {
                changeCategory(value)
                if (!mobile) input.current?.focus()
              }}
              className="min-h-10 flex-1 rounded-lg text-sm font-medium text-(--app-muted) hover:bg-(--app-hover) aria-pressed:bg-(--app-brand-soft) aria-pressed:text-(--app-brand-text) sm:min-h-8">
              {searchCategories[value]}
            </button>
          ))}
        </div>
      ) : recent.length > 0 && (
        <div className="flex shrink-0 items-center justify-between px-4 pt-2 text-xs text-(--app-muted)">
          <span>最近搜索</span>
          <button type="button" onClick={() => { updateRecent([]); setActive(''); input.current?.focus() }} className="py-2 hover:text-(--app-text)">清空记录</button>
        </div>
      )}
      <div ref={list} className="min-h-0 overflow-y-auto overscroll-contain p-2" onScroll={event => {
        const el = event.currentTarget
        scrollTop.current = el.scrollTop
        if (!failed && !requested && more && el.scrollHeight - el.scrollTop - el.clientHeight < 72) setRequested(data.page + 1)
      }}>
        <div role="listbox" id={listId} aria-label={term ? '搜索结果' : '最近搜索'} aria-busy={!!requested}>
          {term ? rows.map((row, index) => (
            <button type="button" role="option" key={row.key} tabIndex={-1} id={listId + '-' + index}
              aria-selected={activeIndex === index} onClick={() => select(row)}
              className="flex w-full items-center gap-3 rounded-xl p-2 text-left hover:bg-(--app-hover) aria-selected:bg-(--app-brand-soft)">
              <ResultContent row={row} />
            </button>
          )) : recent.map((value, index) => (
            <div key={value} className="flex items-center rounded-lg hover:bg-(--app-hover)">
              <button type="button" role="option" id={listId + '-' + index} tabIndex={-1} aria-selected={activeIndex === index}
                onClick={() => repeat(value)} className="flex min-h-11 min-w-0 flex-1 items-center gap-2 rounded-lg px-2 text-sm aria-selected:bg-(--app-brand-soft)">
                <History size={15} className="shrink-0 text-(--app-muted)" /><span className="truncate">{value}</span>
              </button>
              <button type="button" aria-label={'删除搜索记录 ' + value} onClick={() => {
                updateRecent(recent.filter(item => item !== value))
                input.current?.focus()
              }} className="grid size-11 place-items-center text-(--app-muted) hover:text-(--app-text)"><X size={15} /></button>
            </div>
          ))}
        </div>
        <div role="status" className="text-center text-sm text-(--app-muted)">
          {!term ? !recent.length && <p className="py-6">输入片名、原名或人物姓名</p>
            : failed ? <p className="py-4">{data.page ? '加载更多失败' : '搜索失败'}
              <button type="button" onClick={() => { setFailed(false); setRequested(data.page + 1) }}
                className="ml-3 rounded-lg px-3 py-2 text-(--app-brand-text) hover:bg-(--app-hover)">重试</button></p>
            : requested ? <p className="flex items-center justify-center gap-2 py-5"><LoaderCircle size={16} className="animate-spin" />{data.page ? '正在加载更多…' : '正在搜索…'}</p>
            : more ? <button type="button" className="w-full rounded-lg py-3 text-(--app-brand-text) hover:bg-(--app-hover)" onClick={() => setRequested(data.page + 1)}>
              {rows.length ? '加载更多' : '已加载的结果中没有匹配项，继续加载'}
            </button>
            : !rows.length && <p className="py-6">未找到相关{category === 'all' ? '影片或人物' : searchCategories[category]}</p>}
        </div>
      </div>
    </div>
  )

  if (mobile) return <>
    <button type="button" aria-label="搜索影片或人物" aria-haspopup="dialog" onClick={() => setOpen(true)}
      className="flex h-10 w-full min-w-0 items-center gap-2 rounded-full bg-(--app-control-bg) px-3 text-sm text-(--app-muted)">
      <Search size={16} className="shrink-0" /><span className="truncate">{query || '搜索影片或人物'}</span>
    </button>
    {open && createPortal(
      <dialog ref={dialog} aria-label="搜索影片或人物" onCancel={dismiss}
        className="m-0 h-dvh max-h-full w-full max-w-full bg-(--app-panel-elevated) p-0 text-(--app-text)">
        <div className="flex h-full flex-col pt-[env(safe-area-inset-top)] pb-[env(safe-area-inset-bottom)]">
          <div className="flex shrink-0 items-center gap-3 px-4 py-3">
            {field}
            <button type="button" onClick={dismiss} className="min-h-11 text-sm">取消</button>
          </div>
          {panel}
        </div>
      </dialog>, document.body,
    )}
  </>
  return (
    <div ref={root} className="relative w-full" onBlur={event => {
      if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) {
        setOpen(false)
        setComposing(false)
      }
    }} onKeyDown={event => { if (event.target !== input.current && event.key === 'Escape') dismiss() }}>
      {field}
      {open && createPortal(
        <div ref={backdrop} className="fixed inset-0 z-25" aria-hidden="true" onClick={dismiss} />, document.body,
      )}
      {open && panel}
    </div>
  )
}

function ResultContent({ row }: { row: SearchResult }) {
  const media = row.kind === 'person' ? null : row.item
  return <>
    {row.kind === 'person' ? (
      <PersonAvatar name={row.title} src={row.item.image_url} compact className="size-10 rounded-full" />
    ) : (
      <ArtworkImage sources={artworkSources(row.item, 'poster').map(url => imageURL(url, row.item.updated_at, ARTWORK.posterTiny))}
        compact alt="" className="h-14 w-10 shrink-0 rounded-lg object-cover" fallbackClassName="h-14 w-10 shrink-0 rounded-lg" />
    )}
    <span className="min-w-0 flex-1">
      <span className="block truncate text-sm font-semibold text-(--app-text)">{row.title}</span>
      <span className="mt-1 flex items-center gap-2 text-xs text-(--app-muted)">
        <span className="shrink-0">{searchCategories[row.kind]}</span>
        {media && media.year > 0 && <span>{media.year}</span>}
        {media && media.rating > 0 && <span className="flex items-center gap-0.5 text-(--app-brand-text)"><Star size={11} fill="currentColor" />{media.rating.toFixed(1)}</span>}
        {media && <span className="truncate">{media.display_library_name || media.library_name}</span>}
      </span>
    </span>
    <ArrowUpRight size={15} className="shrink-0 text-(--app-muted)" />
  </>
}
