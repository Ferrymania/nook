export interface LibraryPerson {
  id: string
  name: string
  image_url?: string
}

export interface Media {
  id: string
  library_id: string
  library_root_id?: string
  library_name?: string
  library_path?: string
  display_library_id?: string
  display_library_name?: string
  display_library_path?: string
  series_id?: string
  title: string
  cast?: (LibraryPerson & { role?: string })[]
  original_name?: string
  episode_title?: string
  path: string
  relative_path?: string
  size_bytes: number
  duration_sec: number
  width: number
  height: number
  video_codec?: string
  audio_codec?: string
  container?: string
  video_metadata?: {
    frame_rate?: number
    extended_video_type?: string
    extended_video_sub_type?: string
  }
  poster_url?: string
  backdrop_url?: string
  episode_still_url?: string
  overview?: string
  rating: number
  rating_source?: string
  official_rating?: string
  rating_country?: string
  content_rating_source?: string
  content_rating_checked_at?: string
  year: number
  release_date?: string
  season_num: number
  episode_num: number
  /** 集号的小数部分（S01E11.5 → 0.5）；没有小数时缺省。 */
  episode_fraction?: number
  scrape_status: string
  tmdb_id: number
  bangumi_id: number
  douban_id?: string
  thetvdb_id?: string
  languages?: string
  countries?: string
  genres?: string
  genre_names?: string[]
  strm_url?: string
  file_hash?: string
  file_id?: string
  is_duplicate?: boolean
  duplicate_of?: string
  versions?: Media[]
  created_at: string
  updated_at: string
}

export interface Playlist {
  item_count?: number
  contains_media?: boolean
  id: string
  user_id: string
  name: string
  is_public: boolean
  created_at: string
  updated_at: string
}
