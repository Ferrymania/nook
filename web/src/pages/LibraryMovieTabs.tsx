import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router-dom'
import { ArrowLeft, Plus } from 'lucide-react'

import { ARTWORK, imageURL } from '../api/client'
import { movieCollectionsAPI, type MovieCollection, type MovieCollectionDetail } from '../api/movieCollections'
import { ArtworkImage } from '../components/ArtworkImage'
import { MediaCard } from '../components/MediaCard'
import { MEDIA_GRID_CLASS } from '../components/VirtualMediaGrid'
import type { Media } from '../types'
import type { LibraryFilterParams } from '../utils/libraryFilters'
import { MovieCollectionDialog } from './MovieCollectionDialog'

const sections = ['movies', 'collections'] as const
type Section = (typeof sections)[number]

export function LibraryMovieTabs({ libraryID, filters, isAdmin, children, cardActions }: {
  libraryID: string
  filters: LibraryFilterParams
  isAdmin: boolean
  children: ReactNode
  cardActions: (media: Media) => ReactNode
}) {
  const [params, setParams] = useSearchParams()
  const active = params.get('tab') === 'collections' ? 'collections' : 'movies'
  const collectionID = params.get('collection')
  const prefix = useId()
  const buttons = useRef<Array<HTMLButtonElement | null>>([])
  const [collections, setCollections] = useState<MovieCollection[]>()
  const [error, setError] = useState(false)
  const [request, setRequest] = useState(0)
  const [creating, setCreating] = useState(false)
  const baseParams = new URLSearchParams(params)
  baseParams.delete('collection')

  useEffect(() => {
    const controller = new AbortController()
    setCollections(undefined)
    setError(false)
    movieCollectionsAPI.list(libraryID, { filters, signal: controller.signal })
      .then(setCollections)
      .catch(() => { if (!controller.signal.aborted) setError(true) })
    return () => controller.abort()
  }, [libraryID, filters, request])

  const activate = (section: Section) => {
    if (active === section && !collectionID) return
    const next = new URLSearchParams(baseParams)
    if (section === 'movies') next.delete('tab')
    else next.set('tab', 'collections')
    setParams(next)
  }

  const onTabKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
    event.preventDefault()
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? sections.length - 1 : 1 - index
    activate(sections[next])
    buttons.current[next]?.focus()
  }

  const collectionSearch = (id: string) => {
    const next = new URLSearchParams(baseParams)
    next.set('collection', id)
    return `?${next}`
  }

  return (
    <>
      <div role="tablist" aria-label="媒体库内容" className="flex gap-5 border-b border-(--app-border)">
        {sections.map((section, index) => (
          <button
            key={section}
            type="button"
            id={`${prefix}-tab-${section}`}
            role="tab"
            aria-selected={active === section}
            aria-controls={`${prefix}-panel-${section}`}
            tabIndex={active === section ? 0 : -1}
            ref={node => { buttons.current[index] = node }}
            onClick={() => activate(section)}
            onKeyDown={event => onTabKeyDown(event, index)}
            className={`-mb-px inline-flex min-h-11 items-center gap-2 border-b-2 px-2 text-sm font-medium transition-colors ${active === section ? 'border-(--app-text) text-(--app-text)' : 'border-transparent text-(--app-muted) hover:text-(--app-text)'}`}
          >
            {section === 'movies' ? '电影' : '合集'}
            {section === 'collections' && collections && (
              <span className="rounded-full bg-(--app-panel) px-1.5 text-xs text-(--app-muted) tabular-nums">{collections.length}</span>
            )}
          </button>
        ))}
      </div>

      <div id={`${prefix}-panel-movies`} role="tabpanel" aria-labelledby={`${prefix}-tab-movies`} hidden={active !== 'movies'}>
        {active === 'movies' && children}
      </div>
      <div id={`${prefix}-panel-collections`} role="tabpanel" aria-labelledby={`${prefix}-tab-collections`} hidden={active !== 'collections'}>
        {active === 'collections' && (
          collectionID ? (
            <CollectionDetail key={collectionID} libraryID={libraryID} id={collectionID} backSearch={`?${baseParams}`} cardActions={cardActions} />
          ) : (
            <div className="space-y-4">
              {isAdmin && (
                <div className="flex justify-end">
                  <button type="button" className="btn-outline min-h-10 gap-2" aria-haspopup="dialog" onClick={() => setCreating(true)}><Plus size={16} />新建合集</button>
                </div>
              )}
              {error ? (
                <CollectionLoadError onRetry={() => setRequest(value => value + 1)} />
              ) : !collections ? (
                <p role="status" className="py-10 text-center text-sm text-(--app-muted)">正在加载合集…</p>
              ) : collections.length === 0 ? (
                <p className="py-10 text-center text-sm text-(--app-muted)">暂无符合条件的合集</p>
              ) : (
                <div className={MEDIA_GRID_CLASS}>
                  {collections.map(collection => (
                    <Link key={collection.id} to={{ search: collectionSearch(collection.id) }} className="nook-media-card block">
                      <CollectionPoster collection={collection} />
                      <div className="nook-media-card-info">
                        <p className="nook-media-card-title" title={collection.name}>{collection.name}</p>
                        <p className="nook-media-card-meta">{collection.movie_count} 部电影</p>
                      </div>
                    </Link>
                  ))}
                </div>
              )}
            </div>
          )
        )}
      </div>
      {creating && isAdmin && active === 'collections' && !collectionID && (
        <MovieCollectionDialog
          libraryID={libraryID}
          onClose={() => setCreating(false)}
          onSaved={() => setRequest(value => value + 1)}
        />
      )}
    </>
  )
}

function CollectionDetail({ libraryID, id, backSearch, cardActions }: {
  libraryID: string
  id: string
  backSearch: string
  cardActions: (media: Media) => ReactNode
}) {
  const [detail, setDetail] = useState<MovieCollectionDetail>()
  const [error, setError] = useState(false)
  const [request, setRequest] = useState(0)
  const { pathname, search } = useLocation()
  useEffect(() => {
    const controller = new AbortController()
    setError(false)
    setDetail(undefined)
    movieCollectionsAPI.get(libraryID, id, controller.signal).then(setDetail)
      .catch(() => { if (!controller.signal.aborted) setError(true) })
    return () => controller.abort()
  }, [libraryID, id, request])

  return (
    <section className="space-y-5">
      <Link to={{ search: backSearch }} className="btn-ghost inline-flex min-h-10 gap-2"><ArrowLeft size={16} />返回合集</Link>
      {error ? (
        <CollectionLoadError onRetry={() => setRequest(value => value + 1)} />
      ) : !detail ? (
        <p role="status" className="text-sm text-(--app-muted)">正在加载合集…</p>
      ) : (
        <>
          <div className="flex items-center gap-5">
            <div className="nook-media-card w-20 shrink-0 sm:w-28"><CollectionPoster collection={detail} /></div>
            <div className="min-w-0 space-y-1">
              <h2 className="break-words font-display text-xl font-semibold text-(--app-text) sm:text-2xl">{detail.name}</h2>
              <p className="text-sm text-(--app-muted)">{detail.movie_count} 部电影 · {detail.automatic ? '自动合集' : '手动合集'}</p>
            </div>
          </div>
          <div className={MEDIA_GRID_CLASS}>
            {detail.items.map(media => (
              <MediaCard key={media.id} media={media} renderActions={cardActions} linkState={{ from: pathname + search }} />
            ))}
          </div>
        </>
      )}
    </section>
  )
}

function CollectionPoster({ collection }: { collection: MovieCollection }) {
  return (
    <div className="nook-media-card-artwork">
      <ArtworkImage
        sources={collection.poster_url ? [imageURL(collection.poster_url, undefined, ARTWORK.posterCard)] : []}
        alt={collection.name} loading="lazy" decoding="async" referrerPolicy="no-referrer"
        className="nook-media-card-image object-cover" fallbackClassName="nook-artwork-fallback"
      />
    </div>
  )
}

function CollectionLoadError({ onRetry }: { onRetry: () => void }) {
  return (
    <div role="alert" className="flex flex-wrap items-center justify-center gap-2 py-8 text-sm text-(--app-muted)">
      合集加载失败 <button type="button" className="btn-outline min-h-9" onClick={onRetry}>重试</button>
    </div>
  )
}
