import { api, LONG_REQUEST_TIMEOUT } from './client'
import type { Media } from '../types'
import { EMPTY_LIBRARY_FILTERS, toFilterQuery, type LibraryFilterParams } from '../utils/libraryFilters'

export interface MovieCollection {
  id: string
  name: string
  poster_url?: string
  movie_count: number
  automatic: boolean
}

export interface MovieCollectionDetail extends MovieCollection {
  items: Media[]
}

const endpoint = (libraryID: string) => `/libraries/${encodeURIComponent(libraryID)}/collections`

export function libraryCollectionPath(libraryID: string, collectionID: string) {
  return `/library/${encodeURIComponent(libraryID)}?${new URLSearchParams({ tab: 'collections', collection: collectionID })}`
}

export const movieCollectionsAPI = {
  list: (libraryID: string, options?: { filters?: LibraryFilterParams; mediaID?: string; signal?: AbortSignal }) =>
    api.get<MovieCollection[]>(endpoint(libraryID), {
      params: { ...toFilterQuery(options?.filters ?? EMPTY_LIBRARY_FILTERS), media_id: options?.mediaID },
      signal: options?.signal,
      timeout: LONG_REQUEST_TIMEOUT,
    }).then(response => response.data),
  get: (libraryID: string, collectionID: string, signal: AbortSignal) =>
    api.get<MovieCollectionDetail>(`${endpoint(libraryID)}/${encodeURIComponent(collectionID)}`, { signal, timeout: LONG_REQUEST_TIMEOUT })
      .then(response => response.data),
  create: (libraryID: string, name: string, mediaIDs: string[]) =>
    api.post(endpoint(libraryID), { name, media_ids: mediaIDs }),
  add: (libraryID: string, collectionID: string, mediaID: string) =>
    api.post(`${endpoint(libraryID)}/${encodeURIComponent(collectionID)}/items`, { media_ids: [mediaID] }),
}
