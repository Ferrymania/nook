import { useEffect, useId, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'

import { MediaRating } from '../components/MediaRating'
import type { Media } from '../types'
import { mediaDurationLabel } from '../utils/mediaTechnicalSummary'
import { CastList } from './MediaDetailMetadata'
import './movieDetail.css'

function displayNames(values: string | undefined, type: 'region' | 'language') {
  if (!values) return ''
  const names = typeof Intl.DisplayNames === 'function' ? new Intl.DisplayNames('zh-CN', { type }) : null
  return values.split(',').map(part => part.trim()).filter(Boolean).map(code => {
    if (!/^[a-z]{2}$/i.test(code)) return code
    return names?.of(type === 'region' ? code.toUpperCase() : code.toLowerCase()) || code
  }).join('、')
}

export function MovieDetailMetadata({ media }: { media: Media }) {
  const [showCast, setShowCast] = useState(false)
  const castID = useId()
  const { pathname, search } = useLocation()
  const actors = media.cast ?? []
  const languages = displayNames(media.languages, 'language')
  const genres = media.genre_names?.length ? media.genre_names : media.genres?.split(',')
  const original = media.original_name?.trim()
  const overview = media.overview?.trim()
  const summary = [
    displayNames(media.countries, 'region'),
    genres?.map(genre => genre.trim()).filter(Boolean).join(' / '),
    mediaDurationLabel(media.duration_sec),
    media.official_rating && [media.rating_country, media.official_rating].filter(Boolean).join(' '),
  ].filter(Boolean)

  return <>
    <div className="nook-movie-heading min-w-0 wrap-anywhere">
      <h1 className="font-bold leading-tight tracking-tight">{media.title}</h1>
      {original && original !== media.title && <p className="nook-original-title">{original}</p>}
      <div className="nook-movie-meta mt-3 flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-(--app-subtle)">
        <MediaRating media={media} />
        {summary.map((text, index) => <span key={index}>{text}</span>)}
      </div>
      {(actors.length > 0 || languages) && (
        <div className="nook-movie-facts mt-2 flex flex-wrap gap-x-5 gap-y-1 text-sm">
          {actors.length > 0 && <div>
            <span className="mr-2 text-(--app-muted)">主演</span>
            {actors.slice(0, 3).map((actor, index) => (
              <span key={actor.id}>
                {index > 0 && '、'}
                <Link className="font-medium hover:underline" to={`/people/${encodeURIComponent(actor.id)}`}
                  title={actor.role ? `${actor.name} 饰 ${actor.role}` : actor.name} state={{ from: pathname + search }}>
                  {actor.name}
                </Link>
              </span>
            ))}
            <button type="button" aria-expanded={showCast} aria-controls={castID} onClick={() => setShowCast(!showCast)}
              className="ml-2 min-h-6 text-xs text-(--app-brand-text) hover:underline">
              {showCast ? '收起演员表' : `演员表 (${actors.length})`}
            </button>
          </div>}
          {languages && <div><span className="mr-2 text-(--app-muted)">语言</span>{languages}</div>}
        </div>
      )}
    </div>
    {(showCast || overview) && (
      <div className="nook-movie-story @container min-w-0 space-y-3">
        {showCast && <CastList actors={actors} listID={castID} expanded />}
        {overview && <MovieOverview text={overview} />}
      </div>
    )}
  </>
}

function MovieOverview({ text }: { text: string }) {
  const ref = useRef<HTMLParagraphElement>(null)
  const id = useId()
  const [expanded, setExpanded] = useState(false)
  const [overflow, setOverflow] = useState(false)

  useEffect(() => {
    const paragraph = ref.current
    if (!paragraph || expanded) return
    const measure = () => setOverflow(paragraph.scrollHeight > paragraph.clientHeight + 1)
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(paragraph)
    return () => observer.disconnect()
  }, [expanded, text])

  return (
    <section className="text-(--app-subtle)" aria-label="剧情简介">
      <p id={id} ref={ref} className={`wrap-anywhere whitespace-pre-line ${expanded ? '' : 'line-clamp-3'}`}>{text}</p>
      {(expanded || overflow) && (
        <button type="button" aria-controls={id} aria-expanded={expanded} onClick={() => setExpanded(!expanded)}
          className="min-h-8 text-sm font-medium text-(--app-brand-text) hover:underline">
          {expanded ? '收起' : '展开全文'}
        </button>
      )}
    </section>
  )
}
