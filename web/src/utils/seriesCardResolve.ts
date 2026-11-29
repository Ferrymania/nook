import { libraryAPI, type SeriesEpisodesPage } from '../api/library'
import { groupSeries, type SeriesCard } from './groupSeries'

// Resolve a series independently of the current results page.
export async function resolveSeriesCardByKey(libraryID: string, key: string, mediaID = ''): Promise<SeriesCard | null> {
  if (!libraryID || (!key && !mediaID)) return null


  const page = await fetchSeriesPage(libraryID, key, mediaID)
  if (page?.card) return page.card
  const episodes = page?.items ?? []
  if (episodes.length === 0) return null
  // 与列表页同一套折叠规则，选出海报/元数据最好的那一集做代表卡片。
  const [grouped] = groupSeries(episodes)
  const rep = grouped?.rep ?? episodes[0]
  return {
    key,
    rep,
    linkMedia: grouped?.linkMedia ?? rep,
    count: episodes.length,
    is_series: true,
  }
}

async function fetchSeriesPage(libraryID: string, key: string, mediaID: string): Promise<SeriesEpisodesPage | null> {
  try {
    return await libraryAPI.listSeriesEpisodes(libraryID, key, mediaID)
  } catch {
    return null
  }
}
