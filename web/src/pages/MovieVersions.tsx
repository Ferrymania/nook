import { useEffect, useId, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Captions, Check, ChevronRight, X } from 'lucide-react'
import { useLocation, useNavigate } from 'react-router-dom'

import { subtitlesAPI } from '../api/subtitles'
import type { Media } from '../types'
import { externalSubtitleLabel, movieVersionInfo, movieVersions } from '../utils/movieVersionInfo'

type VersionInfo = ReturnType<typeof movieVersionInfo>

export function MovieVersions({ media, isAdmin }: { media: Media; isAdmin: boolean }) {
  const [open, setOpen] = useState(false)
  const location = useLocation()
  const navigate = useNavigate()
  const versions = movieVersions(media)
  const current = movieVersionInfo(media)
  const external = useExternalSubtitles(media.id)
  const multiple = versions.length > 1
  const badges = [current.quality, current.range, current.codec, current.audioBadge].filter(Boolean)
  const file = [current.part, current.container, current.size].filter(Boolean).join(' · ')
  const bar = <>
    {badges.length > 0 && (
      <span className="flex flex-wrap gap-1.5">
        {badges.map((value, index) => (
          <span key={index} className={`rounded-md border px-1.5 py-0.5 text-[11px] font-semibold @xl:text-xs ${
            value === current.range ? 'border-(--app-brand-border) bg-(--app-brand-soft) text-(--app-brand-text)'
              : value === current.quality ? 'border-(--app-subtle)' : 'border-(--app-border) text-(--app-subtle)'
          }`}>{value}</span>
        ))}
      </span>
    )}
    {(file || current.group) && (
      <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-(--app-muted) @xl:text-sm">
        {current.group && <strong className="font-semibold text-(--app-text)">{current.group}</strong>}
        {file}
      </span>
    )}
  </>

  function select(id: string) {
    setOpen(false)
    if (id !== media.id) {
      // Keep browser Back pointed at the original list. Reload the selected file's
      // complete metadata so that play, favourite and admin actions share its ID.
      navigate({ pathname: `/media/${encodeURIComponent(id)}`, search: location.search }, {
        replace: true, state: location.state,
      })
    }
  }

  return (
    <section aria-label="播放版本" className="space-y-4">
      {multiple ? (
        <button type="button" aria-haspopup="dialog" onClick={() => setOpen(true)}
          className="flex min-h-15 w-full flex-wrap items-center gap-x-4 gap-y-2 rounded-xl border border-(--app-border) bg-(--app-panel-elevated) p-3 text-left transition-colors hover:border-(--app-brand-border) @xl:px-4">
          {badges.length || file || current.group ? bar : <span className="text-sm">版本 {versions.indexOf(media) + 1}</span>}
          <span className="ml-auto inline-flex shrink-0 items-center gap-1.5 text-xs font-medium text-(--app-subtle) @xl:text-sm">
            切换版本
            <span className="rounded-full bg-(--app-panel) px-1.5 py-0.5 text-xs">{versions.length}</span>
            <ChevronRight size={15} aria-hidden="true" />
          </span>
        </button>
      ) : (badges.length > 0 || file || current.group) && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-(--app-border) pt-5">{bar}</div>
      )}
      <VersionDetails info={current} external={external} isAdmin={isAdmin} />
      {open && <VersionPicker versions={versions} currentID={media.id} external={external} onClose={() => setOpen(false)} onSelect={select} />}
    </section>
  )
}

function useExternalSubtitles(mediaID: string) {
  const [labels, setLabels] = useState<Record<string, string>>({})
  useEffect(() => {
    if (!mediaID || labels[mediaID] !== undefined) return
    // Only inspect the selected file's sidecars. Never start a probe or resolve a cloud URL here.
    let ignore = false
    subtitlesAPI.list(mediaID).then(tracks => {
      if (!ignore) setLabels(prev => ({ ...prev, [mediaID]: externalSubtitleLabel(tracks) }))
    }).catch(() => undefined)
    return () => { ignore = true }
  }, [mediaID, labels])
  return labels[mediaID] || ''
}

function VersionDetails({ info, external, isAdmin }: { info: VersionInfo; external: string; isAdmin: boolean }) {
  const rows = [
    ['视频', [info.frameRate, info.bitrate, info.depth && `${info.depth} bit`].filter(Boolean).join(' · ')],
    ['音频', info.audio],
    ['来源', info.source],
    ['字幕', [info.subtitles, external && `外挂 ${external}`].filter(Boolean).join(' · ')],
    ['路径', isAdmin ? info.localPath : ''],
  ].filter(([, value]) => value)
  if (!rows.length) return null
  return (
    <dl aria-label="当前版本参数" className="grid gap-x-6 gap-y-2 text-xs text-(--app-subtle) @xl:grid-cols-2 @xl:text-[13px]">
      {rows.map(([label, value]) => (
        <div key={label} className={`flex min-w-0 gap-3 ${label === '路径' ? 'col-span-full text-xs' : ''}`}>
          <dt className="shrink-0 text-(--app-muted)">{label}</dt>
          <dd className="select-text wrap-anywhere">{value}</dd>
        </div>
      ))}
    </dl>
  )
}

function VersionPicker({ versions, currentID, external, onClose, onSelect }: {
  versions: Media[]
  currentID: string
  external: string
  onClose: () => void
  onSelect: (id: string) => void
}) {
  const [pending, setPending] = useState(currentID)
  const dialog = useRef<HTMLDialogElement>(null)
  const titleID = useId()
  const choices = versions.map(movieVersionInfo)
  const hasSubtitles = choices.some(info => info.subtitles)
  const otherSubtitles = useExternalSubtitles(pending === currentID ? '' : pending)
  const sidecars = pending === currentID ? external : otherSubtitles
  useEffect(() => {
    const el = dialog.current!
    const previous = document.activeElement as HTMLElement | null
    const overflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    el.showModal()
    el.querySelector<HTMLInputElement>('input:checked')?.focus()
    return () => {
      el.close()
      document.body.style.overflow = overflow
      previous?.focus()
    }
  }, [])

  return createPortal(
    <dialog ref={dialog} aria-labelledby={titleID} onCancel={onClose}
      onClick={event => { if (event.target === event.currentTarget) onClose() }}
      className="m-auto mb-0 max-h-[90dvh] w-full max-w-2xl overflow-hidden rounded-t-3xl bg-(--app-panel-elevated) p-0 text-(--app-text) shadow-xl backdrop:bg-black/45 sm:mb-auto sm:w-[94%] sm:rounded-2xl">
      <div className="flex max-h-[90dvh] flex-col px-3 pt-3 pb-[max(1rem,env(safe-area-inset-bottom))] sm:px-5">
        <header className="mb-2 flex shrink-0 items-center gap-3 px-1">
          <h2 id={titleID} className="text-lg font-semibold">选择播放版本</h2>
          <span className="text-sm text-(--app-muted)">共 {versions.length} 个</span>
          <button type="button" className="btn-ghost ml-auto size-11 p-0" onClick={onClose} aria-label="关闭版本选择"><X size={18} /></button>
        </header>
        <div className="min-h-0 overflow-y-auto overscroll-contain">
          <div className="nook-version-columns sticky top-0 z-10 hidden bg-(--app-panel-elevated) px-3 py-2 text-xs text-(--app-muted) sm:grid">
            <span>画质 / 来源</span><span>编码 / 格式</span><span>{hasSubtitles ? '字幕' : '音频'}</span><span className="text-right">文件大小</span>
          </div>
          {versions.map((version, index) => {
            const info = choices[index]
            const quality = [info.quality, info.range].filter(Boolean).join(' · ')
            const format = [info.codec, info.depth && `${info.depth} bit`, info.container].filter(Boolean).join(' · ')
            const source = [info.part, info.group || info.source].filter(Boolean).join(' · ')
            const track = hasSubtitles ? info.subtitles : [info.audio, info.audioBadge].filter(Boolean).join(' · ')
            return (
              <label key={version.id} className="nook-version-columns grid min-h-16 cursor-pointer items-center rounded-xl border border-transparent px-2 py-2 text-sm hover:bg-(--app-hover) has-checked:border-(--app-brand-border) has-checked:bg-(--app-brand-soft) has-focus-visible:ring-2 has-focus-visible:ring-(--app-brand-text) has-focus-visible:ring-inset sm:px-3">
                <span className="min-w-0 wrap-anywhere">
                  <strong className="font-semibold">{quality || `版本 ${index + 1}`}</strong>
                  {currentID === version.id && <span className="ml-2 text-xs text-(--app-brand-text)">当前</span>}
                  <span className="block text-xs text-(--app-muted)">
                    <span className="sm:hidden">{format}{format && source && ' · '}</span>{source}
                  </span>
                </span>
                <span className="hidden wrap-anywhere sm:block">{format || '—'}</span>
                <span className="hidden wrap-anywhere sm:block">{track || '—'}</span>
                <span className="text-right text-xs wrap-anywhere tabular-nums sm:text-sm">{info.size || '—'}
                  {track && <span className="block text-(--app-muted) sm:hidden">{track}</span>}
                </span>
                <input type="radio" name="movie-version" value={version.id} checked={version.id === pending}
                  className="size-4 accent-(--app-brand-text)" onChange={() => setPending(version.id)} />
              </label>
            )
          })}
        </div>
        <footer className="mt-3 flex shrink-0 flex-col justify-end gap-3 border-t border-(--app-border) pt-3 sm:flex-row sm:items-center">
          {sidecars && (
            <span className="mr-auto flex min-w-0 items-center gap-2 text-xs text-(--app-subtle)" aria-live="polite">
              <Captions size={16} className="shrink-0" aria-hidden="true" />
              <span className="truncate" title={sidecars}>外挂字幕 · {sidecars}</span>
            </span>
          )}
          <div className="flex shrink-0 gap-2">
            <button type="button" className="btn-outline min-h-11" onClick={onClose}>取消</button>
            <button type="button" className="btn-primary min-h-11 flex-1 sm:flex-none" onClick={() => onSelect(pending)}>
              <Check size={16} aria-hidden="true" />使用此版本
            </button>
          </div>
        </footer>
      </div>
    </dialog>, document.body,
  )
}
