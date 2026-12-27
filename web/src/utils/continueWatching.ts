import type { HistoryItem, Media } from '../types'
import { artworkSources } from './artworkSources'
import { formatEpisodeLabel, formatEpisodeNumber } from './episodeNumber'
import { seasonLabel, specialSectionForMedia, THEATRICAL_SEASON } from './groupSeries'
import { prefersLibrarySeriesView } from './mediaNavigation'
import { movieVersionInfo } from './movieVersionInfo'

export type ResumeItem = HistoryItem & { media: Media }

function positive(value: number) {
  return Number.isFinite(value) && value > 0 ? value : 0
}

function duration(ms: number) {
  const minutes = Math.floor(ms / 60_000)
  if (!minutes) return '不足 1 分钟'
  const hours = Math.floor(minutes / 60)
  return [hours && `${hours} 小时`, minutes % 60 && `${minutes % 60} 分钟`].filter(Boolean).join(' ')
}

export function episodeInfo(media: Media) {
  const section = specialSectionForMedia(media)
  if (section === THEATRICAL_SEASON || (section == null && !prefersLibrarySeriesView(media))) return null

  const season = section ?? media.season_num
  const number = formatEpisodeNumber(media)
  const episode = formatEpisodeLabel(media)
  const label = Number.isInteger(season) && (season !== 0 || number) ? seasonLabel(season) : ''
  const title = media.episode_title?.trim()
  const name = title && title !== media.title?.trim() ? title : ''
  // 部分来源的集名已经带有集号。
  const prefix = name.match(/^(?:第\s*(\d+(?:\.\d+)?)\s*集|ep?\.?\s*(\d+(?:\.\d+)?)\b)/i)
  const prefixed = prefix && Number(prefix[1] || prefix[2]) === Number(number)
  return {
    badge: [label, episode].filter(Boolean).join(' · '),
    subtitle: prefixed ? name : [episode, name].filter(Boolean).join(' · '),
  }
}

export function continueWatchingCard(item: ResumeItem) {
  const { media } = item
  const total = positive(item.duration_ms) || positive(media.duration_sec * 1000)
  const position = positive(item.position_ms)
  const played = total ? Math.min(position, total) : position
  const episode = episodeInfo(media)
  const left = total - played
  const time = [
    played && `已播放 ${duration(played)}`,
    total && `共 ${duration(total)}`,
  ].filter(Boolean).join(' · ')

  return {
    badge: episode?.badge || movieVersionInfo(media).quality,
    subtitle: episode?.subtitle || time,
    time,
    episodic: Boolean(episode),
    remaining: played > 0 && left > 0 ? (left < 60_000 ? '剩余不足 1 分钟' : `剩余 ${duration(left)}`) : '',
    percent: total ? played / total * 100 : 0,
    artwork: artworkSources(media, 'episode'),
  }
}
