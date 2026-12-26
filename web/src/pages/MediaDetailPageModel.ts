import type { Media } from '../types'
import { isEpisodeLike, isTheatricalFeature, pathLooksEpisodic } from '../utils/groupSeries'
import { mediaVersionMatches } from '../utils/mediaVersion'

export function hasDetailEpisodes(media: Media | null, episodes: Media[]): boolean {
  if (!media || !episodes.length) return false
  // 未编号的剧集可能共用一个剧集 ID，仍要保留选集和整剧加入播放列表。
  if (media.series_id || isEpisodeLike(media) || (pathLooksEpisodic(media) && !isTheatricalFeature(media))) {
    return episodes.length > 1 || episodes[0].episode_num > 0 || episodes[0].id !== media.id
  }
  // 影片的多个版本有时以独立行返回，有时折叠到一个代表版本。
  const versions = new Set(media.versions?.map(version => version.id))
  versions.add(media.id)
  return episodes.some(ep => isEpisodeLike(ep) || (!versions.has(ep.id) && !mediaVersionMatches(ep, media.id)))
}

export function mediaLibraryBackTarget(media: Media): string {
  const libraryID = media.display_library_id || media.library_id
  if (libraryID) {
    return `/library/${encodeURIComponent(libraryID)}`
  }
  return '/libraries'
}

export function mediaDetailScrapeMediaType(media: Media): string | undefined {
  return media.season_num > 0 || media.episode_num > 0 ? 'tv' : undefined
}
