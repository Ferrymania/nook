import { FormEvent, useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Loader2, Save, ShieldCheck } from 'lucide-react'
import toast from 'react-hot-toast'

import { adminAPI } from '../api/admin'
import type { Setting } from '../types'
import { APIConfigsPanel } from '../components/APIConfigsPanel'
import { SettingsSection, SettingsSwitch } from '../components/SettingsSection'
import { antiShareFields, antiShareToggle } from './settingsGroupDeviceNotify'
import { AboutSettingsPanel } from './AboutSettingsPanel'
import { GeneralSettingsPanel } from './GeneralSettingsPanel'
import { SettingRow, type SettingDef } from './SettingsRow'
import { TelegramNotifyPanel } from './TelegramNotifyPanel'
import { ALL_KEYS, GROUPS } from './settingsGroups'

export function SettingsPage() {
  const [searchParams] = useSearchParams()
  const groupParam = searchParams.get('group')
  const queryGroup = GROUPS.find((g) => g.key === (groupParam === 'database' ? 'about' : groupParam))?.key
  const [activeGroup, setActiveGroup] = useState(queryGroup ?? GROUPS[0].key)
  const [values, setValues] = useState<Record<string, string>>({})
  const [savedValues, setSavedValues] = useState<Record<string, string>>({})
  const latestValues = useRef<Record<string, string>>({})
  const [dirty, setDirty] = useState<Set<string>>(new Set())
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [toolsStatusRevision, setToolsStatusRevision] = useState(0)
  const [toolsBusy, setToolsBusy] = useState(false)
  const visibleDirtyCount = dirty.size - (dirty.has('playback.direct_only') && dirty.has('transcode.enabled') ? 1 : 0)
  const antiShareEnabled = ['true', '1', 'on'].includes(values[antiShareToggle.key] ?? '')
  const httpsEnabled = ['true', '1', 'on'].includes(values['https.enabled'] ?? '')

  useEffect(() => {
    if (queryGroup) setActiveGroup(queryGroup)
  }, [queryGroup, searchParams])

  const refresh = async () => {
    setLoading(true)
    try {
      const all = await adminAPI.listSettings()
      const idx: Record<string, string> = {}
      for (const s of all as Setting[]) {
        if (ALL_KEYS.has(s.key)) idx[s.key] = s.value
      }
      setValues(idx)
      latestValues.current = idx
      setSavedValues(idx)
      setDirty(new Set())
    } finally {
      setLoading(false)
    }
  }

  useEffect(() => {
    refresh().catch(() => undefined)
  }, [])

  const onChange = useCallback((key: string, value: string) => {
    latestValues.current = { ...latestValues.current, [key]: value }
    setValues((v) => ({ ...v, [key]: value }))
    setDirty((d) => {
      const next = new Set(d)
      if ((key === 'ffmpeg.path' || key === 'ffprobe.path') && value === (savedValues[key] ?? '')) next.delete(key)
      else next.add(key)
      return next
    })
  }, [savedValues])

  const onSave = async (e: FormEvent) => {
    e.preventDefault()
    if (dirty.size === 0 || toolsBusy || saving) return

    const wantHTTPS = httpsEnabled
    // 证书/私钥任一来源可用即可：路径优先，其次粘贴的内容。
    const materialOK = (content?: string, path?: string) =>
      Boolean((path ?? '').trim() || (content ?? '').trim())
    if (wantHTTPS && !(materialOK(values['https.cert'], values['https.cert_path']) &&
                       materialOK(values['https.key'], values['https.key_path']))) {
      toast.error('启用 HTTPS 前请先填写 SSL 证书和私钥（内容或路径任选其一）')
      return
    }

    setSaving(true)
    try {
      // 先保存参数，避免在上限保存失败时启用防共享。
      const rank = (k: string) => {
        if (k === antiShareToggle.key) return antiShareEnabled ? 2 : 0
        if (k === 'https.enabled') return 2
        if (['https.cert', 'https.key', 'https.cert_path', 'https.key_path'].includes(k)) return 0
        return 1
      }
      const orderedKeys = [...dirty].sort((a, b) => rank(a) - rank(b))

      const failures: string[] = []
      let toolPathSaved = false
      for (const key of orderedKeys) {
        if (failures.length > 0 && key === antiShareToggle.key && antiShareEnabled) continue
        try {
          await adminAPI.updateSetting(key, values[key] ?? '')
          setSavedValues((saved) => ({ ...saved, [key]: values[key] ?? '' }))
          setDirty((current) => {
            if ((latestValues.current[key] ?? '') !== (values[key] ?? '')) return current
            const next = new Set(current)
            next.delete(key)
            return next
          })
          if (key === 'ffmpeg.path' || key === 'ffprobe.path') toolPathSaved = true
        } catch (err) {
          failures.push(
            (err as { response?: { data?: { error?: string } } })?.response?.data?.error ??
              `保存 ${key} 失败`,
          )
        }
      }
      if (toolPathSaved) setToolsStatusRevision((revision) => revision + 1)
      if (failures.length > 0) {
        toast.error(failures[0])
        return
      }

      toast.success(`已保存 ${visibleDirtyCount} 项配置`)

      // 切换 HTTPS 后（或关闭 HTTPS 后）连接会短暂中断，自动跳转到对应协议地址。
      const currentIsHTTPS = window.location.protocol === 'https:'
      const targetProto = wantHTTPS ? 'https:' : 'http:'
      if (wantHTTPS !== currentIsHTTPS) {
        toast(wantHTTPS ? '正在切换到 HTTPS 访问…' : '正在切换回 HTTP 访问…')
        window.setTimeout(() => {
          const url =
            targetProto +
            '//' +
            window.location.host +
            window.location.pathname +
            window.location.search
          window.location.replace(url)
        }, 800)
      }
    } finally {
      setSaving(false)
    }
  }

  const group = GROUPS.find((g) => g.key === activeGroup)!
  const renderSetting = (it: SettingDef) => (
    <SettingRow
      key={it.key}
      def={it}
      value={values[it.key] ?? it.defaultValue ?? ''}
      onChange={(v) => onChange(it.key, v)}
      layout={group.key === 'device-notify' && !it.key.startsWith('telegram.') ? 'inline' : 'horizontal'}
      showKey={group.key !== 'device-notify'}
      align={group.key === 'device-notify' && it.type !== 'toggle' ? 'center' : 'start'}
    />
  )
  const saveControls = (
    <div className={group.key === 'general' ? 'settings-save' : 'flex items-center justify-between pt-2'}>
      <span className="text-xs text-(--app-muted)" role="status">
        {dirty.size > 0 ? `有 ${visibleDirtyCount} 项未保存` : ''}
      </span>
      <button type="submit" disabled={saving || toolsBusy || dirty.size === 0}
        className={group.key === 'general' ? 'btn-primary disabled:opacity-50' : 'neon-button disabled:opacity-50'}>
        {saving ? <Loader2 size={16} className="animate-spin" /> : <Save size={16} />}
        {group.key === 'general' ? '保存更改' : '保存'}
      </button>
    </div>
  )

  return (
    <div className="nook-settings space-y-6">
      <div className="nook-page-header flex items-center gap-3">
        <div>
          <h1 className="font-display text-3xl font-bold text-ink-600">系统设置</h1>
        </div>
      </div>

      <div className="nook-settings-tabs flex gap-2 overflow-x-auto border-b border-(--app-border)">
        {GROUPS.map((g) => (
          <button
            key={g.key}
            onClick={() => setActiveGroup(g.key)}
            className={
              'border-b-2 px-4 py-2 text-sm whitespace-nowrap transition ' +
              (activeGroup === g.key
                ? 'border-(--app-text) text-(--app-text)'
                : 'border-transparent text-(--app-muted) hover:text-(--app-text)')
            }
          >
            {g.label}
          </button>
        ))}
      </div>

      {loading && (
        <div className="flex justify-center py-12 text-ink-50">
          <Loader2 className="animate-spin" />
        </div>
      )}

      {!loading && (
        <div className="space-y-4">
          {group.key === 'api-configs' && <APIConfigsPanel />}
          {group.key === 'about' && <AboutSettingsPanel />}
          {group.key !== 'library' && group.items.length > 0 && (
            <form onSubmit={onSave} className={group.key === 'general' ? 'general-settings space-y-4' : 'space-y-4'}>
              {group.key === 'general' ? (
                <>
                  <GeneralSettingsPanel
                    values={values}
                    savedValues={savedValues}
                    dirty={dirty}
                    saving={saving}
                    statusRevision={toolsStatusRevision}
                    onChange={onChange}
                    onBusyChange={setToolsBusy}
                  />
                  {saveControls}
                </>
              ) : group.key === 'device-notify' ? (
                <>
                  <div className="glass-panel space-y-4">
                    {group.items.filter((it) => it.key.startsWith('telegram.')).map(renderSetting)}
                    <div className="md:pl-72">
                      <TelegramNotifyPanel disabled={saving || [...dirty].some((key) => key.startsWith('telegram.'))} />
                    </div>
                  </div>
                  <div className="general-settings">
                    <SettingsSection title={antiShareToggle.label} icon={ShieldCheck}
                      description={antiShareEnabled ? undefined : antiShareToggle.hint}
                      actions={<SettingsSwitch label={antiShareToggle.label} checked={antiShareEnabled} disabled={saving}
                        onChange={(checked) => onChange(antiShareToggle.key, String(checked))} />}>
                      {antiShareEnabled && (
                        <div className="ml-2 space-y-4 border-l-2 border-(--app-border) pl-3 sm:pl-5">
                          {antiShareFields.map(renderSetting)}
                        </div>
                      )}
                    </SettingsSection>
                  </div>
                  {saveControls}
                </>
              ) : (
                <div className="glass-panel space-y-4">
                  {group.description && <p className="text-xs text-sand-500">{group.description}</p>}
                  {group.items.map((it) => (
                    (!it.key.startsWith('https.') || it.key === 'https.enabled' || httpsEnabled) && (
                      renderSetting(it)
                    )
                  ))}
                  {saveControls}
                </div>
              )}
            </form>
          )}
        </div>
      )}
    </div>
  )
}
