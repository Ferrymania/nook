/* eslint-disable react-refresh/only-export-components */
import { useCallback, useEffect, useRef, useState } from 'react'
import { isAxiosError } from 'axios'
import { Link } from 'react-router-dom'
import toast from 'react-hot-toast'
import {
  Activity,
  Ban,
  Cloud,
  Download,
  Folder,
  History,
  Loader2,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  Settings,
  Trash2,
  Upload,
} from 'lucide-react'

import { strmAPI } from '../api/strm'
import { confirmAction } from '../components/confirmAction'
import type { Strm115AccountInfo, StrmAccount, StrmSyncPath, StrmSyncRecord, StrmSyncRecordPage } from '../types/strm'
import { STRM_PROVIDER_LABELS } from '../types/strm'
import { Strm115RateDialog, StrmAccountDialog, StrmSettingsDialog, StrmSyncPathDialog } from './StrmDialogs'
import { Strm115MonitorDialog } from './strm-dialogs/Strm115MonitorDialog'
import { StrmAccountFilesDialog } from './strm-dialogs/StrmAccountFilesDialog'

type StrmDialogKey = 'account' | 'files' | 'settings' | '115-rate' | '115-monitor' | 'path' | null
type AccountTestState = { pending: boolean; error?: string }
type PlaybackAddressStatus = 'loading' | 'unavailable' | 'missing' | 'ready'

const ADD_PATH_HINT_ID = 'strm-add-path-hint'

const STATUS_META: Record<string, { label: string; cls: string }> = {
  '': { label: '尚未同步', cls: 'bg-gray-100 text-gray-500' },
  idle: { label: '尚未同步', cls: 'bg-gray-100 text-gray-500' },
  running: { label: '同步中', cls: 'bg-brand-100 text-brand-600' },
  done: { label: '上次同步成功', cls: 'bg-emerald-100 text-emerald-600' },
  failed: { label: '上次同步失败', cls: 'bg-rose-100 text-rose-600' },
  // 兼容旧版保存的目录状态；新同步结果使用 done / failed。
  ok: { label: '上次同步成功', cls: 'bg-emerald-100 text-emerald-600' },
  error: { label: '上次同步失败', cls: 'bg-rose-100 text-rose-600' },
  canceled: { label: '已取消', cls: 'bg-amber-100 text-amber-600' },
}

const RECORD_STATUS_META: Record<string, { label: string; cls: string }> = {
  pending: { label: '排队中', cls: 'bg-gray-100 text-gray-500' },
  running: { label: '进行中', cls: 'bg-brand-100 text-brand-600' },
  done: { label: '完成', cls: 'bg-emerald-100 text-emerald-600' },
  failed: { label: '失败', cls: 'bg-rose-100 text-rose-600' },
  canceled: { label: '已取消', cls: 'bg-amber-100 text-amber-600' },
}

const iconButtonBaseCls =
  'inline-flex items-center gap-1 rounded-lg border border-gray-200 py-1 text-xs font-semibold text-ink-100 transition hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-50'
const iconButtonCls = `${iconButtonBaseCls} px-2`
const accountButtonCls = `${iconButtonBaseCls} px-1.5`
const cardGridCls = 'grid grid-cols-[repeat(auto-fit,minmax(min(100%,24rem),1fr))] gap-2.5'

export function StrmManagePage() {
  const [accounts, setAccounts] = useState<StrmAccount[]>([])
  const [paths, setPaths] = useState<StrmSyncPath[]>([])
  const [recordSnapshot, setRecordSnapshot] = useState<StrmSyncRecordPage>({ items: [], total: 0, page: 1, page_size: 10 })
  const [recordsLoading, setRecordsLoading] = useState(false)
  const [recordsError, setRecordsError] = useState('')
  const recordPageRef = useRef(1)
  const recordRequestRef = useRef(0)
  const [loading, setLoading] = useState(true)
  const [playbackAddressStatus, setPlaybackAddressStatus] = useState<PlaybackAddressStatus>('loading')
  const [dialog, setDialog] = useState<StrmDialogKey>(null)
  const [editingPath, setEditingPath] = useState<StrmSyncPath | null>(null)
  const [editingAccount, setEditingAccount] = useState<StrmAccount | null>(null)
  const [actingPath, setActingPath] = useState<string | null>(null)
  const [accountTests, setAccountTests] = useState<Record<string, AccountTestState>>({})
  const testingAccountIds = useRef(new Set<string>())

  const loadRecords = useCallback(async (page = recordPageRef.current) => {
    const request = ++recordRequestRef.current
    recordPageRef.current = page
    setRecordsLoading(true)
    setRecordsError('')
    try {
      const snapshot = await strmAPI.listRecordsPage(page)
      if (request !== recordRequestRef.current) return
      recordPageRef.current = snapshot.page
      setRecordSnapshot(snapshot)
    } catch (err) {
      if (request === recordRequestRef.current) setRecordsError(apiErrorMessage(err))
    } finally {
      if (request === recordRequestRef.current) setRecordsLoading(false)
    }
  }, [])

  useEffect(() => () => { recordRequestRef.current += 1 }, [])

  const refresh = useCallback(async () => {
    try {
      const [accts, pths] = await Promise.all([
        strmAPI.listAccounts(),
        strmAPI.listPaths(),
        loadRecords(),
      ])
      setAccounts(accts)
      setPaths(pths)
    } catch {
      /* 保留旧数据 */
    } finally {
      setLoading(false)
    }
  }, [loadRecords])

  useEffect(() => {
    refresh().catch(() => undefined)
  }, [refresh])

  useEffect(() => {
    let active = true
    const finish = (status: PlaybackAddressStatus) => {
      if (active) setPlaybackAddressStatus((current) => current === 'loading' ? status : current)
    }
    strmAPI.getSettings()
      .then((settings) => finish(settings['strm.base_url']?.trim() ? 'ready' : 'missing'))
      .catch(() => finish('unavailable'))
    return () => { active = false }
  }, [])

  // 有进行中的同步时轮询刷新状态
  useEffect(() => {
    if (!paths.some((p) => p.last_sync_status === 'running')) return
    const timer = setInterval(() => {
      if (document.hidden) return
      refresh().catch(() => undefined)
    }, 4000)
    return () => clearInterval(timer)
  }, [paths, refresh])

  const startSync = async (path: StrmSyncPath, mode: 'incremental' | 'full' = 'incremental') => {
    setActingPath(path.id)
    try {
      if (mode === 'full') {
        const confirmed = await confirmAction({
          title: '确认全量同步',
          message: `将重新扫描并比对「${path.name}」下的所有文件，可能比增量同步耗时更长。`,
          confirmText: '开始全量同步',
          danger: false,
        })
        if (!confirmed) return
      }
      await strmAPI.startSync(path.id, mode)
      toast.success(`已开始${mode === 'full' ? '全量' : '增量'}同步「${path.name}」`)
      await refresh()
    } catch (err) {
      toast.error(apiErrorMessage(err))
    } finally {
      setActingPath(null)
    }
  }

  const cancelSync = async (path: StrmSyncPath) => {
    try {
      await strmAPI.cancelSync(path.id)
      toast.success('已请求取消同步')
      await refresh()
    } catch (err) {
      toast.error(apiErrorMessage(err))
    }
  }

  const deletePath = async (path: StrmSyncPath) => {
    const ok = await confirmAction({ message: `确定删除同步目录「${path.name}」？本地已生成的 strm 文件不会删除。`, confirmText: '删除' })
    if (!ok) return
    try {
      await strmAPI.deletePath(path.id)
      toast.success('已删除同步目录')
      await refresh()
    } catch (err) {
      toast.error(apiErrorMessage(err))
    }
  }

  const deleteAccount = async (account: StrmAccount) => {
    const ok = await confirmAction({ message: `确定删除网盘账号「${account.name}」？`, confirmText: '删除' })
    if (!ok) return
    try {
      await strmAPI.deleteAccount(account.id)
      toast.success('已删除网盘账号')
      await refresh()
    } catch (err) {
      toast.error(apiErrorMessage(err))
    }
  }

  const testAccount = async (account: StrmAccount) => {
    if (testingAccountIds.current.has(account.id)) return
    testingAccountIds.current.add(account.id)
    setAccountTests((tests) => ({ ...tests, [account.id]: { pending: true } }))
    try {
      const updated = await strmAPI.testAccount(account.id)
      setAccounts((list) => list.map((a) => (a.id === updated.id ? updated : a)))
      if (updated.last_test_ok) {
        toast.success(`「${account.name}」连接正常`)
      } else {
        toast.error(`「${account.name}」连接失败：${updated.last_test_result}`)
      }
    } catch (err) {
      const message = accountTestErrorMessage(err)
      setAccountTests((tests) => ({ ...tests, [account.id]: { pending: true, error: message } }))
      toast.error(`「${account.name}」${message}`)
    } finally {
      testingAccountIds.current.delete(account.id)
      setAccountTests((tests) => ({ ...tests, [account.id]: { ...tests[account.id], pending: false } }))
    }
  }

  const canAddPath = playbackAddressStatus === 'ready'
  const addPathHint = playbackAddressStatus === 'missing'
    ? '请先在「STRM 设置」中填写播放地址。'
    : playbackAddressStatus === 'unavailable' ? '暂时无法读取播放地址，请打开「STRM 设置」重试。' : ''

  const updatePlaybackAddress = useCallback((address: string) => {
    setPlaybackAddressStatus(address ? 'ready' : 'missing')
  }, [])

  const openAddPathDialog = () => {
    if (!canAddPath) return
    setEditingPath(null)
    setDialog('path')
  }

  return (
    <div className="space-y-6">
      <header className="flex flex-wrap items-start justify-between gap-4">
        <div className="flex items-center gap-3">
          <div className="flex h-10 w-10 items-center justify-center rounded-xl bg-sand-300/40 text-ink-100">
            <Play size={20} />
          </div>
          <div>
            <h1 className="font-display text-3xl font-bold text-ink-600">STRM 管理</h1>
            <p className="text-sm text-ink-50">
              从网盘或本地目录生成 .strm 文件，供 Emby / Jellyfin 使用。网盘元数据可双向同步。
            </p>
          </div>
        </div>
        <button type="button" onClick={() => setDialog('settings')} className="neon-button">
          <Settings size={16} />
          STRM 设置
        </button>
      </header>

      {loading ? (
        <div className="flex justify-center py-12 text-ink-50">
          <Loader2 className="animate-spin" />
        </div>
      ) : (
        <>
          <AccountSection
            accounts={accounts}
            accountTests={accountTests}
            onAdd={() => { setEditingAccount(null); setDialog('account') }}
            onEdit115Rate={() => setDialog('115-rate')}
            onOpen115Monitor={(account) => { setEditingAccount(account); setDialog('115-monitor') }}
            onEdit={(account) => { setEditingAccount(account); setDialog('account') }}
            onFiles={(account) => { setEditingAccount(account); setDialog('files') }}
            onDelete={deleteAccount}
            onTest={testAccount}
          />

          <SyncPathSection
            paths={paths}
            actingPath={actingPath}
            canAddPath={canAddPath}
            addPathHint={addPathHint}
            onAdd={openAddPathDialog}
            onEdit={(path) => { setEditingPath(path); setDialog('path') }}
            onDelete={deletePath}
            onStart={startSync}
            onCancel={cancelSync}
          />

          <RecordSection
            snapshot={recordSnapshot}
            paths={paths}
            loading={recordsLoading}
            error={recordsError}
            onPageChange={loadRecords}
            onDeleted={() => loadRecords()}
          />
        </>
      )}

      {dialog === 'account' && (
        <StrmAccountDialog
          key={editingAccount?.id ?? 'new'}
          existing={editingAccount}
          onClose={() => setDialog(null)}
          onSaved={() => { setDialog(null); refresh().catch(() => undefined) }}
        />
      )}
      {dialog === 'files' && editingAccount && (
        <StrmAccountFilesDialog key={editingAccount.id} account={editingAccount} onClose={() => setDialog(null)} />
      )}
      {dialog === '115-rate' && <Strm115RateDialog onClose={() => setDialog(null)} />}
      {dialog === '115-monitor' && editingAccount && (
        <Strm115MonitorDialog key={editingAccount.id} account={editingAccount} onClose={() => setDialog(null)} />
      )}
      {dialog === 'settings' && (
        <StrmSettingsDialog
          onClose={() => setDialog(null)}
          onAddressChange={updatePlaybackAddress}
        />
      )}
      {dialog === 'path' && (
        <StrmSyncPathDialog
          accounts={accounts}
          existing={editingPath}
          onClose={() => setDialog(null)}
          onSaved={() => { setDialog(null); refresh().catch(() => undefined) }}
          onAddressMissing={() => updatePlaybackAddress('')}
        />
      )}
    </div>
  )
}

// ─── 网盘账号 ────────────────────────────────────────────────────────────────

function AccountSection({
  accounts,
  accountTests,
  onAdd,
  onEdit115Rate,
  onOpen115Monitor,
  onFiles,
  onEdit,
  onDelete,
  onTest,
}: {
  accounts: StrmAccount[]
  accountTests: Record<string, AccountTestState>
  onAdd: () => void
  onEdit115Rate: () => void
  onOpen115Monitor: (account: StrmAccount) => void
  onFiles: (account: StrmAccount) => void
  onEdit: (account: StrmAccount) => void
  onDelete: (account: StrmAccount) => void
  onTest: (account: StrmAccount) => void
}) {
  return (
    <section className="glass-panel space-y-3 p-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <Cloud size={18} className="text-brand-500" />
          <h2 className="font-display text-lg font-semibold text-ink-600">网盘账号</h2>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <button type="button" onClick={onEdit115Rate} className={iconButtonCls}>
            <Settings size={14} />115 接口速率
          </button>
          <button type="button" onClick={onAdd} aria-label="新建网盘账号"
            className="inline-flex items-center gap-1 text-sm font-semibold text-brand-500 hover:text-brand-600">
            <Plus size={14} />新建
          </button>
        </div>
      </div>
      {accounts.length === 0 ? (
        <p className="rounded-xl bg-gray-50 px-4 py-6 text-center text-sm text-sand-500">
          还没有网盘账号。点击「新建」添加账号（115 网盘支持二维码登录）。
        </p>
      ) : (
        <div className={cardGridCls}>
          {accounts.map((account) => {
            const testState = accountTests[account.id]
            const testing = testState?.pending ?? false
            const testError = testState?.error
            return (
              <div key={account.id} className="flex min-w-0 flex-col rounded-2xl border border-gray-100 bg-white p-4 shadow-xs">
                <div className="flex items-start justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-2.5">
                    <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-brand-50 text-brand-500">
                      <Cloud size={18} />
                    </div>
                    <div className="min-w-0 wrap-anywhere">
                      <p className="font-semibold text-ink-600">{account.name}</p>
                      <p className="text-xs text-sand-500">
                        {account.provider_label}{account.username ? ` · ${account.username}` : ''}
                      </p>
                    </div>
                  </div>
                  <span
                    className={
                      'shrink-0 rounded-full px-2 py-0.5 text-[11px] font-semibold ' +
                      (account.enabled ? 'bg-emerald-100 text-emerald-600' : 'bg-gray-200 text-gray-500')
                    }
                  >
                    {account.enabled ? '已启用' : '已停用'}
                  </span>
                </div>
                {account.provider === 'cloud115' && account.enabled && account.has_credential && (
                  <Strm115AccountDetails key={account.last_test_at ?? account.id} accountId={account.id} />
                )}
                <div className="mt-auto space-y-3 pt-3">
                  {(!account.has_credential || testing || testError || account.last_test_at) && (
                    <div className="space-y-1 text-xs text-ink-50">
                      {!account.has_credential && <p className="text-rose-500">未配置凭据</p>}
                      <div role="status" aria-live="polite" aria-atomic="true" className="wrap-anywhere">
                        {testing ? (
                          <p>正在测试连接，请稍候…</p>
                        ) : testError ? (
                          <p className="text-rose-500">测试未完成：{testError}</p>
                        ) : account.last_test_at ? (
                          <p className={account.last_test_ok ? 'text-emerald-600' : 'text-rose-500'}>
                            最近测试：{account.last_test_ok ? '正常' : account.last_test_result}
                          </p>
                        ) : null}
                      </div>
                    </div>
                  )}
                  <div className="flex flex-wrap items-center gap-1 whitespace-nowrap">
                    {(account.provider === 'cloud115' || account.provider === 'openlist') && (
                      <button type="button" disabled={!account.enabled || !account.has_credential}
                        onClick={() => onFiles(account)} className={accountButtonCls} aria-haspopup="dialog">
                        <Folder size={14} />文件管理
                      </button>
                    )}
                    {account.provider === 'cloud115' && (
                      <button type="button" onClick={() => onOpen115Monitor(account)} className={accountButtonCls} aria-haspopup="dialog">
                        <Activity size={14} />接口监控
                      </button>
                    )}
                    <div className="flex items-center gap-1">
                      <button type="button" disabled={testing} aria-busy={testing} onClick={() => onTest(account)} className={accountButtonCls}>
                        <RefreshCw size={14} className={testing ? 'animate-spin' : undefined} />
                        {testing ? '测试中…' : '测试'}
                      </button>
                      <button type="button" disabled={testing} onClick={() => onEdit(account)} className={accountButtonCls}>
                        <Pencil size={14} />
                        编辑
                      </button>
                      <button type="button" disabled={testing} onClick={() => onDelete(account)} className={`${accountButtonCls} text-rose-500`}>
                        <Trash2 size={14} />
                        删除
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            )
          })}
        </div>
      )}
    </section>
  )
}

function format115AccountSpace(formatted?: string, bytes?: number): string {
  if (formatted) return formatted.replace(/(\d)\s*([A-Za-z]+)$/, '$1 $2')
  if (bytes == null) return '—'
  return bytes === 0 ? '0 B' : formatBytes(bytes)
}

function Strm115AccountDetails({ accountId }: { accountId: string }) {
  const [info, setInfo] = useState<Strm115AccountInfo | null>()
  useEffect(() => {
    const request = new AbortController()
    strmAPI.get115AccountInfo(accountId, request.signal)
      .then((data) => { if (!request.signal.aborted) setInfo(data) })
      .catch(() => { if (!request.signal.aborted) setInfo(null) })
    return () => request.abort()
  }, [accountId])

  if (!info) {
    return (
      <p role="status" className="mt-3 text-xs text-ink-50">
        {info === undefined ? '正在读取 115 账号信息…' : '暂时无法读取 115 账号信息'}
      </p>
    )
  }
  const usedSpace = format115AccountSpace(info.used_space, info.used_bytes)
  const totalSpace = format115AccountSpace(info.total_space, info.total_bytes)
  const expiry = new Date((info.vip_expires_at ?? NaN) * 1000)
  let expiryLabel = '—'
  if (info.vip_expires_at === 0) {
    expiryLabel = '无'
  } else if (Number.isFinite(expiry.getTime())) {
    expiryLabel = expiry.toLocaleDateString('zh-CN', {
      year: 'numeric', month: '2-digit', day: '2-digit',
    })
  }
  return (
    <dl className="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-xs">
      <div className="flex items-baseline whitespace-nowrap">
        <dt className="text-ink-50">已用</dt>
        <dd className="font-medium text-ink-600">{usedSpace}/{totalSpace}</dd>
      </div>
      <div className="flex items-baseline gap-x-1.5 whitespace-nowrap">
        <dt className="text-ink-50">到期时间</dt>
        <dd className="font-medium text-ink-600">{expiryLabel}</dd>
      </div>
    </dl>
  )
}

// ─── STRM 同步目录（参考 QMediaSync 的 STRM 同步目录页） ─────────────────────

function SyncPathSection({
  paths,
  actingPath,
  canAddPath,
  addPathHint,
  onAdd,
  onEdit,
  onDelete,
  onStart,
  onCancel,
}: {
  paths: StrmSyncPath[]
  actingPath: string | null
  canAddPath: boolean
  addPathHint: string
  onAdd: () => void
  onEdit: (path: StrmSyncPath) => void
  onDelete: (path: StrmSyncPath) => void
  onStart: (path: StrmSyncPath, mode?: 'incremental' | 'full') => void
  onCancel: (path: StrmSyncPath) => void
}) {
  return (
    <section className="glass-panel space-y-3 p-5">
      <div className="flex items-center justify-between">
        <div className="flex items-center gap-2">
          <Folder size={18} className="text-brand-500" />
          <h2 className="font-display text-lg font-semibold text-ink-600">STRM 同步目录</h2>
          <span className="rounded-full bg-gray-100 px-2 py-0.5 text-[11px] text-sand-500">{paths.length}</span>
        </div>
        <button
          type="button"
          disabled={!canAddPath}
          aria-label="新建同步目录"
          aria-describedby={addPathHint ? ADD_PATH_HINT_ID : undefined}
          onClick={onAdd}
          className="inline-flex items-center gap-1 text-sm font-semibold text-brand-500 enabled:hover:text-brand-600 disabled:cursor-not-allowed disabled:opacity-50"
        >
          <Plus size={14} />新建
        </button>
      </div>
      {addPathHint && <p id={ADD_PATH_HINT_ID} className="text-xs text-ink-50">{addPathHint}</p>}
      {paths.length === 0 ? (
        <p className="rounded-xl bg-gray-50 px-4 py-6 text-center text-sm text-sand-500">
          还没有同步目录。添加后系统会把网盘 / 本地目录里的视频生成 .strm 文件到本地输出目录
        </p>
      ) : (
        <div className={cardGridCls}>
          {paths.map((path) => {
            const status = STATUS_META[path.last_sync_status] ?? { label: '状态未知', cls: STATUS_META.idle.cls }
            const running = path.last_sync_status === 'running'
            return (
              <div
                key={path.id}
                className="min-w-0 space-y-2.5 rounded-2xl border border-gray-100 bg-white p-4 shadow-xs"
              >
                <div className="space-y-2">
                  <div className="flex min-w-0 items-center gap-2.5">
                    <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-brand-50 text-brand-500">
                      <Folder size={18} />
                    </div>
                    <div className="min-w-0">
                      <div className="flex items-center gap-2">
                        <p className="min-w-0 wrap-anywhere font-semibold text-ink-600">
                          {path.name}
                          {!path.enabled && <span className="ml-2 text-xs text-gray-400">（已停用）</span>}
                        </p>
                        <span className={'shrink-0 rounded-full px-2 py-0.5 text-[11px] font-semibold ' + status.cls}>
                          {running && <Loader2 size={10} className="mr-0.5 inline animate-spin" />}
                          {status.label}
                        </span>
                      </div>
                      <p className="mt-0.5 wrap-anywhere text-xs text-sand-500">
                        {STRM_PROVIDER_LABELS[path.provider]}
                        {path.account_name ? ` · ${path.account_name}` : ''}
                        {path.enable_cron && path.cron ? ` · 定时 ${path.cron}` : ''}
                      </p>
                    </div>
                  </div>
                  <div className="flex max-w-full flex-wrap items-center gap-1.5 whitespace-nowrap">
                    {running ? (
                      <button type="button" onClick={() => onCancel(path)} className={`${iconButtonCls} text-amber-600`}>
                        <Ban size={14} />
                        取消
                      </button>
                    ) : (
                      <>
                        <button
                          type="button"
                          disabled={actingPath === path.id || !path.enabled}
                          onClick={() => onStart(path, 'incremental')}
                          className={iconButtonCls}
                          title="增量同步：基于目录缓存快速同步新增与更新文件"
                        >
                          {actingPath === path.id ? <Loader2 size={14} className="animate-spin" /> : <Play size={14} />}
                          增量同步
                        </button>
                        <button
                          type="button"
                          disabled={actingPath === path.id || !path.enabled}
                          onClick={() => onStart(path, 'full')}
                          className={iconButtonCls}
                          title="全量同步：重置目录缓存并全量比对所有文件"
                        >
                          <RefreshCw size={14} />
                          全量同步
                        </button>
                      </>
                    )}
                    <button type="button" onClick={() => onEdit(path)} className={`${iconButtonCls}`}>
                      <Pencil size={14} />
                      编辑
                    </button>
                    <button type="button" onClick={() => onDelete(path)} className={`${iconButtonCls} text-rose-500`}>
                      <Trash2 size={14} />
                      删除
                    </button>
                  </div>
                </div>
                <div className="space-y-1.5">
                  <div className="flex items-center gap-2 font-mono text-xs text-ink-50">
                    <span
                      className="min-w-0 truncate"
                      title={path.remote_display_path || path.remote_path || '（根目录）'}
                    >
                      {path.remote_display_path || path.remote_path || '（根目录）'}
                    </span>
                    <span className="shrink-0 text-sand-500">→</span>
                    <span className="min-w-0 truncate" title={path.local_path}>{path.local_path}</span>
                  </div>
                  {path.last_sync_at && (
                    <p className="text-xs text-sand-500" title="该次同步的开始时间">
                      最近同步：{formatTime(path.last_sync_at)}
                    </p>
                  )}
                  {path.last_sync_message && (
                    <p className="wrap-anywhere text-pretty text-xs text-sand-500">{path.last_sync_message}</p>
                  )}
                </div>
              </div>
            )
          })}
        </div>
      )}
    </section>
  )
}

// ─── 同步记录 ────────────────────────────────────────────────────────────────

function RecordSection({ snapshot, paths, loading, error, onPageChange, onDeleted }: {
  snapshot: StrmSyncRecordPage
  paths: StrmSyncPath[]
  loading: boolean
  error: string
  onPageChange: (page: number) => Promise<void>
  onDeleted: () => Promise<void>
}) {
  const records = snapshot.items
  const totalPages = Math.max(1, Math.ceil(snapshot.total / snapshot.page_size))
  const [deletingId, setDeletingId] = useState<string | null>(null)
  const [clearing, setClearing] = useState(false)
  const busy = loading || deletingId !== null || clearing

  const deleteRecord = async (record: StrmSyncRecord) => {
    const ok = await confirmAction({ message: '确定删除这条同步记录？', confirmText: '删除' })
    if (!ok) return
    setDeletingId(record.id)
    try {
      await strmAPI.deleteRecord(record.id)
      toast.success('已删除同步记录')
      await onDeleted()
    } catch (err) {
      toast.error(apiErrorMessage(err))
    } finally {
      setDeletingId(null)
    }
  }

  const clearRecords = async () => {
    const ok = await confirmAction({ message: '确定清空全部同步记录？此操作不可恢复。', confirmText: '清空' })
    if (!ok) return
    setClearing(true)
    try {
      const res = await strmAPI.clearRecords()
      toast.success(`已清空 ${res.deleted} 条同步记录`)
      await onDeleted()
    } catch (err) {
      toast.error(apiErrorMessage(err))
    } finally {
      setClearing(false)
    }
  }

  return (
    <section className="glass-panel space-y-3 p-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex items-center gap-2">
          <History size={18} className="text-brand-500" />
          <h2 className="font-display text-lg font-semibold text-ink-600">同步记录</h2>
          <span className="rounded-full bg-gray-100 px-2 py-0.5 text-[11px] text-sand-500">{snapshot.total}</span>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Link to="/strm/downloads" className={iconButtonCls}><Download size={14} />下载队列</Link>
          <Link to="/strm/uploads" className={iconButtonCls}><Upload size={14} />上传队列</Link>
          {snapshot.total > 0 && (
            <button type="button" onClick={clearRecords} disabled={busy} className={iconButtonCls}>
              <Trash2 size={14} />清空
            </button>
          )}
        </div>
      </div>
      {error && (
        <p role="alert" className="flex items-center gap-3 text-sm text-rose-500">
          同步记录加载失败：{error}
          <button type="button" disabled={busy} onClick={onDeleted} className="text-ink-100 underline disabled:opacity-40">重试</button>
        </p>
      )}
      {records.length === 0 && !error ? (
        <p className="rounded-xl bg-gray-50 px-4 py-6 text-center text-sm text-sand-500">还没有同步记录</p>
      ) : records.length > 0 && (
        <div className="table-scroll" aria-busy={loading}>
          <table className="min-w-[1120px] w-full text-left text-sm">
            <thead className="border-b border-gray-200 text-xs uppercase tracking-wider text-sand-500">
              <tr>
                <th className="px-3 py-2">时间</th>
                <th className="px-3 py-2">同步目录</th>
                <th className="px-3 py-2">类型</th>
                <th className="px-3 py-2">状态</th>
                <th className="px-3 py-2 text-right">扫描文件</th>
                <th className="px-3 py-2 text-right">新增/更新</th>
                <th className="px-3 py-2 text-right">跳过</th>
                <th className="px-3 py-2 text-right">下载元数据</th>
                <th className="px-3 py-2 text-right">上传元数据</th>
                <th className="px-3 py-2 text-right">清理</th>
                <th className="px-3 py-2">说明</th>
                <th className="px-3 py-2"></th>
              </tr>
            </thead>
            <tbody>
              {records.map((record) => {
                const meta = RECORD_STATUS_META[record.status] ?? RECORD_STATUS_META.pending
                const isFull = record.sync_type === 'full'
                const syncPath = paths.find((path) => path.id === record.sync_path_id)
                const directory = syncPath?.name.trim() || syncPath?.remote_display_path?.trim() || syncPath?.remote_path || '—'
                return (
                  <tr key={record.id} className="border-t border-gray-100">
                    <td className="whitespace-nowrap px-3 py-2 text-xs text-ink-50">
                      {formatTime(record.started_at ?? record.created_at)}
                    </td>
                    <td className="px-3 py-2 text-ink-100">
                      <span className="block max-w-40 truncate" title={directory}>{directory}</span>
                    </td>
                    <td className="px-3 py-2">
                      <span className={`rounded-full px-2 py-0.5 text-[11px] font-medium ${isFull ? 'bg-amber-50 text-amber-600 border border-amber-200' : 'bg-brand-50 text-brand-600 border border-brand-200'}`}>
                        {isFull ? '全量' : '增量'}
                      </span>
                    </td>
                    <td className="px-3 py-2">
                      <span className={'rounded-full px-2 py-0.5 text-[11px] font-semibold ' + meta.cls}>
                        {meta.label}
                      </span>
                    </td>
                    <td className="px-3 py-2 text-right">{record.total}</td>
                    <td className="px-3 py-2 text-right text-brand-500">{record.new_strm}</td>
                    <td className="px-3 py-2 text-right text-gray-500">{record.skipped}</td>
                    <td className="px-3 py-2 text-right">{record.new_meta}</td>
                    <td className="px-3 py-2 text-right">{record.uploaded ?? 0}</td>
                    <td className="px-3 py-2 text-right">{record.pruned}</td>
                    <td className="max-w-[260px] truncate px-3 py-2 text-xs text-sand-500">{record.message}</td>
                    <td className="px-3 py-2 text-right">
                      <button
                        type="button"
                        onClick={() => deleteRecord(record)}
                        disabled={busy}
                        title="删除记录"
                        className="rounded-md p-1 text-sand-400 transition hover:bg-rose-50 hover:text-rose-500 disabled:opacity-40"
                      >
                        <Trash2 size={15} />
                      </button>
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}
      {snapshot.total > 0 && (
        <nav aria-label="同步记录分页" className="flex flex-wrap items-center justify-between gap-3 border-t border-gray-200 pt-3">
          <span className="text-xs tabular-nums text-sand-500">第 {snapshot.page} / {totalPages} 页</span>
          <div className="flex items-center gap-2">
            <button type="button" disabled={busy || snapshot.page <= 1} onClick={() => onPageChange(snapshot.page - 1)} className="min-h-11 rounded-lg border border-gray-200 px-3 text-sm text-ink-100 transition hover:bg-gray-50 disabled:opacity-40">上一页</button>
            <button type="button" disabled={busy || snapshot.page >= totalPages} onClick={() => onPageChange(snapshot.page + 1)} className="min-h-11 rounded-lg border border-gray-200 px-3 text-sm text-ink-100 transition hover:bg-gray-50 disabled:opacity-40">下一页</button>
          </div>
        </nav>
      )}
    </section>
  )
}

export function formatTime(value?: string | null): string {
  if (!value) return '-'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '-'
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${date.getMonth() + 1}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

export function apiErrorMessage(err: unknown): string {
  const msg = (err as { response?: { data?: { error?: string } } })?.response?.data?.error
  return msg ?? '操作失败'
}

function accountTestErrorMessage(err: unknown): string {
  if (isAxiosError<{ error?: string }>(err)) {
    if (err.response?.data?.error) return err.response.data.error
    if (err.code === 'ECONNABORTED' || err.code === 'ETIMEDOUT') {
      return '等待测试结果超时，请检查网盘服务地址、端口和容器网络后重试'
    }
    if (!err.response) return '无法连接 Nook 服务，请检查网络后重试'
  }
  return '连接测试未完成，请稍后重试'
}

export function formatBytes(size: number): string {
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

// 队列概览小组件（下载队列 / 上传队列页顶部统计）
export function QueueStatPill({ icon: Icon, label, value }: { icon: typeof Download; label: string; value: number }) {
  return (
    <div className="flex items-center gap-2 rounded-xl border border-gray-100 bg-white px-3 py-2 shadow-xs">
      <Icon size={16} className="text-brand-500" />
      <span className="text-xs text-sand-500">{label}</span>
      <span className="font-display text-lg font-bold text-ink-600">{value}</span>
    </div>
  )
}

// 队列状态徽章
export function taskStatusMeta(status: string): { label: string; cls: string } {
  switch (status) {
    case 'pending':
      return { label: '排队中', cls: 'bg-gray-100 text-gray-500' }
    case 'running':
      return { label: '进行中', cls: 'bg-brand-100 text-brand-600' }
    case 'done':
      return { label: '已完成', cls: 'bg-emerald-100 text-emerald-600' }
    case 'failed':
      return { label: '失败', cls: 'bg-rose-100 text-rose-600' }
    case 'canceled':
      return { label: '已取消', cls: 'bg-amber-100 text-amber-600' }
    default:
      return { label: status, cls: 'bg-gray-100 text-gray-500' }
  }
}

// 供下载/上传队列页复用
export { Upload as UploadIcon }
