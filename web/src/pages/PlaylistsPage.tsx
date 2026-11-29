import { useCallback, useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import { Link } from 'react-router-dom'
import { ChevronRight, ListMusic, Loader2, Plus, Trash2, X } from 'lucide-react'
import toast from 'react-hot-toast'
import { playbackAPI } from '../api/playback'
import { confirmAction } from '../components/confirmAction'
import { PageHeader } from '../components/PageHeader'
import { playlistErrorMessage } from '../utils/playlists'
import type { Playlist } from '../types'

export function PlaylistsPage() {
  const [items, setItems] = useState<Playlist[]>([])
  const [showCreate, setShowCreate] = useState(false)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const refresh = useCallback(async () => {
    const next = await playbackAPI.listPlaylists()
    setItems(next); setError('')
  }, [])
  useEffect(() => {
    let canceled = false
    playbackAPI.listPlaylists().then(data => { if (!canceled) setItems(data) })
      .catch(err => { if (!canceled) setError(playlistErrorMessage(err)) })
      .finally(() => { if (!canceled) setLoading(false) })
    return () => { canceled = true }
  }, [])
  const create = async (name: string) => {
    const created = await playbackAPI.createPlaylist(name)
    try {
      await refresh()
    } catch {
      // Creation already succeeded, so keep the new list if the refresh fails.
      setItems(current => [created, ...current.filter(item => item.id !== created.id)])
    }
    toast.success('已创建播放列表')
  }
  const remove = async (playlist: Playlist) => {
    if (busy || !await confirmAction({ title: '删除播放列表', message: `删除「${playlist.name}」及其列表记录？影片文件和观看进度会保留。`, confirmText: '删除' })) return
    setBusy(playlist.id)
    try { await playbackAPI.deletePlaylist(playlist.id); await refresh(); toast.success('已删除播放列表') }
    catch (err) { toast.error(playlistErrorMessage(err)) } finally { setBusy('') }
  }
  return <div className="space-y-6">
    <PageHeader title="播放列表" actions={
      <button type="button" className="btn-primary min-h-11" aria-haspopup="dialog" aria-label="新建播放列表"
        disabled={loading || Boolean(busy)} onClick={() => setShowCreate(true)}>
        <Plus size={16} aria-hidden="true" />新建
      </button>
    } />
    {showCreate && <CreatePlaylistDialog onCreate={create} onClose={() => setShowCreate(false)} />}
    {loading ? <p role="status" className="flex items-center gap-2 py-8 text-sm text-(--app-muted)"><Loader2 size={16} className="animate-spin" />正在加载播放列表…</p>
      : error ? <div role="alert" className="space-y-3 rounded-2xl border border-(--app-border) p-5"><p>{error}</p><button className="btn-outline min-h-11" onClick={() => void refresh().catch(err => setError(playlistErrorMessage(err)))}>重新加载</button></div>
      : items.length === 0 ? <p role="status" className="rounded-xl border border-(--app-border) px-5 py-8 text-center text-sm text-(--app-muted)">暂无播放列表</p> : <section aria-label="我的播放列表">
        <p className="mb-3 text-sm text-(--app-muted)">{items.length} 个列表</p>
        <ul className="divide-y divide-(--app-border) rounded-2xl border border-(--app-border) bg-(--app-panel) px-4 sm:px-5">
          {items.map(item => <li key={item.id} className="flex items-center gap-3 py-4">
            <ListMusic size={20} className="shrink-0 text-(--app-muted)" aria-hidden="true" />
            <Link to={`/playlist/${item.id}`} className="min-w-0 flex-1 space-y-1"><span className="block break-words font-medium">{item.name}</span><span className="block text-sm text-(--app-muted)">{item.item_count ?? 0} 部影片{item.is_public ? ' · 公开列表' : ''}</span></Link>
            <button type="button" aria-label={`删除播放列表「${item.name}」`} title="删除播放列表" disabled={Boolean(busy)} onClick={() => void remove(item)} className="btn-ghost min-h-11 min-w-11 p-2 text-(--app-muted)">{busy === item.id ? <Loader2 size={16} className="animate-spin" /> : <Trash2 size={16} />}</button>
            <Link to={`/playlist/${item.id}`} aria-label={`打开播放列表「${item.name}」`} className="btn-ghost min-h-11 min-w-11 p-2"><ChevronRight size={18} /></Link>
          </li>)}
        </ul>
      </section>}
  </div>
}

function CreatePlaylistDialog({ onCreate, onClose }: {
  onCreate: (name: string) => Promise<void>
  onClose: () => void
}) {
  const dialogRef = useRef<HTMLDialogElement>(null)
  const nameRef = useRef<HTMLInputElement>(null)
  const submitting = useRef(false)
  const titleId = useId()
  const [name, setName] = useState('')
  const [creating, setCreating] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    const dialog = dialogRef.current
    if (!dialog) return
    const previousFocus = document.activeElement as HTMLElement | null
    dialog.showModal()
    nameRef.current?.focus()
    return () => {
      dialog.close()
      previousFocus?.focus({ preventScroll: true })
    }
  }, [])

  const close = () => {
    if (!submitting.current) onClose()
  }

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    const trimmedName = name.trim()
    if (!trimmedName || submitting.current) return
    submitting.current = true
    setCreating(true)
    setError('')
    try {
      await onCreate(trimmedName)
    } catch (err) {
      setError(playlistErrorMessage(err))
      return
    } finally {
      submitting.current = false
      setCreating(false)
    }
    onClose()
  }

  return createPortal(
    <dialog ref={dialogRef} aria-labelledby={titleId}
      onCancel={event => { event.preventDefault(); close() }}
      className="m-auto max-h-[calc(100dvh-2rem)] w-[calc(100%-2rem)] max-w-md overflow-y-auto rounded-2xl border border-(--app-border) bg-(--app-panel-elevated) p-0 text-(--app-text) shadow-xl backdrop:bg-black/40">
      <form onSubmit={submit}>
        <header className="flex items-center justify-between gap-3 border-b border-(--app-border) px-5 py-3">
          <h2 id={titleId} className="font-display text-lg font-semibold">新建播放列表</h2>
          <button type="button" aria-label="关闭" className="btn-ghost h-11 w-11 p-0!" disabled={creating} onClick={close}>
            <X size={18} aria-hidden="true" />
          </button>
        </header>
        <div className="space-y-3 p-5">
          <label className="grid gap-1.5 text-sm">
            <span>名称</span>
            <input ref={nameRef} required maxLength={128} className="input-base w-full" value={name}
              onChange={event => { setName(event.target.value); setError('') }} disabled={creating} />
          </label>
          {error && <p role="alert" className="text-sm text-(--app-danger-text)">{error}</p>}
        </div>
        <footer className="flex justify-end gap-2 border-t border-(--app-border) px-5 py-4">
          <button type="button" className="btn-outline min-h-11" disabled={creating} onClick={close}>取消</button>
          <button type="submit" className="btn-primary min-h-11" disabled={creating || !name.trim()}>
            {creating && <Loader2 size={16} className="animate-spin" aria-hidden="true" />}
            {creating ? '创建中…' : '创建'}
          </button>
        </footer>
      </form>
    </dialog>, document.body,
  )
}
