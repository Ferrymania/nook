// STRM 管理相关类型定义（与后端 internal/model/strm.go 对应）。
export type StrmProvider = 'cloud115' | 'openlist' | 'local'

export const STRM_PROVIDER_LABELS: Record<StrmProvider, string> = {
  cloud115: '115 网盘',
  openlist: 'OpenList',
  local: '本地目录',
}

export interface StrmAccount {
  id: string
  name: string
  /** 网盘 API 返回的用户名，仅用于展示。 */
  username?: string
  provider: StrmProvider
  enabled: boolean
  created_at: string
  updated_at: string
  last_test_at?: string | null
  last_test_result: string
  last_test_ok: boolean
  has_credential: boolean
  provider_label: string
  config_preview?: StrmAccountConfigPreview

}

export interface StrmAccountConfigPreview {
  url?: string
  server?: string
  username?: string
  has_password?: boolean
  has_token?: boolean
  has_api_key?: boolean
  cloud_download_staging_id?: string
  cloud_download_staging_path?: string
}

export interface Strm115AccountInfo {
  remaining_space?: string
  remaining_bytes?: number
  used_space?: string
  used_bytes?: number
  total_space?: string
  total_bytes?: number
  vip_expires_at?: number
}

export interface StrmAccountInput {
  name?: string
  provider: StrmProvider
  config?: Record<string, string>
  enabled?: boolean
}

// 新结果为 done / failed；空值用于新目录，ok / error 兼容旧数据。
export type StrmSyncStatus = '' | 'idle' | 'running' | 'done' | 'failed' | 'canceled' | 'ok' | 'error'

export interface StrmSyncPath {
  id: string
  name: string
  account_id: string
  provider: StrmProvider
  remote_path: string
  remote_display_path?: string
  local_path: string
  strm_base_url: string
  video_ext: string
  meta_ext: string
  exclude_name: string
  min_video_size_mb: number
  add_path: number
  download_meta: boolean
  upload_meta: boolean
  delete_dir: boolean
  delete_orphan_nfo: boolean
  keep_ext: boolean
  cron: string
  enable_cron: boolean
  sync_mode?: 'incremental' | 'full'
  enabled: boolean
  created_at: string
  last_sync_at?: string | null
  last_sync_status: StrmSyncStatus
  last_sync_message: string
  account_name: string
  account_enabled: boolean
}

export interface StrmSyncPathInput {
  name: string
  account_id?: string
  provider: StrmProvider
  remote_path: string
  remote_display_path?: string
  local_path: string
  strm_base_url?: string
  video_ext?: string
  meta_ext?: string
  exclude_name?: string
  min_video_size_mb?: number
  add_path?: number
  download_meta?: boolean
  upload_meta?: boolean
  delete_dir?: boolean
  delete_orphan_nfo?: boolean
  keep_ext?: boolean
  cron?: string
  enable_cron?: boolean
  sync_mode?: 'incremental' | 'full'
  enabled?: boolean
}

export interface StrmSyncRecord {
  id: string
  sync_path_id: string
  sync_type?: 'incremental' | 'full'
  status: 'pending' | 'running' | 'done' | 'failed' | 'canceled'
  total: number
  new_strm: number
  new_meta: number
  uploaded: number
  pruned: number
  skipped: number
  message: string
  started_at?: string | null
  finished_at?: string | null
  created_at: string
}

export interface StrmSyncRecordPage {
  items: StrmSyncRecord[]
  total: number
  page: number
  page_size: number
}

export type StrmTaskStatus = 'pending' | 'running' | 'done' | 'failed' | 'canceled'

export interface StrmTask {
  id: string
  kind: 'download' | 'upload'
  sync_path_id: string
  account_id: string
  provider: StrmProvider
  file_name: string
  local_path: string
  remote_path: string
  size: number
  status: StrmTaskStatus
  error: string
  retry_count: number
  created_at: string
  started_at?: string | null
  finished_at?: string | null
}

export interface StrmQueueCounts {
  pending: number
  running: number
  done: number
  failed: number
  canceled: number
}

export interface StrmQueueSnapshot {
  version: number
  counts: StrmQueueCounts
  tasks: StrmTask[]
  total: number // 当前过滤条件下任务总数
  page: number // 当前页码（从 1 开始）
  page_size: number // 单页大小
}

export interface Strm115RequestHour {
  start_at: number
  requests: number
  throttled: number
}

export interface Strm115RequestStats {
  requests_last_second: number
  requests_last_minute: number
  requests_last_hour: number
  average_response_ms: number | null
  hourly: Strm115RequestHour[]
}

export interface StrmSettingsMap {
  'strm.base_url': string
  'strm.video_ext': string
  'strm.meta_ext': string
  'strm.exclude_name': string
  'strm.min_video_size_mb': string
  'strm.add_path': string
  'strm.download_meta': string
  'strm.upload_meta': string
  'strm.delete_dir': string
  'strm.keep_ext': string
  'strm.download_threads': string
  'strm.upload_threads': string
  'strm.115_api_qps': string
  [key: string]: string
}

export type StrmTaskStatusFilter = 'all' | StrmTaskStatus
