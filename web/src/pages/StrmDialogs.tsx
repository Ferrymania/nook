import { FormEvent, useEffect, useId, useRef, useState } from 'react'
import toast from 'react-hot-toast'
import {
  ChevronRight,
  Cloud,
  Folder,
  HardDrive,
  Info,
  Loader2,
  Save,
  X,
} from 'lucide-react'

import { strmAPI, type StrmRemoteEntry } from '../api/strm'
import type { SettingDef } from './SettingsRow'
import { SettingRow } from './SettingsRow'
import type { StrmAccount, StrmSyncPath, StrmSyncPathInput, StrmProvider } from '../types/strm'
import { STRM_PROVIDER_LABELS } from '../types/strm'
import { apiErrorMessage } from './StrmManagePage'
import { Strm115AuthPanel } from './strm-dialogs/Strm115AuthPanel'
import { OpenListAuthFields } from './strm-dialogs/OpenListAuthFields'
import { openListAuthConfig, openListAuthError } from '../utils/openListAuth'
import { LocalDirBrowserDialog } from '../components/LocalDirBrowserDialog'
import { appendRemoteTail, lastPathSegment, localOutputBase, remoteTailNameOf } from '../utils/strmPaths'

// ─── 弹框外壳 ────────────────────────────────────────────────────────────────

export function DialogShell({
  title,
  subtitle,
  children,
  onClose,
  wide,
}: {
  title: string
  subtitle?: string
  children: React.ReactNode
  onClose: () => void
  wide?: boolean
}) {
  return (
    <div
      className="fixed inset-0 z-100 flex items-center justify-center bg-black/35 p-4 backdrop-blur-xs"
      onClick={onClose}
    >
      <div
        role="dialog"
        aria-modal="true"
        className={
          'flex max-h-[calc(100dvh-2rem)] w-full flex-col overflow-hidden rounded-3xl border border-white/70 bg-white shadow-2xl ' +
          (wide ? 'max-w-3xl' : 'max-w-lg')
        }
        onClick={(event) => event.stopPropagation()}
      >
        <div className="flex items-center justify-between border-b border-gray-100 px-6 py-4">
          <div>
            <h3 className="font-display text-lg font-bold text-ink-600">{title}</h3>
            {subtitle && <p className="text-xs text-sand-500">{subtitle}</p>}
          </div>
          <button
            type="button"
            onClick={onClose}
            className="rounded-xl p-1.5 text-ink-50 transition hover:bg-gray-100 hover:text-ink-600"
            title="关闭"
          >
            <X size={20} />
          </button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto p-4 sm:p-6">{children}</div>
      </div>
    </div>
  )
}

function Field({ label, hint, children }: { label: string; hint?: string; children: React.ReactNode }) {
  return (
    <label className="block space-y-1">
      <span className="text-sm font-medium text-ink-100">{label}</span>
      {children}
      {hint && <span className="block text-xs text-sand-500">{hint}</span>}
    </label>
  )
}

const inputCls = 'input-base w-full'


function accountDialogDefaults(existing: StrmAccount | null) {
  const preview = existing?.config_preview
  return {
    provider: (existing?.provider ?? 'cloud115') as StrmProvider,
    name: existing?.name ?? '',
    enabled: existing?.enabled ?? true,
    server: preview?.server ?? '',
    token: '',
  }
}

// ─── 添加/编辑网盘账号 ────────────────────────────────────────────────────────

const PROVIDER_OPTIONS: { provider: StrmProvider; label: string; desc: string }[] = [
  { provider: 'cloud115', label: '115 网盘', desc: '开放平台扫码授权' },
  { provider: 'openlist', label: 'OpenList', desc: 'OpenList / AList 兼容服务' },
]

export function StrmAccountDialog({
  existing,
  onClose,
  onSaved,
}: {
  existing: StrmAccount | null
  onClose: () => void
  onSaved: () => void
}) {
  const defaults = accountDialogDefaults(existing)
  const [provider, setProvider] = useState<StrmProvider>(defaults.provider)
  const [name, setName] = useState(defaults.name)
  const [enabled, setEnabled] = useState(defaults.enabled)
  const [server, setServer] = useState(defaults.server)
  const [token, setToken] = useState(defaults.token)
  const [saving, setSaving] = useState(false)
  const [stagingDir, setStagingDir] = useState({
    id: existing?.config_preview?.cloud_download_staging_id ?? '',
    path: existing?.config_preview?.cloud_download_staging_path ?? '',
  })
  const [browsingStaging, setBrowsingStaging] = useState(false)

  const openListAuth = {
    server, token,
    hasToken: Boolean(existing?.config_preview?.has_token),
  }

  const buildConfig = (): Record<string, string> => {
    switch (provider) {
      case 'cloud115':
        return stagingDir.id === (existing?.config_preview?.cloud_download_staging_id ?? '') ? {} : {
          cloud_download_staging_id: stagingDir.id,
          cloud_download_staging_path: stagingDir.path,
        }
      case 'openlist':
        return openListAuthConfig(openListAuth)
      default:
        return {}
    }
  }

  const canSave = () => {
    switch (provider) {
      case 'openlist':
        return !openListAuthError(openListAuth)
      default:
        return false
    }
  }

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (provider === 'openlist') {
      const error = openListAuthError(openListAuth)
      if (error) {
        toast.error(error)
        return
      }
    }
    setSaving(true)
    try {
      if (existing) {
        await strmAPI.updateAccount(existing.id, {
          name,
          provider: existing.provider,
          enabled,
          config: buildConfig(),
        })
        toast.success('网盘账号已更新')
      } else {
        if (!canSave()) {
          toast.error('请先完成凭据配置')
          return
        }
        await strmAPI.createAccount({ name, provider, config: buildConfig() })
        toast.success('网盘账号已添加')
      }
      onSaved()
    } catch (err) {
      toast.error(apiErrorMessage(err))
    } finally {
      setSaving(false)
    }
  }

  return (
    <DialogShell
      title={existing ? '编辑网盘账号' : '添加网盘账号'}
      subtitle="115 开放平台扫码授权；OpenList 填写服务地址与 Token"
      onClose={onClose}
      wide
    >
      <form name="strm-remote-account" autoComplete="off" onSubmit={submit} className="space-y-5">
        {/* 提供方选择 */}
        {!existing && (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            {PROVIDER_OPTIONS.map((option) => {
              const active = provider === option.provider
              return (
                <button
                  key={option.provider}
                  type="button"
                  onClick={() => setProvider(option.provider)}
                  className={
                    'rounded-2xl border-2 p-3 text-left transition ' +
                    (active ? 'border-brand-400 bg-brand-50' : 'border-gray-100 bg-white hover:border-gray-200')
                  }
                >
                  <Cloud size={20} className={active ? 'text-brand-500' : 'text-sand-500'} />
                  <p className="mt-1.5 text-sm font-bold text-ink-600">{option.label}</p>
                  <p className="text-[11px] text-sand-500">{option.desc}</p>
                </button>
              )
            })}
          </div>
        )}

        <Field label="账号备注">
          <input
            name="strm-account-label"
            autoComplete="off"
            className={inputCls}
            value={name}
            placeholder={STRM_PROVIDER_LABELS[provider]}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>

        {(provider === 'cloud115' || provider === 'openlist') && existing?.username && (
          <dl className="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-sm">
            <dt className="text-ink-100">网盘用户名</dt>
            <dd className="min-w-0 break-all text-ink-600">{existing.username}</dd>
          </dl>
        )}

        {provider === 'cloud115' && (
          <Strm115AuthPanel
            existing={existing}
            accountName={name}
            onAuthed={(account) => {
              toast.success(`「${account.name}」授权成功`)
              onSaved()
            }}
          />
        )}

        {provider === 'cloud115' && existing && (
          <section aria-label="云下载暂存目录" className="space-y-2 rounded-xl border border-gray-100 p-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="min-w-0">
                <p className="text-sm font-medium text-ink-100">云下载暂存目录</p>
                <p className="mt-0.5 break-all text-xs text-ink-50">{stagingDir.path || stagingDir.id || '未选择目录'}</p>
              </div>
              <div className="flex items-center gap-2">
                {stagingDir.id && <button type="button" className="text-sm text-ink-50" onClick={() => setStagingDir({ id: '', path: '' })}>清除</button>}
                <button type="button" className="neon-button disabled:opacity-50" disabled={!existing.has_credential || !existing.enabled}
                  onClick={() => setBrowsingStaging(true)}><Folder size={14} />选择目录</button>
              </div>
            </div>
            <p className="text-xs text-sand-500">请选择 STRM 同步范围之外的目录。通过 Bot 下载的文件会保存在这里。</p>
          </section>
        )}

        {provider === 'openlist' && (
          <Field label="OpenList 服务地址" hint="必须包含 http:// 或 https://，如 https://list.example.com 或 http://192.168.1.10:5244">
            <input name="strm-openlist-server" autoComplete="url" autoCapitalize="none" spellCheck={false} className={inputCls} value={server} placeholder="https://list.example.com" onChange={(e) => setServer(e.target.value)} />
          </Field>
        )}

        {provider === 'openlist' && (
          <OpenListAuthFields
            token={token}
            onTokenChange={setToken}
            hasToken={openListAuth.hasToken}
          />
        )}

        {existing && provider !== 'cloud115' && (
          <label className="flex cursor-pointer items-center gap-2 text-sm text-ink-100">
            <input
              type="checkbox"
              className="h-4 w-4 accent-primary-400"
              checked={enabled}
              onChange={(e) => setEnabled(e.target.checked)}
            />
            启用该账号
          </label>
        )}

        {(provider !== 'cloud115' || existing) && (
          <div className="flex justify-end gap-2 pt-2">
            <button type="button" onClick={onClose} className="rounded-xl border border-gray-200 px-4 py-2 text-sm font-semibold text-ink-100 hover:bg-gray-50">
              取消
            </button>
            <button type="submit" disabled={saving} className="neon-button disabled:opacity-50">
              {saving ? <Loader2 size={16} className="animate-spin" /> : <Save size={16} />}
              保存
            </button>
          </div>
        )}
      </form>
      {browsingStaging && existing && (
        <StrmDirBrowserDialog accountId={existing.id} onClose={() => setBrowsingStaging(false)}
          onSelect={(id, _name, fullPath) => {
            if (!id || id === '0') {
              toast.error('请选择一个网盘文件夹作为暂存目录。')
              return
            }
            setStagingDir({ id, path: fullPath ?? '' })
            setBrowsingStaging(false)
          }} />
      )}
    </DialogShell>
  )
}

// ─── 115 登录二维码（canvas 渲染；115 返回的是扫码页面链接而非图片） ───────────

// QR 尺寸：物理像素 = CSS 像素（避免 canvas 被 CSS 缩放导致裁切/模糊）
const STRM_BASE_URL = 'strm.base_url'
const STRM_115_API_QPS = 'strm.115_api_qps'

export function Strm115RateDialog({ onClose }: { onClose: () => void }) {
  const inputID = useId()
  const [qps, setQPS] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    let active = true
    strmAPI.getSettings()
      .then((settings) => { if (active) setQPS(settings[STRM_115_API_QPS]) })
      .catch((err) => { if (active) setError(apiErrorMessage(err)) })
    return () => { active = false }
  }, [])

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (qps === null || saving) return
    setSaving(true)
    setError('')
    try {
      await strmAPI.updateSettings({ [STRM_115_API_QPS]: qps })
      toast.success('115 接口速率已保存')
      onClose()
    } catch (err) {
      setError(apiErrorMessage(err))
    } finally {
      setSaving(false)
    }
  }

  return (
    <DialogShell title="115 接口速率" subtitle="所有 115 网盘账号共用，保存后立即生效" onClose={() => { if (!saving) onClose() }}>
      {qps === null ? (
        error ? <p role="alert" className="text-sm text-rose-600">{error}</p> : (
          <div role="status" className="flex justify-center py-8 text-ink-50">
            <Loader2 className="animate-spin" aria-label="正在加载" />
          </div>
        )
      ) : (
        <form onSubmit={submit} className="space-y-4">
          <div className="space-y-1">
            <label htmlFor={inputID} className="text-sm font-medium text-ink-100">每秒请求数</label>
            <input id={inputID} type="number" min={1} step={1} required disabled={saving}
              aria-describedby={`${inputID}-help`} className={inputCls} value={qps}
              onChange={(event) => { setQPS(event.target.value); setError('') }} />
            <p id={`${inputID}-help`} className="text-xs text-sand-500">默认每秒 1 次，用于文件管理、同步和获取播放直链等操作。</p>
          </div>
          {error && <p role="alert" className="text-sm text-rose-600">{error}</p>}
          <div className="flex justify-end gap-2">
            <button type="button" onClick={onClose} disabled={saving} className="rounded-xl border border-gray-200 px-4 py-2 text-sm font-semibold text-ink-100 hover:bg-gray-50 disabled:opacity-50">
              取消
            </button>
            <button type="submit" disabled={saving} className="neon-button disabled:opacity-50">
              {saving ? <Loader2 size={16} className="animate-spin" /> : <Save size={16} />}
              保存
            </button>
          </div>
        </form>
      )}
    </DialogShell>
  )
}

function strmPlaybackHostname(address: string) {
  if (!/^https?:\/\/[^/\s]/i.test(address)) return ''
  try {
    return new URL(address).hostname.toLowerCase().replace(/\.$/, '')
  } catch {
    return ''
  }
}

function strmPlaybackAddressHint(hostname: string) {
  if (!hostname) return ''
  if (hostname === 'localhost' || hostname.endsWith('.localhost') || /^127\.(?:\d+\.){2}\d+$/.test(hostname) || hostname === '[::1]') {
    return '仅适用于与 Nook 共用网络环境的服务。Emby 在另一个容器时，请填写它能访问的 Nook 地址。'
  }
  if (/^(?:10\.\d+|172\.(?:1[6-9]|2\d|3[01])|192\.168|169\.254)\.\d+\.\d+$/.test(hostname) ||
    /^\[(?:f[cd][0-9a-f]{2}|fe[89ab][0-9a-f]):/.test(hostname) ||
    (!hostname.includes('.') && !hostname.startsWith('[')) || hostname.endsWith('.local')) {
    return ''
  }
  return '如果 STRM 播放接口可从公网访问，拿到完整链接的人可能无需登录就能播放。'
}

const SETTING_DEFS: SettingDef[] = [
  { key: 'strm.video_ext', label: '视频扩展名', type: 'text', hint: '逗号分隔，命中即生成 .strm，默认包含 ISO' },
  { key: 'strm.meta_ext', label: '元数据扩展名', type: 'text', hint: '逗号分隔，进入下载/上传队列（nfo/图片/字幕）' },
  { key: 'strm.exclude_name', label: '排除文件名', type: 'text', hint: '逗号分隔，文件名包含任一关键词即跳过' },
  { key: 'strm.min_video_size_mb', label: '最小视频大小(MB)', type: 'number', hint: '小于该大小的视频不生成 STRM，0 表示不限' },
  {
    key: 'strm.add_path',
    label: '链接附带的文件信息',
    type: 'select',
    options: [
      { value: '1', label: '完整路径' },
      { value: '2', label: '仅文件名' },
      { value: '3', label: '不附带' },
    ],
  },
  {
    key: 'strm.keep_ext',
    label: '保留视频扩展名（多版本）',
    type: 'toggle',
    hint: '关闭（默认）：同名不同扩展（如 竞女01.mkv / 竞女01.mp4）择优生成一条 name.strm；开启：分别生成 name.mkv.strm / name.mp4.strm，保留全部版本供播放切换',
  },
  { key: 'strm.download_threads', label: '下载队列线程数', type: 'number', hint: '元数据下载并发数' },
  { key: 'strm.upload_threads', label: '上传队列线程数', type: 'number', hint: '元数据上传并发数' },
]

export function StrmSettingsDialog({ onClose, onAddressChange }: { onClose: () => void; onAddressChange: (address: string) => void }) {
  const addressID = useId()
  const [values, setValues] = useState<Record<string, string> | null>(null)
  const [saving, setSaving] = useState(false)
  const [addressError, setAddressError] = useState('')
  const address = values?.[STRM_BASE_URL] ?? ''
  const addressHostname = strmPlaybackHostname(address.trim())
  const addressHint = strmPlaybackAddressHint(addressHostname)

  const updateAddress = (value: string) => {
    setAddressError('')
    setValues((current) => current && { ...current, [STRM_BASE_URL]: value })
  }

  useEffect(() => {
    let active = true
    strmAPI
      .getSettings()
      .then((settings) => {
        if (!active) return
        setValues(settings)
        onAddressChange(settings[STRM_BASE_URL]?.trim() ?? '')
      })
      .catch((err) => { if (active) toast.error(apiErrorMessage(err)) })
    return () => { active = false }
  }, [onAddressChange])

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (!values) return
    if (address.trim() && !addressHostname) {
      setAddressError('请输入包含 http:// 或 https:// 的完整地址。')
      return
    }
    setSaving(true)
    try {
      const payload = { ...values }
      delete payload[STRM_115_API_QPS]
      await strmAPI.updateSettings(payload)
      onAddressChange(address.trim())
      toast.success('STRM 设置已保存')
      onClose()
    } catch (err) {
      toast.error(apiErrorMessage(err))
    } finally {
      setSaving(false)
    }
  }

  return (
    <DialogShell title="STRM 设置" subtitle="全局默认配置，同步目录可单独覆盖" onClose={onClose} wide>
      {!values ? (
        <div className="flex justify-center py-10 text-ink-50">
          <Loader2 className="animate-spin" />
        </div>
      ) : (
        <form onSubmit={submit} className="space-y-4">
          <div className="grid items-start gap-2 md:grid-cols-[280px_1fr]">
            <div>
              <label htmlFor={addressID} className="text-sm font-medium text-ink-100">STRM 播放地址</label>
              <p id={`${addressID}-help`} className="mt-0.5 text-xs text-sand-500">
                此地址会写入生成的 STRM 文件。如果用 Emby 读取 STRM，请填写 Emby 服务器能访问的 Nook 地址。
              </p>
            </div>
            <div className="min-w-0 space-y-2">
              <input
                id={addressID}
                className={inputCls}
                inputMode="url"
                autoCapitalize="none"
                spellCheck={false}
                value={address}
                placeholder="http://127.0.0.1:18080"
                aria-invalid={Boolean(addressError)}
                aria-describedby={`${addressID}-help ${addressID}-note`}
                onChange={(event) => updateAddress(event.target.value)}
              />
              <div id={`${addressID}-note`} aria-live="polite">
                {addressError ? <p className="text-xs text-rose-600">{addressError}</p> :
                  addressHint && <p className="text-xs text-ink-50">{addressHint}</p>}
              </div>
            </div>
          </div>
          {SETTING_DEFS.map((def) => (
            <SettingRow
              key={def.key}
              def={def}
              value={values[def.key] ?? ''}
              showKey={false}
              onChange={(value) => setValues((v) => ({ ...v!, [def.key]: value }))}
            />
          ))}
          <div className="flex justify-end gap-2 pt-2">
            <button type="button" onClick={onClose} className="rounded-xl border border-gray-200 px-4 py-2 text-sm font-semibold text-ink-100 hover:bg-gray-50">
              取消
            </button>
            <button type="submit" disabled={saving} className="neon-button disabled:opacity-50">
              {saving ? <Loader2 size={16} className="animate-spin" /> : null}
              保存设置
            </button>
          </div>
        </form>
      )}
    </DialogShell>
  )
}

// ─── 添加/编辑同步目录 ────────────────────────────────────────────────────────

/** 推断已有配置当前实际拼在本地输出目录末尾的尾段（目录名或 115 目录 ID）。 */
function initRemoteTail(existing: StrmSyncPath): string {
  if (existing.provider === 'local') return ''
  const cidTail = remoteTailNameOf(existing.remote_path)
  const nameTail = lastPathSegment(existing.remote_display_path ?? '')
  if (nameTail && lastPathSegment(existing.local_path) === nameTail) return nameTail
  return cidTail
}

const directoryDisplayCls = 'min-w-0 cursor-default break-all rounded-lg bg-(--app-panel) px-3 py-2.5 text-sm text-(--app-subtle)'

function BrowseDirectoryButton({ label, onClick, disabled }: {
  label: string
  onClick: () => void
  disabled?: boolean
}) {
  return (
    <button type="button" aria-label={label} disabled={disabled} onClick={onClick}
      className="inline-flex min-h-10 shrink-0 items-center gap-1.5 self-start rounded-lg border border-gray-200 px-3 text-sm font-semibold text-ink-100 enabled:hover:bg-gray-50 disabled:opacity-50">
      <Folder size={14} aria-hidden="true" />
      浏览
    </button>
  )
}

export function StrmSyncPathDialog({
  accounts,
  existing,
  onClose,
  onSaved,
  onAddressMissing,
}: {
  accounts: StrmAccount[]
  existing: StrmSyncPath | null
  onClose: () => void
  onSaved: () => void
  onAddressMissing: () => void
}) {
  const [form, setForm] = useState<StrmSyncPathInput & { outputBase: string }>(() => ({
    name: existing?.name ?? '',
    provider: existing?.provider ?? 'cloud115',
    account_id: existing?.account_id ?? '',
    remote_path: existing?.remote_path ?? '',
    remote_display_path: existing?.remote_display_path ?? '',
    local_path: existing?.local_path ?? '',
    outputBase: existing ? localOutputBase(existing.local_path, initRemoteTail(existing)) : '',
    strm_base_url: existing?.strm_base_url ?? '',
    video_ext: existing?.video_ext ?? '',
    meta_ext: existing?.meta_ext ?? '',
    exclude_name: existing?.exclude_name ?? '',
    min_video_size_mb: existing?.min_video_size_mb ?? 0,
    add_path: existing?.add_path ?? 1,
    download_meta: existing?.download_meta ?? true,
    upload_meta: existing?.upload_meta ?? false,
    delete_dir: existing?.delete_dir ?? false,
    delete_orphan_nfo: existing?.delete_orphan_nfo ?? false,
    keep_ext: existing?.keep_ext ?? false,
    cron: existing?.cron ?? '',
    enable_cron: existing?.enable_cron ?? false,
    sync_mode: existing?.sync_mode ?? 'incremental',
    enabled: existing?.enabled ?? true,
  }))
  const [saving, setSaving] = useState(false)
  const [addressMissing, setAddressMissing] = useState(false)
  const [browsing, setBrowsing] = useState(false)
  const [browsingLocal, setBrowsingLocal] = useState<null | 'remote_path' | 'local_path'>(null)

  useEffect(() => {
    if (existing) return
    strmAPI
      .getSettings()
      .then((settings) => {
        const keepExt = settings['strm.keep_ext']
        if (keepExt === 'true' || keepExt === '1') {
          setForm((f) => ({ ...f, keep_ext: true }))
        }
      })
      .catch(() => undefined)
  }, [existing])

  const set = <K extends keyof StrmSyncPathInput>(key: K, value: StrmSyncPathInput[K]) =>
    setForm((f) => ({ ...f, [key]: value }))

  const updateRemotePath = (remotePath: string, displayPath?: string) => {
    setForm((f) => {
      const tail = remoteTailNameOf(remotePath, displayPath)
      return {
        ...f,
        remote_path: remotePath,
        remote_display_path: displayPath ?? '',
        local_path: appendRemoteTail(f.outputBase, tail),
      }
    })
  }

  const selectLocalOutputPath = (localPath: string) => {
    setForm((f) => {
      const tail = f.provider === 'local' ? '' : remoteTailNameOf(f.remote_path, f.remote_display_path)
      const output = appendRemoteTail(localPath, tail)
      return { ...f, local_path: output, outputBase: localOutputBase(output, tail) }
    })
  }

  const isLocal = form.provider === 'local'
  const availableAccounts = accounts.filter((a) => a.provider === form.provider && a.has_credential)
  const remoteDisplayPath = isLocal ? '' : form.remote_display_path?.trim() ?? ''
  const remoteTail = isLocal ? '' : remoteTailNameOf(form.remote_path, remoteDisplayPath)
  const outputLabel = remoteTail ? '本地输出父目录' : '本地输出目录'
  const sourceLabel = isLocal ? '本地源目录' : '远端目录'
  const remotePlaceholder = form.account_id ? '根目录（默认）' : '请先选择网盘账号'
  const sourcePath = remoteDisplayPath || form.remote_path || (isLocal ? '请选择本地源目录' : remotePlaceholder)

  // 编辑旧配置时补齐展示路径，保留已保存的本地输出目录。
  useEffect(() => {
    if (existing?.provider !== 'cloud115' || existing.remote_display_path) return
    const { account_id: accountId, remote_path: remotePath } = existing
    if (!accountId || !remotePath || remotePath === '0') return
    let active = true
    strmAPI.resolveRemoteDirPath(accountId, remotePath)
      .then((fullPath) => {
        if (!active || !fullPath) return
        setForm((f) => {
          if (f.provider !== 'cloud115' || f.account_id !== accountId ||
              f.remote_path !== remotePath || f.remote_display_path) return f
          return {
            ...f,
            outputBase: localOutputBase(f.local_path, initRemoteTail({ ...existing, remote_display_path: fullPath })),
            remote_display_path: fullPath,
          }
        })
      })
      .catch(() => undefined)
    return () => { active = false }
  }, [existing])

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (!form.name.trim()) {
      toast.error('请填写目录名称')
      return
    }
    setSaving(true)
    try {
      if (!existing) {
        const settings = await strmAPI.getSettings()
        if (!settings[STRM_BASE_URL]?.trim()) {
          setAddressMissing(true)
          onAddressMissing()
          return
        }
        setAddressMissing(false)
      }
      const { outputBase: _outputBase, ...input } = form
      if (existing) {
        await strmAPI.updatePath(existing.id, input)
        toast.success('同步目录已更新')
      } else {
        await strmAPI.createPath(input)
        toast.success('同步目录已添加')
      }
      onSaved()
    } catch (err) {
      toast.error(apiErrorMessage(err))
    } finally {
      setSaving(false)
    }
  }

  return (
    <DialogShell
      title={existing ? '编辑同步目录' : '添加同步目录'}
      subtitle="把网盘 / 本地目录的视频生成 .strm 文件到本地输出目录"
      onClose={onClose}
      wide
    >
      <form onSubmit={submit} className="space-y-4">
        <Field label="目录名称（必填）">
          <input className={inputCls} required value={form.name} placeholder="例如：115 华语电视剧" onChange={(e) => set('name', e.target.value)} />
        </Field>

        <div className="grid gap-3 md:grid-cols-2">
          <Field label="同步类型">
            <select
              className={inputCls}
              value={form.provider}
              onChange={(e) => {
                const provider = e.target.value as StrmProvider
                setForm((f) => ({
                  ...f,
                  provider,
                  account_id: '',
                  remote_path: '',
                  remote_display_path: '',
                  local_path: f.outputBase,
                }))
              }}
            >
              <option value="cloud115">115 网盘</option>
              <option value="openlist">OpenList</option>
              <option value="local">本地目录</option>
            </select>
          </Field>
          {!isLocal && (
            <Field label="网盘账号">
              <select
                className={inputCls}
                value={form.account_id ?? ''}
                onChange={(e) => {
                  const accountID = e.target.value
                  setForm((f) => ({
                    ...f,
                    account_id: accountID,
                    remote_path: '',
                    remote_display_path: '',
                    local_path: f.outputBase,
                  }))
                }}
                disabled={availableAccounts.length === 0}
              >
                <option value="">{availableAccounts.length === 0 ? '请先添加已授权的网盘账号' : '请选择账号'}</option>
                {availableAccounts.map((account) => (
                  <option key={account.id} value={account.id}>
                    {account.name}{account.enabled ? '' : '（已停用）'}
                  </option>
                ))}
              </select>
            </Field>
          )}
        </div>

        <div className="space-y-1">
          <p className="text-sm font-medium text-ink-100">{sourceLabel}</p>
          <div className="flex items-stretch gap-2">
            <p className={`${directoryDisplayCls} flex-1`}>{sourcePath}</p>
            <BrowseDirectoryButton
              label={`浏览${sourceLabel}`}
              disabled={!isLocal && !form.account_id}
              onClick={isLocal ? () => setBrowsingLocal('remote_path') : () => setBrowsing(true)}
            />
          </div>
          {isLocal && <p className="text-xs text-ink-50">扫描该目录下的视频生成 strm</p>}
        </div>

        <div className="space-y-1">
          <p className="text-sm font-medium text-ink-100">{outputLabel}</p>
          <div className="flex items-stretch gap-2">
            <p className={`${directoryDisplayCls} flex-1`}>{form.outputBase || '请选择输出目录'}</p>
            <BrowseDirectoryButton label="浏览本地输出目录" onClick={() => setBrowsingLocal('local_path')} />
          </div>
          {remoteTail && (
            <p className="flex flex-wrap items-baseline gap-x-2 gap-y-1 text-xs text-ink-50">
              {form.local_path
                ? <>最终输出路径 <code className="break-all text-ink-100">{form.local_path}</code></>
                : <>选择父目录后，将在其中使用「{remoteTail}」作为输出目录。</>}
            </p>
          )}
        </div>

        <details className="rounded-2xl border border-gray-100 bg-gray-50/50 p-3">
          <summary className="cursor-pointer text-sm font-semibold text-ink-600">高级选项</summary>
          <div className="mt-3 space-y-3">
            <div className="grid gap-3 md:grid-cols-3">
              <Field label="视频扩展名（覆盖全局）" hint="留空继承全局设置，默认包含 ISO">
                <input className={inputCls} value={form.video_ext ?? ''} placeholder="mkv,mp4,avi" onChange={(e) => set('video_ext', e.target.value)} />
              </Field>
              <Field label="元数据扩展名（覆盖全局）">
                <input className={inputCls} value={form.meta_ext ?? ''} placeholder="nfo,jpg,srt" onChange={(e) => set('meta_ext', e.target.value)} />
              </Field>
              <Field label="排除文件名（覆盖全局）">
                <input className={inputCls} value={form.exclude_name ?? ''} placeholder="sample,trailer" onChange={(e) => set('exclude_name', e.target.value)} />
              </Field>
            </div>
            <div className="grid gap-3 md:grid-cols-3">
              <Field label="最小视频大小(MB)" hint="0 表示继承全局设置">
                <input
                  className={inputCls}
                  type="number"
                  min={0}
                  value={form.min_video_size_mb ?? 0}
                  onChange={(e) => set('min_video_size_mb', Number(e.target.value))}
                />
              </Field>
              <Field label="STRM 链接 path 参数">
                <select className={inputCls} value={form.add_path ?? 1} onChange={(e) => set('add_path', Number(e.target.value))}>
                  <option value={1}>完整远端路径</option>
                  <option value={2}>仅文件名</option>
                  <option value={3}>不带 path</option>
                </select>
              </Field>
              <Field label="默认同步模式" hint="定时触发或快速同步时的策略">
                <select className={inputCls} value={form.sync_mode ?? 'incremental'} onChange={(e) => set('sync_mode', e.target.value as 'incremental' | 'full')}>
                  <option value="incremental">增量同步（快速）</option>
                  <option value="full">全量同步（全量校验）</option>
                </select>
              </Field>
            </div>
            <Field label="定时同步 Cron" hint="5 段表达式，如 0 */6 * * *">
              <input className={inputCls} value={form.cron ?? ''} placeholder="0 */6 * * *" onChange={(e) => set('cron', e.target.value)} />
            </Field>
            <div className="grid gap-2 md:grid-cols-2">
              <ToggleRow label="下载元数据" checked={form.download_meta ?? true} onChange={(v) => set('download_meta', v)} />
              <ToggleRow label="上传元数据" checked={form.upload_meta ?? false} onChange={(v) => set('upload_meta', v)} />
              <ToggleRow
                label="清理失效 STRM 时删除同名 NFO"
                hint="多个版本共用时，保留到最后一个版本移除。"
                checked={form.delete_orphan_nfo ?? false}
                onChange={(v) => set('delete_orphan_nfo', v)}
              />
              <ToggleRow label="清理空目录" checked={form.delete_dir ?? false} onChange={(v) => set('delete_dir', v)} />
              <ToggleRow
                label="保留视频扩展名（多版本）"
                checked={form.keep_ext ?? false}
                onChange={(v) => set('keep_ext', v)}
              />
              <ToggleRow label="启用定时同步" checked={form.enable_cron ?? false} onChange={(v) => set('enable_cron', v)} />
              <ToggleRow label="启用该目录" checked={form.enabled ?? true} onChange={(v) => set('enabled', v)} />
            </div>
          </div>
        </details>

        {addressMissing && (
          <p role="alert" className="text-sm text-rose-600">播放地址已清空，请在「STRM 设置」中重新填写。</p>
        )}
        <div className="flex justify-end gap-2 pt-2">
          <button type="button" onClick={onClose} className="rounded-xl border border-gray-200 px-4 py-2 text-sm font-semibold text-ink-100 hover:bg-gray-50">
            取消
          </button>
          <button type="submit" disabled={saving} className="neon-button disabled:opacity-50">
            {saving ? <Loader2 size={16} className="animate-spin" /> : <Save size={16} />}
            保存
          </button>
        </div>
      </form>

      {browsing && form.account_id && (
        <StrmDirBrowserDialog
          accountId={form.account_id}
          initialDir={form.provider === 'cloud115' && !remoteDisplayPath ? undefined : form.remote_path || undefined}
          initialDisplayPath={form.provider === 'cloud115' ? remoteDisplayPath : undefined}
          onSelect={(id, _name, fullPath) => {
            updateRemotePath(id, form.provider === 'cloud115' ? fullPath || '/' : undefined)
            setBrowsing(false)
          }}
          onClose={() => setBrowsing(false)}
        />
      )}

      {browsingLocal && (
        <LocalDirBrowserDialog
          initialDir={(browsingLocal === 'local_path' ? form.outputBase : form.remote_path) || undefined}
          title={browsingLocal === 'local_path' ? `选择${outputLabel}` : '选择本地源目录'}
          allowCreate={browsingLocal === 'local_path'}
          onSelect={(path) => {
            if (browsingLocal === 'local_path') {
              selectLocalOutputPath(path)
            } else {
              set(browsingLocal, path)
            }
            setBrowsingLocal(null)
          }}
          onClose={() => setBrowsingLocal(null)}
        />
      )}
    </DialogShell>
  )
}

function ToggleRow({ label, hint, checked, onChange }: { label: string; hint?: string; checked: boolean; onChange: (v: boolean) => void }) {
  const hintID = useId()
  const [open, setOpen] = useState(false)
  const row = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!open) return
    const dismissOutside = (event: PointerEvent) => {
      if (!row.current?.contains(event.target as Node)) setOpen(false)
    }
    const dismissOnEscape = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setOpen(false)
    }
    document.addEventListener('pointerdown', dismissOutside)
    document.addEventListener('keydown', dismissOnEscape)
    return () => {
      document.removeEventListener('pointerdown', dismissOutside)
      document.removeEventListener('keydown', dismissOnEscape)
    }
  }, [open])

  const control = (
    <label className="flex cursor-pointer items-center gap-2 text-sm text-ink-100">
      <input
        type="checkbox"
        className="h-4 w-4 accent-primary-400"
        aria-describedby={hint ? hintID : undefined}
        checked={checked}
        onChange={(e) => onChange(e.target.checked)}
      />
      {label}
    </label>
  )
  if (!hint) return control

  return (
    <div ref={row} className="relative flex w-fit max-w-full items-center gap-1"
      onPointerEnter={(e) => { if (e.pointerType === 'mouse') setOpen(true) }}
      onPointerLeave={(e) => { if (e.pointerType === 'mouse' && !e.currentTarget.querySelector(':focus-visible')) setOpen(false) }}
      onFocus={(e) => { if (e.target.matches(':focus-visible')) setOpen(true) }}
      onBlur={(e) => { if (!e.currentTarget.contains(e.relatedTarget)) setOpen(false) }}>
      {control}
      <button type="button" aria-label={label + '说明'} aria-expanded={open} aria-controls={hintID}
        className="inline-flex size-6 shrink-0 items-center justify-center rounded-md text-(--app-muted) hover:text-(--app-text)"
        onClick={() => setOpen((value) => !value)}>
        <Info size={14} aria-hidden="true" />
      </button>
      <span id={hintID} role="tooltip" hidden={!open}
        className="absolute bottom-full left-0 z-10 w-max max-w-full rounded-lg bg-(--app-tooltip-bg) px-2.5 py-1.5 text-xs leading-5 text-(--app-tooltip-text) shadow-md">
        {hint}
      </span>
    </div>
  )
}

/** 把浏览时经过的目录名称链拼成以 / 开头的完整展示路径。 */
function chainFullPath(chain: { id: string; name: string }[]): string {
  const names = chain.map((item) => item.name.trim()).filter(Boolean)
  return names.length > 0 ? '/' + names.join('/') : ''
}

// ─── 远端目录浏览选择器 ───────────────────────────────────────────────────────

function StrmDirBrowserDialog({
  accountId,
  initialDir,
  initialDisplayPath,
  onSelect,
  onClose,
}: {
  accountId: string
  initialDir?: string
  initialDisplayPath?: string
  onSelect: (id: string, name?: string, fullPath?: string) => void
  onClose: () => void
}) {
  const [dir, setDir] = useState(initialDir ?? '')
  const [entries, setEntries] = useState<StrmRemoteEntry[]>([])
  const [loading, setLoading] = useState(true)
  // 已进入目录的名称链：面包屑按名称展示，「选择当前目录」时回传末级名称
  const [dirChain, setDirChain] = useState<{ id: string; name: string }[]>([])
  const dirChainRef = useRef<{ id: string; name: string }[]>([])
  // 递增序号守卫：快速连续进入目录时丢弃过期目录响应
  const loadSeqRef = useRef(0)

  const load = async (target: string, nextChain?: { id: string; name: string }[]) => {
    const seq = ++loadSeqRef.current
    setLoading(true)
    try {
      const list = await strmAPI.listRemoteDir(accountId, target)
      if (seq !== loadSeqRef.current) return
      if (nextChain) dirChainRef.current = nextChain
      setEntries(list)
      setDir(target)
      setDirChain([...dirChainRef.current])
    } catch (err) {
      if (seq !== loadSeqRef.current) return
      toast.error(apiErrorMessage(err))
    } finally {
      if (seq === loadSeqRef.current) setLoading(false)
    }
  }

  useEffect(() => {
    const initialNames = initialDir ? initialDisplayPath?.split('/').filter(Boolean) ?? [] : []
    const initialChain = initialNames.map((name, index) => ({
      id: index === initialNames.length - 1 ? initialDir ?? '' : '',
      name,
    }))
    load(initialDir ?? '', initialChain).catch(() => undefined)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [accountId])

  const enterDir = (entry: StrmRemoteEntry) => {
    const chain = [...dirChainRef.current]
    const existingIdx = chain.findIndex((item) => item.id === entry.id)
    if (existingIdx >= 0) chain.splice(existingIdx + 1)
    else chain.push({ id: entry.id, name: entry.name })
    load(entry.id, chain).catch(() => undefined)
  }

  return (
    <div
      className="fixed inset-0 z-110 flex items-center justify-center bg-black/35 p-4 backdrop-blur-xs"
      onClick={onClose}
    >
      <div
        role="dialog"
        aria-modal="true"
        className="flex max-h-[80vh] w-full max-w-2xl flex-col overflow-hidden rounded-3xl border border-white/70 bg-white shadow-2xl"
        onClick={(event) => event.stopPropagation()}
      >
        <div className="flex items-center justify-between border-b border-gray-100 px-6 py-4">
          <h3 className="font-display text-lg font-bold text-ink-600">选择远端目录</h3>
          <button type="button" onClick={onClose} className="rounded-xl p-1.5 text-ink-50 transition hover:bg-gray-100 hover:text-ink-600">
            <X size={20} />
          </button>
        </div>
        <div className="flex items-center gap-1 border-b border-gray-100 px-6 py-2.5 text-xs text-sand-500">
          <button type="button" className="hover:text-brand-500" onClick={() => load('', [])}>
            根目录
          </button>
          {(dirChain.length > 0 ? dirChain.map((item) => item.name) : dir.split('/').filter(Boolean)).map((label, index) => (
            <span key={label + index} className="flex items-center gap-1">
              <ChevronRight size={12} />
              <span>{label}</span>
            </span>
          ))}
          <span className="ml-2 text-ink-50">{dir || '（根目录 / 0）'}</span>
        </div>
        <div className="min-h-[260px] flex-1 overflow-y-auto p-3">
          {loading ? (
            <div className="flex justify-center py-10 text-ink-50">
              <Loader2 className="animate-spin" />
            </div>
          ) : entries.length === 0 ? (
            <p className="py-10 text-center text-sm text-sand-500">该目录为空</p>
          ) : (
            <div className="space-y-1">
              {entries.map((entry) => {
                const Icon = entry.is_dir ? Folder : HardDrive
                return (
                  <button
                    key={entry.id}
                    type="button"
                    className="flex w-full items-center gap-3 rounded-xl px-3 py-2 text-left text-sm transition hover:bg-gray-50"
                    onClick={() => (entry.is_dir ? enterDir(entry) : undefined)}
                    onDoubleClick={() => entry.is_dir && enterDir(entry)}
                  >
                    <Icon size={16} className={entry.is_dir ? 'text-brand-400' : 'text-sand-400'} />
                    <span className="flex-1 truncate text-ink-600">{entry.name}</span>
                    {entry.is_dir ? (
                      <button
                        type="button"
                        className="rounded-lg border border-brand-200 bg-brand-50 px-2.5 py-1 text-xs font-semibold text-brand-500 hover:bg-brand-100"
                        onClick={(e) => {
                          e.stopPropagation()
                          onSelect(entry.id, entry.name, chainFullPath([...dirChainRef.current, { id: entry.id, name: entry.name }]))
                        }}
                      >
                        选择此目录
                      </button>
                    ) : (
                      <span className="text-xs text-sand-400">{formatEntrySize(entry.size)}</span>
                    )}
                  </button>
                )
              })}
            </div>
          )}
        </div>
        <div className="flex items-center justify-between border-t border-gray-100 px-6 py-3">
          <span className="text-xs text-sand-500">双击进入目录，点击「选择此目录」使用该目录 ID / 路径</span>
          <button
            type="button"
            className="neon-button"
            onClick={() => onSelect(dir, dirChain[dirChain.length - 1]?.name, chainFullPath(dirChain))}
            disabled={loading}
          >
            选择当前目录
          </button>
        </div>
      </div>
    </div>
  )
}

function formatEntrySize(size: number): string {
  if (!size) return '-'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let value = size
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit += 1
  }
  return `${value.toFixed(value >= 100 ? 0 : 1)} ${units[unit]}`
}
