import { api, BATCH_REQUEST_TIMEOUT, LONG_REQUEST_TIMEOUT } from './client'
import type { Library, LibraryRoot, Media, PlaybackInfo, ScanResult } from '../types'
import type { SeriesCard } from '../utils/groupSeries'
import type { LibraryPerson } from './people'

export interface SeriesEpisodesPage {
  items: Media[]
  total: number
  card?: SeriesCard
  cast?: Media['cast']
}

export interface LibraryScanTask {
  id: string
  library_id: string
  kind: string
  status: 'running' | 'completed' | 'failed'
  message?: string
  error?: string
  metrics?: Record<string, number>
  started_at: string
  updated_at: string
}

export interface LibraryScrapeSettings {
  auto_on_scan: boolean
  prefer_nfo?: boolean
  auto_fill_missing?: boolean
  episode_images?: boolean
  providers: string[]
  language: string
  delay_min_ms: number
  delay_max_ms: number
  probe_on_playback: boolean
  segment_prewarm_enabled: boolean
}
export interface LibraryScrapeSettingsView {
  episode_images: boolean
  settings: LibraryScrapeSettings
  auto_probe: boolean
  providers: Array<{ id: string; name: string; available: boolean; status: string }>
}
export interface LibraryCreateOptions {
  create_only?: boolean
  scrape_settings?: LibraryScrapeSettings
  auto_probe?: boolean
  played_threshold_pct?: number
  min_resume_pct?: number
  min_resume_duration_seconds?: number
}
import {
  EMPTY_LIBRARY_FILTERS,
  toFilterQuery,
  type LibraryFilterParams,
} from '../utils/libraryFilters'

/** 媒体库筛选面板的可选项。 */
export interface LibraryFacets {
  genres: Array<{ name: string; count: number; aliases?: string[] }>
  year_min: number
  year_max: number
}

export interface MediaPage {
  items: Media[]
  total: number
  page: number
  page_size: number
}

export type RemoteDeleteItem = {
  id: string
  title: string
  account?: string
  remote_path?: string
  fingerprint?: string
  status: 'ready' | 'skipped' | 'pending' | 'deleted' | 'failed' | 'local_failed'
  message?: string
}

export interface MediaSearchPage {
  items: Media[]
  total?: number
  page?: number
  page_size?: number
  people?: LibraryPerson[]
  people_total?: number
}

export interface SeriesPage {
  items: SeriesCard[]
  total: number
  page: number
  page_size: number
}

export interface LibraryRootInput {
  name?: string
  path: string
  enabled?: boolean
  sort_order?: number
  change_mode?: 'migrate' | 'replace'
  preview_token?: string
}

export interface LibraryPathPreview {
  old_path: string
  new_path: string
  change_mode: 'migrate' | 'replace'
  total: number
  matched: number
  missing: number
  conflicts: number
  issues: Array<{ path: string; reason: string }>
  can_apply: boolean
  preview_token: string
}

export interface ManualScrapeCandidate {
  source: string
  media_type?: string
  title: string
  original_name?: string
  overview?: string
  poster_url?: string
  backdrop_url?: string
  year?: number
  release_date?: string
  rating?: number
  tmdb_id?: number
  bangumi_id?: number
  douban_id?: string
  thetvdb_id?: string
  languages?: string[]
  countries?: string[]
  genres?: string[]
}

export interface ScrapeOptions {
  episode_artwork?: boolean
  episode_images?: boolean
  mode?: 'missing' | 'full'
  refresh_matched?: boolean
  include_matched?: boolean
}

export type ManualScrapeApplyOptions = ScrapeOptions

export interface MediaMetadataUpdate {
  official_rating?: string
  rating_country?: string
  title?: string
  original_name?: string
  overview?: string
  poster_url?: string
  backdrop_url?: string
  year?: number
  release_date?: string
  rating?: number
  season_num?: number
  episode_num?: number
  /** 集号的小数部分（11.5 的 0.5）；与 episode_num 一起构成显示集号。 */
  episode_fraction?: number
  tmdb_id?: number
  bangumi_id?: number
  douban_id?: string
  thetvdb_id?: string
  languages?: string
  countries?: string
  genres?: string
}

export interface LibraryWithPreview extends Library {
  total?: number
  cards?: SeriesCard[]
}

export const libraryAPI = {
  list: (options?: { includeHidden?: boolean; withPreview?: boolean; previewLimit?: number; ids?: string[] }) =>
    api
      .get<LibraryWithPreview[]>('/libraries', {
        params: {
          ...(options?.includeHidden ? { include_hidden: 1 } : {}),
          ...(options?.withPreview ? { with_preview: 1 } : {}),
          ...(options?.previewLimit ? { preview_limit: options.previewLimit } : {}),
          ...(options?.ids && options.ids.length > 0 ? { ids: options.ids.join(',') } : {}),
        },
      })
      .then((r) => r.data),

  listPreviews: (ids: string[], previewLimit = 10) => {
    if (ids.length === 0) return Promise.resolve<LibraryWithPreview[]>([])
    return api
      .get<LibraryWithPreview[]>('/libraries', {
        params: {
          with_preview: 1,
          include_total: 0,
          preview_limit: previewLimit,
          ids: ids.join(','),
        },
      })
      .then((r) => r.data)
  },

  get: (id: string, options?: { includeHidden?: boolean }) =>
    api
      .get<Library>(`/libraries/${id}`, {
        params: options?.includeHidden ? { include_hidden: 1 } : undefined,
      })
      .then((r) => r.data),

  create: (name: string, path: string, type: string) =>
    api.post<Library>('/libraries', { name, path, type }).then((r) => r.data),

  createWithRoots: (name: string, type: string, roots: LibraryRootInput[], coverURL = '', options: LibraryCreateOptions = {}) =>
    api.post<Library>('/libraries', { name, type, roots, cover_url: coverURL, ...options }).then((r) => r.data),

  createPerSubfolder: (parentPath: string, type: string, coverURL = '', options: LibraryCreateOptions = {}) =>
    api.post<{ libraries: Library[] }>('/libraries', { path: parentPath, type, cover_url: coverURL, create_per_subfolder: true, ...options }).then((r) => r.data),

  update: (
    id: string,
    payload: {
      cover_url?: string
      sort_order?: number | null
      carousel_enabled?: boolean | null
      auto_probe?: boolean
      played_threshold_pct?: number
      min_resume_pct?: number
      min_resume_duration_seconds?: number
    },
  ) => api.patch<Library>(`/libraries/${id}`, payload).then((r) => r.data),

  scrapeSettings: (id: string) => api.get<LibraryScrapeSettingsView>(`/libraries/${id}/scrape-settings`).then(r => r.data),
  scrapeDefaults: () => api.get<LibraryScrapeSettingsView>('/libraries/scrape-defaults').then(r => r.data),
  saveScrapeSettings: (id: string, payload: Pick<LibraryScrapeSettingsView, 'settings' | 'auto_probe'> & { episode_images?: boolean }) =>
    api.put<LibraryScrapeSettingsView>(`/libraries/${id}/scrape-settings`, payload).then(r => r.data),

  reorder: (ids: string[]) => api.put('/libraries/reorder', { ids }).then((r) => r.data),

  remove: (id: string) => api.delete(`/libraries/${id}`).then((r) => r.data),

  listRoots: (id: string) => api.get<LibraryRoot[]>(`/libraries/${id}/roots`).then((r) => r.data),

  addRoot: (id: string, root: LibraryRootInput) =>
    api.post<LibraryRoot>(`/libraries/${id}/roots`, root).then((r) => r.data),

  updateRoot: (id: string, rootID: string, root: Partial<LibraryRootInput>) =>
    api.patch<LibraryRoot>(`/libraries/${id}/roots/${rootID}`, root, { timeout: BATCH_REQUEST_TIMEOUT }).then((r) => r.data),

  previewRootPath: (id: string, rootID: string, root: LibraryRootInput) =>
    api.post<LibraryPathPreview>(`/libraries/${id}/roots/${rootID}/preview-path`, root, { timeout: BATCH_REQUEST_TIMEOUT }).then(r => r.data),

  removeRoot: (id: string, rootID: string) => api.delete(`/libraries/${id}/roots/${rootID}`).then((r) => r.data),

  scan: (id: string) =>
    api.post<ScanResult>(`/libraries/${id}/scan`, null, { timeout: BATCH_REQUEST_TIMEOUT }).then((r) => r.data),

  scanStatus: (id: string, signal?: AbortSignal) =>
    api.get<{ task: LibraryScanTask | null }>(`/libraries/${id}/scan-status`, { signal }).then(r => r.data),

  scanRoot: (id: string, rootID: string) =>
    api.post<ScanResult>(`/libraries/${id}/roots/${rootID}/scan`, null, { timeout: BATCH_REQUEST_TIMEOUT }).then((r) => r.data),

  scrape: (id: string, options?: ScrapeOptions) =>
    api.post<{ enqueued: number }>(`/libraries/${id}/scrape`, options ?? null, { timeout: BATCH_REQUEST_TIMEOUT }).then((r) => r.data),

  scrapeStatus: (id: string, signal?: AbortSignal) =>
    api.get<{ pending: number; running: number }>(`/libraries/${id}/scrape-status`, { signal }).then(r => r.data),

  listMedia: (
    id: string,
    page = 1,
    pageSize = 50,
    options?: {
      groupVersions?: boolean
      sort?: string
      order?: 'asc' | 'desc'
      filters?: LibraryFilterParams
    },
  ) =>
    api
      .get<MediaPage>(`/libraries/${id}/media`, {
        params: {
          page,
          page_size: pageSize,
          group_versions: options?.groupVersions === false ? 0 : undefined,
          sort: options?.sort,
          order: options?.order,
          ...toFilterQuery(options?.filters ?? EMPTY_LIBRARY_FILTERS),
        },
        timeout: LONG_REQUEST_TIMEOUT,
      })
      .then((r) => r.data),

  /** 媒体库筛选面板的可选项：类型清单与年份区间。 */
  facets: (id: string) =>
    api
      .get<LibraryFacets>(`/libraries/${id}/facets`, { timeout: LONG_REQUEST_TIMEOUT })
      .then((r) => r.data),

  /** 「随便看看」：按同一套筛选条件随机取一条，无命中时抛 404。 */
  random: (id: string, filters?: LibraryFilterParams) =>
    api
      .get<Media>(`/libraries/${id}/random`, {
        params: toFilterQuery(filters ?? EMPTY_LIBRARY_FILTERS),
        timeout: LONG_REQUEST_TIMEOUT,
      })
      .then((r) => r.data),

  listSeries: (
    id: string,
    page = 1,
    pageSize = 500,
    options?: {
      sort?: string
      order?: 'asc' | 'desc'
      filters?: LibraryFilterParams
    },
  ) =>
    api
      .get<SeriesPage>(`/libraries/${id}/series`, {
        params: {
          page,
          page_size: pageSize,
          sort: options?.sort,
          order: options?.order,
          ...toFilterQuery(options?.filters ?? EMPTY_LIBRARY_FILTERS),
        },
        timeout: LONG_REQUEST_TIMEOUT,
      })
      .then((r) => r.data),

  listSeriesEpisodes: (id: string, key: string, mediaID?: string, options?: { includeCast?: boolean }) =>
    api
      .get<SeriesEpisodesPage>(`/libraries/${id}/series/episodes`, {
        params: { key, media_id: mediaID || undefined, include_cast: options?.includeCast ? 1 : undefined },
        timeout: LONG_REQUEST_TIMEOUT,
      })
      .then((r) => r.data),
}

export const mediaAPI = {
  recent: (limit = 24) =>
    api.get<SeriesCard[]>('/media/recent', { params: { limit } }).then((r) => r.data),

  search: (q: string, limit = 50, options?: { groupSeries?: boolean }) =>
    api
      .get<MediaSearchPage>('/media', {
        params: {
          q,
          limit,
          ...(options?.groupSeries ? { group_series: 1 } : {}),
        },
      })
      .then((r) => r.data),

  searchPage: (q: string, page = 1, pageSize = 50, options?: { groupVersions?: boolean; groupSeries?: boolean; includePeople?: boolean; signal?: AbortSignal }) =>
    api
      .get<MediaSearchPage>('/media', {
        params: {
          q,
          page,
          page_size: pageSize,
          group_versions: options?.groupVersions === false ? 0 : undefined,
          ...(options?.groupSeries ? { group_series: 1 } : {}),
          ...(options?.includePeople ? { include_people: 1 } : {}),
        },
        signal: options?.signal,
        timeout: LONG_REQUEST_TIMEOUT,
      })
      .then((r) => r.data),

  get: (id: string, playerId?: string) =>
    api.get<Media>(`/media/${id}`, { params: playerId ? { player_id: playerId } : { include_cast: 1 } }).then((r) => r.data),

  playbackInfo: (id: string, quality?: number) =>
    api
      .get<PlaybackInfo>(`/media/${id}/playback`, {
        params: quality && quality > 0 ? { quality } : undefined,
      })
      .then((r) => r.data),

  startCloudTranscode: (id: string, definition: number) =>
    api
      .post<PlaybackInfo>(`/media/${id}/transcode`, { definition })
      .then((r) => r.data),

  getEpisodes: (id: string) =>
    api.get<{ items: Media[]; total: number }>(`/media/${id}/episodes`).then((r) => r.data),

  updateMetadata: (id: string, payload: MediaMetadataUpdate) =>
    api.patch<Media>(`/media/${id}/metadata`, payload, { timeout: LONG_REQUEST_TIMEOUT }).then((r) => r.data),

  manualScrapeSearch: (id: string, params: { query: string; provider?: string; media_type?: string }) =>
    api
      .get<{ items: ManualScrapeCandidate[] }>(`/media/${id}/scrape/search`, { params })
      .then((r) => r.data.items),

  applyManualScrape: (id: string, match: ManualScrapeCandidate, options?: ManualScrapeApplyOptions) =>
    api
      .post<Media>(
        `/media/${id}/scrape/apply`,
        episodeImageOption(options) === undefined ? match : { ...match, episode_images: episodeImageOption(options) },
        { timeout: LONG_REQUEST_TIMEOUT },
      )
      .then((r) => r.data),

  applyManualScrapeBatch: (mediaIDs: string[], match: ManualScrapeCandidate, options?: ManualScrapeApplyOptions) =>
    api
      .post<{ enqueued: number; batch_id: string }>(
        '/media/scrape/apply',
        {
          media_ids: mediaIDs,
          match: {
            source: match.source,
            media_type: match.media_type,
            tmdb_id: match.tmdb_id,
            bangumi_id: match.bangumi_id,
            thetvdb_id: match.thetvdb_id,
          },
          episode_images: episodeImageOption(options),
        },
      )
      .then((r) => r.data),

  delete: (id: string, options?: { deleteFiles?: boolean }) =>
    api
      .delete(`/media/${id}`, {
        params: options?.deleteFiles ? { delete_files: true } : undefined,
      })
      .then((r) => r.data),

  previewRemoteDelete: (mediaIDs: string[]) =>
    api.post<{ items: RemoteDeleteItem[] }>(
      '/media/remote-delete/preview', { media_ids: mediaIDs }, { timeout: BATCH_REQUEST_TIMEOUT },
    ).then((r) => r.data.items),

  deleteRemote: (approved: Record<string, string>) =>
    api.post<{ items: RemoteDeleteItem[] }>(
      '/media/remote-delete', { media_ids: Object.keys(approved), approved }, { timeout: BATCH_REQUEST_TIMEOUT },
    ).then((r) => r.data.items),

  exportNFO: (id: string) =>
    api.post<{ path: string }>(`/media/${id}/nfo`).then((r) => r.data),

  exportLibraryNFO: (id: string) =>
    api.post<{ written: number }>(`/libraries/${id}/nfo`).then((r) => r.data),
}

function episodeImageOption(options?: ScrapeOptions): boolean | undefined {
  return options?.episode_images ?? options?.episode_artwork
}
