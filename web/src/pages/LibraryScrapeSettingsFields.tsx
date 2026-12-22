import { ArrowDown, ArrowUp, ShieldAlert } from 'lucide-react'
import type { LibraryScrapeSettingsView } from '../api/library'

const API_SETTINGS_URL = '/settings?group=api-configs'
const PROBE_WARNING = '新文件入库时会在后台探测，即使已有 NFO 或关闭自动刮削也会执行。默认关闭，不影响手动探测和播放时补齐。'

export function LibraryScrapeSettingsFields({ data, onChange, onConfigure }: {
  data: LibraryScrapeSettingsView
  onChange: (value: LibraryScrapeSettingsView) => void
  onConfigure?: () => void
}) {
  const updateSettings = (patch: Partial<LibraryScrapeSettingsView['settings']>) => onChange({ ...data, settings: { ...data.settings, ...patch } })
  const available = new Map(data.providers.filter(p => p.available && p.id !== 'fanart').map(p => [p.id, p]))
  const fanartAvailable = data.providers.some(p => p.id === 'fanart' && p.available)
  const selectedAvailable = data.settings.providers.filter(id => available.has(id))
  const sourceOrder = [...selectedAvailable, ...[...available.keys()].filter(id => !selectedAvailable.includes(id))]
  const moveSource = (id: string, direction: number) => {
    const visibleIndex = selectedAvailable.indexOf(id)
    const neighbor = selectedAvailable[visibleIndex + direction]
    if (visibleIndex < 0 || !neighbor) return
    const selected = [...data.settings.providers]
    const index = selected.indexOf(id), other = selected.indexOf(neighbor)
    ;[selected[index], selected[other]] = [selected[other], selected[index]]
    updateSettings({ providers: selected })
  }
  const configureLink = <a href={API_SETTINGS_URL} className="shrink-0 text-xs text-(--app-brand-text) hover:underline" onClick={onConfigure}>去配置</a>
  return <div className="space-y-5">
            <div className="divide-y divide-(--app-border) overflow-hidden rounded-2xl border border-(--app-border)">
              <ScrapeSwitch label="优先读取本地 NFO" description="扫描时先读取本地资料。关闭后跳过 NFO，保留库中已有资料。" checked={data.settings.prefer_nfo ?? true} onChange={value => updateSettings({ prefer_nfo: value })} />
              <ScrapeSwitch label="扫描后自动刮削" description="自动为新发现或尚未匹配的影片获取资料。" checked={data.settings.auto_on_scan} onChange={value => updateSettings({ auto_on_scan: value })} />
              <ScrapeSwitch
                label="自动补全缺失的元数据"
                description={data.settings.auto_on_scan ? '扫描时也检查已匹配的影片和分集，保留已有资料，只填写缺失项。' : '开启「扫描后自动刮削」后可用。'}
                disabled={!data.settings.auto_on_scan}
                checked={data.settings.auto_fill_missing ?? true}
                onChange={value => updateSettings({ auto_fill_missing: value })}
              />
              <ScrapeSwitch label="获取每集图片" description="用于本库自动刮削和整库刮削。关闭后仍可获取分集标题、简介和评分。" checked={data.settings.episode_images ?? data.episode_images} onChange={value => updateSettings({ episode_images: value })} />
            </div>
            <div className="divide-y divide-(--app-border) overflow-hidden rounded-2xl border border-(--app-border)">
              <ScrapeSwitch label="入库和刮削时自动探测媒体轨" description="新文件即使已有 NFO，也会独立探测。大量探测网盘文件可能触发限流或风控。" title={PROBE_WARNING} warning checked={data.auto_probe} onChange={value => onChange({ ...data, auto_probe: value })} />
              <ScrapeSwitch label="播放时补齐媒体轨信息" description="开始播放后，在后台探测缺少的音视频轨道和字幕信息。结果会在下次打开详情时显示。" checked={data.settings.probe_on_playback ?? true} onChange={value => updateSettings({ probe_on_playback: value })} />
            </div>
            <section>
              <h3 className="mb-2 text-sm font-semibold">片头／片尾时间点</h3>
              <div className="overflow-hidden rounded-2xl border border-(--app-border)">
                <ScrapeSwitch label="后台预取时间点" description="仅对当前媒体库生效。每 6 小时向 TheIntroDB 查询片头、片尾起止时间并保存到数据库。" checked={data.settings.segment_prewarm_enabled} onChange={value => updateSettings({ segment_prewarm_enabled: value })} />
              </div>
              <p className="mt-2 text-[11px] leading-relaxed text-(--app-muted)">默认关闭。关闭后，播放器仍可在播放时按需获取时间点。查询不读取视频文件，无需 API Key。</p>
            </section>
            <section>
              <div className="mb-2 flex items-center justify-between gap-3">
                <h3 className="text-sm font-semibold">刮削源与优先级</h3>
                {sourceOrder.length > 0 && configureLink}
              </div>
              {sourceOrder.length === 0 ? (
                <div className="flex items-center justify-between gap-3 rounded-2xl border border-(--app-border) px-3 py-3">
                  <p role="status" className="text-xs text-(--app-muted)">暂无可用的元数据刮削源。</p>
                  {configureLink}
                </div>
              ) : <div className="divide-y divide-(--app-border) overflow-hidden rounded-2xl border border-(--app-border)">
                {sourceOrder.map(id => {
                  const provider = available.get(id)
                  if (!provider) return null
                  const index = selectedAvailable.indexOf(id)
                  const checked = index >= 0
                  return <div key={id} className="flex items-center gap-2 px-3 py-2">
                    <span className="w-3 text-[11px] text-(--app-muted)">{checked ? index + 1 : '–'}</span>
                    <label className="flex min-w-0 flex-1 items-center gap-2 text-xs">
                      <input type="checkbox" checked={checked} onChange={event => updateSettings({ providers: event.target.checked ? [...data.settings.providers, id] : data.settings.providers.filter(p => p !== id) })} className="accent-primary-500" />
                      <span>{provider.name}</span>
                    </label>
                    <button type="button" aria-label={`上移 ${provider.name}`} disabled={index <= 0} onClick={() => moveSource(id, -1)} className="p-1 text-(--app-muted) disabled:opacity-25"><ArrowUp size={13} /></button>
                    <button type="button" aria-label={`下移 ${provider.name}`} disabled={!checked || index === selectedAvailable.length - 1} onClick={() => moveSource(id, 1)} className="p-1 text-(--app-muted) disabled:opacity-25"><ArrowDown size={13} /></button>
                  </div>
                })}
              </div>}
              {sourceOrder.length > 0 && selectedAvailable.length === 0 && (
                <p role="status" className="mt-2 text-xs text-amber-600">请选择至少一个元数据刮削源。</p>
              )}
            </section>
            {fanartAvailable && <section>
              <h3 className="mb-2 text-sm font-semibold">图片来源</h3>
              <div className="overflow-hidden rounded-2xl border border-(--app-border)">
                <ScrapeSwitch label="优先使用 Fanart.tv 图片" description="匹配成功后，查到的海报和背景图会替换本次刮削结果中的对应图片。" checked={data.settings.providers.includes('fanart')} onChange={enabled => updateSettings({ providers: enabled ? [...data.settings.providers, 'fanart'] : data.settings.providers.filter(id => id !== 'fanart') })} />
              </div>
            </section>}
            <div className="grid items-end gap-2 sm:grid-cols-[190px_1fr] sm:gap-4">
              <label className="space-y-1.5 text-xs text-(--app-subtle)">TMDb 元数据语言<select value={data.settings.language} onChange={event => updateSettings({ language: event.target.value })} className="input-base w-full py-2.5! text-xs!"><option value="zh-CN">简体中文（zh-CN）</option><option value="zh-TW">繁体中文（zh-TW）</option><option value="en-US">English（en-US）</option><option value="ja-JP">日本語（ja-JP）</option></select></label>
              <p className="pb-1 text-[11px] leading-relaxed text-(--app-muted)">用于 TMDb 标题、简介和剧集资料；<br className="hidden sm:block" />其他来源使用其提供的语言。</p>
            </div>
            <section><h3 className="mb-2 text-sm font-semibold">刮削任务间隔</h3><div className="grid grid-cols-2 gap-3">
              <label className="space-y-1.5 text-xs text-(--app-subtle)">最小间隔（毫秒）<input type="number" required min={0} max={300000} value={data.settings.delay_min_ms} onChange={event => updateSettings({ delay_min_ms: Number(event.target.value) })} className="input-base w-full py-2.5! text-xs!" /></label>
              <label className="space-y-1.5 text-xs text-(--app-subtle)">最大间隔（毫秒）<input type="number" required min={data.settings.delay_min_ms} max={300000} value={data.settings.delay_max_ms} onChange={event => updateSettings({ delay_max_ms: Number(event.target.value) })} className="input-base w-full py-2.5! text-xs!" /></label>
            </div><p className="mt-2 text-[11px] text-(--app-muted)">两次媒体刮削开始之间随机等待 {data.settings.delay_min_ms}–{data.settings.delay_max_ms} 毫秒，手动与自动刮削共用。</p></section>
  </div>
}

function ScrapeSwitch({ label, description, checked, onChange, title, warning, disabled = false }: {
  label: string; description: string; checked: boolean; onChange: (checked: boolean) => void; title?: string; warning?: boolean; disabled?: boolean
}) {
  return <div className="flex items-center justify-between gap-4 px-4 py-3 has-disabled:opacity-50" title={title}>
    <div><p className="text-xs font-semibold">{label}</p><p className={`mt-1 flex items-center gap-1 text-[11px] leading-relaxed ${warning ? 'text-amber-600' : 'text-(--app-muted)'}`}>{warning && <ShieldAlert size={12} className="shrink-0" />}{description}</p></div>
    <button type="button" role="switch" disabled={disabled} aria-checked={checked} aria-label={label} onClick={() => onChange(!checked)} className={`flex h-5 w-9 shrink-0 items-center rounded-full p-0.5 transition-colors disabled:cursor-not-allowed disabled:grayscale ${checked ? 'bg-primary-500' : 'bg-sand-300/70'}`}><span className={`h-4 w-4 rounded-full bg-white shadow-xs transition-transform ${checked ? 'translate-x-4' : ''}`} /></button>
  </div>
}
