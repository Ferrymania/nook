import type { Media } from '../types'
import { getSeriesKey, isEpisodeLike, pathLooksEpisodic } from './groupSeries'

/** 首页封面和菜单续播共用同一个播放器返回目标。 */
export function continueWatchingLink(id: string) {
  return { to: `/play/${encodeURIComponent(id)}`, state: { from: '/' } }
}

/** Whether opening the library series detail view is a better target than /media/:id. */
export function prefersLibrarySeriesView(media: Media): boolean {
  if (isEpisodeLike(media)) return true
  if (pathLooksEpisodic(media)) return true
  if (media.series_id) return true
  return false
}

/** Series key used by /library/:id?series=.... */
export function resolveLibrarySeriesKey(media: Media): string {
  return getSeriesKey(media)
}

/** Best library URL for a media item, or null when /media/:id is preferred. */
export function mediaLibraryTarget(media: Media): string | null {
  const libraryID = media.display_library_id || media.library_id
  if (!libraryID || !prefersLibrarySeriesView(media)) return null

  const seriesKey = resolveLibrarySeriesKey(media)
  const base = `/library/${encodeURIComponent(libraryID)}`
  const params = new URLSearchParams({ media_id: media.id })
  if (seriesKey) params.set('series', seriesKey)
  return `${base}?${params}`
}

/** Link target for favourites / cards that should open the library series view when possible. */
export function favouriteMediaLink(media: Media): string {
  return mediaLibraryTarget(media) ?? `/media/${media.id}`
}
