import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import { Loader2, X } from 'lucide-react'
import toast from 'react-hot-toast'

import { libraryAPI } from '../api/library'
import { movieCollectionsAPI, type MovieCollection } from '../api/movieCollections'
import type { Media } from '../types'
import { isEpisodeLike } from '../utils/groupSeries'
import { apiErrorMessage } from './adminLibraryPanelModel'

export function MovieCollectionDialog({ libraryID, movie, memberships = [], onClose, onSaved }: {
  libraryID: string
  movie?: Media
  memberships?: MovieCollection[]
  onClose: () => void
  onSaved: () => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const submitting = useRef(false)
  const titleID = useId()
  const [name, setName] = useState('')
  const [target, setTarget] = useState('')
  const [choices, setChoices] = useState<MovieCollection[]>()
  const [films, setFilms] = useState<Media[]>([])
  const [selected, setSelected] = useState<string[]>([])
  const [page, setPage] = useState(1)
  const [hasMore, setHasMore] = useState(false)
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState(false)
  const [retry, setRetry] = useState(0)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    const element = dialog.current
    const previousFocus = document.activeElement as HTMLElement | null
    element?.showModal()
    return () => {
      element?.close()
      previousFocus?.focus({ preventScroll: true })
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    setLoadError(false)
    const request = movie
      ? movieCollectionsAPI.list(libraryID, { signal: controller.signal }).then(setChoices)
      : libraryAPI.listMedia(libraryID, page, 50, { sort: 'title', order: 'asc' }).then(result => {
          if (controller.signal.aborted) return
          const items = result.items.filter(item => !item.series_id && !isEpisodeLike(item))
          setFilms(previous => page === 1 ? items : [...previous, ...items])
          setHasMore(page * result.page_size < result.total)
        })
    request.catch(() => { if (!controller.signal.aborted) setLoadError(true) })
      .finally(() => { if (!controller.signal.aborted) setLoading(false) })
    return () => controller.abort()
  }, [libraryID, movie, page, retry])

  const eligible = choices?.filter(collection => !collection.automatic && !memberships.some(item => item.id === collection.id))
  const needsName = !movie || !target
  const ready = (movie ? !loading && !loadError : selected.length > 0) && (!needsName || name.trim().length > 0)
  const title = movie ? '加入合集' : '新建合集'
  const close = () => { if (!submitting.current) onClose() }
  const save = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!ready || submitting.current) return
    submitting.current = true
    setSaving(true)
    setError('')
    try {
      if (target && movie) await movieCollectionsAPI.add(libraryID, target, movie.id)
      else await movieCollectionsAPI.create(libraryID, name.trim(), movie ? [movie.id] : selected)
    } catch (err) {
      setError(apiErrorMessage(err, '合集保存失败，请重试'))
      return
    } finally {
      submitting.current = false
      setSaving(false)
    }
    toast.success(target ? '已加入合集' : '已创建合集')
    onSaved()
    onClose()
  }

  return createPortal(
    <dialog ref={dialog} aria-labelledby={titleID} onCancel={event => { event.preventDefault(); close() }}
      className="m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-md overflow-y-auto rounded-2xl border border-(--app-border) bg-(--app-panel-elevated) p-0 text-(--app-text) shadow-xl backdrop:bg-black/40">
      <form onSubmit={save}>
        <header className="flex items-center justify-between border-b border-(--app-border) px-5 py-3">
          <h2 id={titleID} className="font-display text-lg font-semibold">{title}</h2>
          <button type="button" aria-label="关闭" className="btn-ghost h-11 w-11 p-0!" disabled={saving} onClick={close}>
            <X size={18} aria-hidden="true" />
          </button>
        </header>
        <fieldset className="space-y-3 p-5" disabled={saving}>
          {movie && (
            <>
              <p className="text-sm font-medium">{movie.title}</p>
              <label className="grid gap-1.5 text-sm">
                选择合集
                <select className="input-base w-full" value={target} disabled={loading || loadError} onChange={event => setTarget(event.target.value)}>
                  <option value="">新建合集…</option>
                  {eligible?.map(collection => <option key={collection.id} value={collection.id}>{collection.name}</option>)}
                </select>
              </label>
            </>
          )}
          {needsName && (
            <label className="grid gap-1.5 text-sm">
              合集名称
              <input required maxLength={128} className="input-base w-full" value={name} onChange={event => setName(event.target.value)} />
            </label>
          )}
          {!movie && (
            <fieldset className="space-y-2">
              <legend className="text-sm">添加电影{selected.length > 0 && `（${selected.length} 部）`}</legend>
              {films.length > 0 && (
                <div className="max-h-52 divide-y divide-(--app-border) overflow-y-auto rounded-lg border border-(--app-border) px-3">
                  {films.map(film => (
                    <label key={film.id} className="flex min-h-10 items-center gap-2 py-1 text-sm">
                      <input type="checkbox" checked={selected.includes(film.id)} onChange={event => {
                        const checked = event.target.checked
                        setSelected(previous => checked ? [...previous, film.id] : previous.filter(id => id !== film.id))
                      }} />
                      <span>{film.title}{film.year > 0 && `（${film.year}）`}</span>
                    </label>
                  ))}
                </div>
              )}
              {!loading && !loadError && films.length === 0 && !hasMore && <p className="text-sm text-(--app-muted)">本库暂无可添加的电影</p>}
              {hasMore && !loadError && (
                <button type="button" className="btn-outline min-h-9" disabled={loading} onClick={() => setPage(value => value + 1)}>加载更多电影</button>
              )}
            </fieldset>
          )}
          {loading && <p role="status" className="text-sm text-(--app-muted)">正在加载…</p>}
          {loadError && <p role="alert" className="text-sm text-(--app-danger-text)">加载失败 <button type="button" className="btn-outline min-h-9" onClick={() => setRetry(value => value + 1)}>重试</button></p>}
          {error && <p role="alert" className="text-sm text-(--app-danger-text)">{error}</p>}
        </fieldset>
        <footer className="flex justify-end gap-2 border-t border-(--app-border) px-5 py-4">
          <button type="button" className="btn-outline min-h-11" disabled={saving} onClick={close}>取消</button>
          <button type="submit" className="btn-primary min-h-11" disabled={saving || !ready}>
            {saving && <Loader2 size={16} className="animate-spin" aria-hidden="true" />}
            {target ? '加入' : '创建'}
          </button>
        </footer>
      </form>
    </dialog>, document.body,
  )
}
