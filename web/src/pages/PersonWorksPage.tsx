import { useEffect, useState } from 'react'
import { useLocation, useParams, useSearchParams } from 'react-router-dom'
import { ChevronLeft, ChevronRight, LoaderCircle } from 'lucide-react'

import { peopleAPI, type PersonWorks } from '../api/people'
import { MediaCard } from '../components/MediaCard'
import { PageBackButton } from '../components/PageBackButton'
import { PersonAvatar } from '../components/PersonAvatar'
import { MEDIA_GRID_CLASS } from '../components/VirtualMediaGrid'
import { favouriteMediaLink } from '../utils/mediaNavigation'

export function PersonWorksPage() {
  const { id = '' } = useParams()
  const { pathname, search, state } = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const backTo = typeof state?.from === 'string' ? state.from : '/libraries'
  const requestedPage = Number(searchParams.get('page'))
  const page = Number.isSafeInteger(requestedPage) && requestedPage > 0 ? requestedPage : 1
  const [result, setResult] = useState<PersonWorks>()
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [retry, setRetry] = useState(0)
  const detail = result?.person.id === id ? result : undefined
  const person = detail?.person
  const totalPages = detail ? Math.ceil(detail.total / detail.page_size) : 0

  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    setError('')
    peopleAPI.works(id, page, controller.signal)
      .then(data => { if (!controller.signal.aborted) setResult(data) })
      .catch((err: { response?: { status?: number } }) => {
        if (controller.signal.aborted) return
        setError(err?.response?.status === 404 ? '找不到该人物或可查看的作品' : '人物作品加载失败')
      })
      .finally(() => { if (!controller.signal.aborted) setLoading(false) })
    return () => controller.abort()
  }, [id, page, retry])

  const changePage = (next: number) => {
    const updated = new URLSearchParams(searchParams)
    if (next === 1) updated.delete('page')
    else updated.set('page', String(next))
    setSearchParams(updated, { state, replace: Boolean(state?.fromHeaderSearch) })
    document.getElementById('app-main-scroll')?.scrollTo({ top: 0 })
  }

  return (
    <div className="space-y-5">
      <PageBackButton to={state?.fromHeaderSearch ? undefined : backTo} label={state?.fromHeaderSearch ? '返回搜索' : '返回'} />
      <header className="flex items-center gap-4">
        {person && <PersonAvatar name={person.name} src={person.image_url} className="h-20 w-16 rounded-xl sm:h-24 sm:w-20" />}
        <div className="min-w-0">
          <h1 className="break-words font-display text-2xl font-bold text-ink-600 sm:text-3xl">{person?.name ?? '人物作品'}</h1>
          {detail && <p className="mt-1 text-sm text-(--app-muted)">{detail.total} 部库内作品</p>}
        </div>
      </header>
      {loading ? (
        <p role="status" className="flex items-center gap-2 py-8 text-sm text-(--app-muted)">
          <LoaderCircle size={16} className="animate-spin" aria-hidden="true" />正在加载作品…
        </p>
      ) : error ? (
        <div role="alert" className="space-y-3 py-8 text-sm text-(--app-muted)">
          <p>{error}</p>
          <button type="button" className="btn-outline min-h-10" onClick={() => setRetry(value => value + 1)}>重试</button>
        </div>
      ) : detail && (
        <>
          {detail.items.length > 0 ? (
            <div className={MEDIA_GRID_CLASS}>
              {detail.items.map(media => (
                <MediaCard key={media.id} media={media} linkTo={favouriteMediaLink(media)} linkState={{ from: pathname + search }} />
              ))}
            </div>
          ) : <p className="py-8 text-sm text-(--app-muted)">这一页暂无作品</p>}
          {(totalPages > 1 || page > 1) && (
            <nav aria-label="作品分页" className="flex flex-wrap items-center justify-center gap-3 py-4">
              <button type="button" className="btn-outline min-h-10 gap-1" disabled={page <= 1} onClick={() => changePage(Math.min(page - 1, Math.max(1, totalPages)))}>
                <ChevronLeft size={16} />上一页
              </button>
              <span className="text-sm tabular-nums text-(--app-muted)">{page} / {totalPages}</span>
              <button type="button" className="btn-outline min-h-10 gap-1" disabled={page >= totalPages} onClick={() => changePage(page + 1)}>
                下一页<ChevronRight size={16} />
              </button>
            </nav>
          )}
        </>
      )}
    </div>
  )
}
