import { useEffect, useId, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Link } from 'react-router-dom'
import { Play, X } from 'lucide-react'

import { mediaAPI } from '../api/library'
import { continueWatchingCard, episodeInfo, type ResumeItem } from '../utils/continueWatching'
import { groupLibraryEpisodes, seasonLabel } from '../utils/groupSeries'
import { continueWatchingLink } from '../utils/mediaNavigation'
import { mediaVersionMatches } from '../utils/mediaVersion'

export function ContinueEpisodeDialog({ history, onClose }: {
  history: ResumeItem
  onClose: () => void
}) {
  const { media } = history
  const dialog = useRef<HTMLDialogElement>(null)
  const titleId = useId()
  const [attempt, setAttempt] = useState(0)
  const [failed, setFailed] = useState(false)
  const [groups, setGroups] = useState<ReturnType<typeof groupLibraryEpisodes>>()
  const [season, setSeason] = useState<number>()
  const selected = groups?.find(group => group.season === season)
  const { time, remaining } = continueWatchingCard(history)

  useEffect(() => {
    const el = dialog.current!
    const previous = document.activeElement as HTMLElement | null
    const overflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    el.showModal()
    return () => {
      el.close()
      document.body.style.overflow = overflow
      previous?.focus({ preventScroll: true })
    }
  }, [])

  useEffect(() => {
    let cancelled = false
    setFailed(false)
    mediaAPI.getEpisodes(media.id).then(({ items }) => {
      if (cancelled) return
      const seasons = groupLibraryEpisodes(items ?? [])
      const current = seasons.find(group => group.episodes.some(ep => mediaVersionMatches(ep, media.id)))
      setGroups(seasons)
      setSeason((current ?? seasons[0])?.season)
    }).catch(() => { if (!cancelled) setFailed(true) })
    return () => { cancelled = true }
  }, [media.id, attempt])

  useEffect(() => {
    dialog.current?.querySelector('[aria-current="true"]')?.scrollIntoView({ block: 'center' })
  }, [selected])

  return createPortal(
    <dialog ref={dialog} aria-labelledby={titleId} onCancel={onClose}
      onClick={event => { if (event.target === event.currentTarget) onClose() }}
      className="m-auto w-[calc(100%-2rem)] max-w-md max-h-[85dvh] overflow-hidden rounded-2xl border border-(--app-border) bg-(--app-panel-elevated) p-0 text-(--app-text) shadow-xl backdrop:bg-black/50">
      <div className="flex max-h-[85dvh] flex-col">
        <div className="flex shrink-0 items-center gap-3 border-b border-(--app-border) py-3 pr-2 pl-5">
          <div className="min-w-0 flex-1">
            <h2 id={titleId} className="truncate font-semibold">{media.title}</h2>
            <p className="mt-1 text-xs text-(--app-muted)">选择剧集{selected && ' · ' + selected.episodes.length + ' 集'}</p>
          </div>
          {groups && groups.length > 1 && (
            <select value={season} aria-label="选择季" onChange={e => setSeason(Number(e.target.value))}
              className="max-w-36 rounded-lg border border-(--app-border) bg-(--app-control-bg) p-2 text-sm">
              {groups.map(group => <option key={group.season} value={group.season}>{seasonLabel(group.season)}</option>)}
            </select>
          )}
          <button type="button" className="grid size-11 place-items-center rounded-full hover:bg-(--app-hover)" aria-label="关闭选集" onClick={onClose}><X size={18} /></button>
        </div>
        {failed ? (
          <p role="alert" className="p-6 text-center text-sm">剧集加载失败
            <button type="button" className="btn-outline ml-3" onClick={() => setAttempt(n => n + 1)}>重试</button>
          </p>
        ) : !selected ? (
          <p role="status" className="p-6 text-center text-sm text-(--app-muted)">{groups ? '暂无可选剧集' : '正在加载剧集…'}</p>
        ) : (
          <div key={season} className="min-h-0 overflow-y-auto overscroll-contain p-2">
            {selected.episodes.map(ep => {
              const current = mediaVersionMatches(ep, media.id)
              const label = episodeInfo(ep)?.subtitle || ep.episode_title || ep.title
              return (
                <Link key={ep.id} {...continueWatchingLink(current ? media.id : ep.id)}
                  aria-current={current ? 'true' : undefined}
                  className="flex min-h-12 items-center gap-3 rounded-xl px-3 py-2.5 text-sm hover:bg-(--app-hover) aria-current:bg-(--app-brand-soft) aria-current:text-(--app-brand-text)">
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-medium" title={label}>{label}</span>
                    {current && <span className="mt-1 block text-xs">{['上次观看', remaining || time].filter(Boolean).join(' · ')}</span>}
                  </span>
                  <Play size={15} fill={current ? 'currentColor' : 'none'} />
                </Link>
              )
            })}
          </div>
        )}
      </div>
    </dialog>, document.body,
  )
}
