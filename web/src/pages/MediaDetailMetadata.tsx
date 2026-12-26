import { useId, useState } from 'react'
import { ChevronDown } from 'lucide-react'
import { Link, useLocation } from 'react-router-dom'
import { MediaRating } from '../components/MediaRating'
import { PersonAvatar } from '../components/PersonAvatar'

import type { Media } from '../types'
import { mediaTechnicalSummary } from '../utils/mediaTechnicalSummary'

type MediaDetailMetadataProps = {
  media: Media
}

export function MediaDetailMetadata({ media }: MediaDetailMetadataProps) {
  const heading = media.episode_title?.trim() || media.title
  const showTitleContext = Boolean(media.episode_title?.trim() && media.title && media.title !== heading)
  const technicalSummary = mediaTechnicalSummary(media)

  return (
    <>
      <div className="nook-detail-heading space-y-3">
        <h1 className="font-display text-3xl sm:text-4xl font-extrabold tracking-tight text-gray-900 leading-tight">
          {heading}
        </h1>
        {showTitleContext && (
          <p className="text-sm font-semibold text-gray-500">
            {media.title}
          </p>
        )}
        <MediaRating media={media} />
        {technicalSummary.length > 0 && (
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm font-medium text-(--app-subtle) tabular-nums" aria-label="媒体信息">
            {technicalSummary.map((value, index) => <span key={index} className="whitespace-nowrap">{value}</span>)}
          </div>
        )}
      </div>

      {media.overview && (
        <div className="nook-detail-overview rounded-xl bg-(--app-panel-soft) p-5 space-y-2">
          <h2 className="text-[13px] font-medium text-(--app-subtle)">剧情简介</h2>
          <p className="text-sm text-(--app-subtle) leading-relaxed">
            {media.overview}
          </p>
        </div>
      )}

      <MediaDetailTaxonomy media={media} />
    </>
  )
}

export function MediaDetailTaxonomy({ media, genreNames }: MediaDetailMetadataProps & { genreNames?: string[] }) {
  const genres = genreNames ?? media.genre_names ?? parseCSV(media.genres)
  const languages = parseCSV(media.languages)
  const countries = parseCSV(media.countries)
  if (!genres.length && !languages.length && !countries.length && !media.official_rating && !media.cast?.length) return null

  return (
    <div className="nook-detail-taxonomy space-y-3">
      <MetadataRow label="类型流派" values={genres} tone="brand" />
      <MetadataRow label="语言" values={languages} />
      <MetadataRow label="国家/地区" values={countries} />
      {media.official_rating && <MetadataRow label="内容分级" values={[media.rating_country ? `${media.rating_country} · ${media.official_rating}` : media.official_rating]} />}
      {!!media.cast?.length && <MediaCast key={media.id} actors={media.cast} />}
    </div>
  )
}

function MediaCast({ actors }: { actors: NonNullable<Media['cast']> }) {
  const [expanded, setExpanded] = useState(false)
  const listID = useId()
  return (
    <section className="nook-cast grid items-start gap-2" aria-label="演员表">
      <div className="nook-cast-heading flex flex-wrap items-center gap-x-1.5 text-xs">
        <h2 className="font-semibold text-gray-500">演员表</h2>
        <span className="rounded-full bg-(--app-panel-soft) px-1.5 text-(--app-muted)">{actors.length}</span>
        <button type="button" aria-controls={listID} aria-expanded={expanded} onClick={() => setExpanded(!expanded)}
          className="inline-flex items-center gap-0.5 text-(--app-brand-text) hover:underline">
          {expanded ? '收起' : '查看全部'}<ChevronDown size={14} className={expanded ? 'rotate-180' : ''} aria-hidden="true" />
        </button>
      </div>
      <CastList actors={actors} listID={listID} expanded={expanded} />
    </section>
  )
}

export function CastList({ actors, listID, expanded }: {
  actors: NonNullable<Media['cast']>
  listID: string
  expanded: boolean
}) {
  const { pathname, search } = useLocation()
  return (
    <ul id={listID} className={`nook-cast-list grid min-w-0 gap-x-2 gap-y-4${expanded ? '' : ' is-collapsed'}`}>
      {actors.map(actor => (
        <li key={actor.id} className="min-w-0">
          <Link to={`/people/${encodeURIComponent(actor.id)}`} state={{ from: pathname + search }}
            title={actor.role ? `${actor.name} 饰 ${actor.role}` : actor.name}
            className="block rounded-xl py-1 text-center text-[13px] text-(--app-text) hover:bg-(--app-hover)">
            <PersonAvatar compact name={actor.name} src={actor.image_url} className="mx-auto mb-1.5 size-14 rounded-full sm:size-15" />
            <span className="block truncate font-medium">{actor.name}</span>
            {actor.role && <span className="block truncate text-xs text-(--app-muted)">饰 {actor.role}</span>}
          </Link>
        </li>
      ))}
    </ul>
  )
}

/**
 * One "label - values" row of the taxonomy block.
 *
 * All rows share the same label gutter, so every value column starts on the
 * same vertical line. Pills keep one geometry and differ by tone only.
 */
function MetadataRow({
  label,
  values,
  tone = 'neutral',
}: {
  label: string
  values: string[]
  tone?: 'neutral' | 'brand'
}) {
  if (values.length === 0) return null
  const tagClass = [
    'inline-flex items-center rounded-lg border px-2.5 py-1 text-xs font-medium',
    tone === 'brand'
      ? 'border-brand-100/50 bg-brand-50 text-brand-700'
      : 'border-gray-200/60 bg-gray-100 text-gray-600',
  ].join(' ')

  return (
    <div className="grid grid-cols-[4.5rem_1fr] items-start gap-2 sm:grid-cols-[5.5rem_1fr]">
      <span className="pt-1 text-xs font-semibold text-gray-500">{label}</span>
      <div className="flex flex-wrap gap-1.5">
        {values.map((value) => (
          <span key={value} className={tagClass}>
            {value}
          </span>
        ))}
      </div>
    </div>
  )
}

function parseCSV(s?: string): string[] {
  if (!s) return []
  return s.split(',').map((x) => x.trim()).filter(Boolean)
}
