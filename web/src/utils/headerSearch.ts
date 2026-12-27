import type { LibraryPerson, Media } from '../types/media'
import { isTheatricalFeature, seriesTitle } from './groupSeries'
import { favouriteMediaLink, prefersLibrarySeriesView } from './mediaNavigation'

export const searchCategories = { all: '全部', movie: '电影', series: '剧集', person: '人物' }
export type SearchCategory = keyof typeof searchCategories
export type SearchResult = {
  key: string
  title: string
  to: string
  exact: boolean
} & (
  | { kind: 'person'; item: LibraryPerson }
  | { kind: 'movie' | 'series'; item: Media }
)

const normalized = (value: string) => value.trim().normalize('NFKC').toLowerCase()

export function mergeSearchPage(previous: SearchResult[], query: string, items: Media[], people: LibraryPerson[]) {
  const term = normalized(query)
  const rows = new Map(previous.map(row => [row.key, row]))
  for (const item of items) {
    const series = prefersLibrarySeriesView(item) && !isTheatricalFeature(item)
    const title = series ? seriesTitle(item) : item.title
    const key = 'media:' + item.id
    rows.set(key, {
      key, kind: series ? 'series' : 'movie', title, item, to: favouriteMediaLink(item),
      exact: normalized(title) === term || normalized(item.original_name ?? '') === term,
    })
  }
  for (const item of people) {
    const key = 'person:' + item.id
    rows.set(key, {
      key, kind: 'person', title: item.name, item, to: '/people/' + encodeURIComponent(item.id),
      exact: normalized(item.name) === term,
    })
  }
  // 同名时优先影片，其余保留服务端的相关度和分页顺序。
  const rank = (row: SearchResult) => !row.exact ? 2 : row.kind === 'person' ? 1 : 0
  return [...rows.values()].sort((a, b) => rank(a) - rank(b))
}

export function searchHasMore(category: SearchCategory, offset: number, media: number, people: number) {
  return (category !== 'person' && offset < media) || ((category === 'all' || category === 'person') && offset < people)
}

export function recentSearches(values: unknown): string[] {
  const seen = new Set<string>()
  const terms: string[] = []
  if (!Array.isArray(values)) return terms
  for (const value of values) {
    if (typeof value !== 'string' || !value.trim()) continue
    const key = normalized(value)
    if (seen.has(key)) continue
    seen.add(key)
    terms.push(value.trim())
    if (terms.length === 6) break
  }
  return terms
}
