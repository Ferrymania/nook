import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react'
import { createPortal } from 'react-dom'
import { ChevronDown, Loader2, MoreHorizontal, SlidersHorizontal } from 'lucide-react'

import { MEDIA_MANAGEMENT_ACTIONS, type MediaManagementActionKey } from './mediaManagementActions'
import type { Media } from '../types'

const pinned = new Set<MediaManagementActionKey>(['scrape', 'match', 'metadata'])
const pinnedActions = MEDIA_MANAGEMENT_ACTIONS.filter(action => pinned.has(action.key))
const moreActions = MEDIA_MANAGEMENT_ACTIONS.filter(action => !pinned.has(action.key))

type MediaActionMenuProps = {
  media: Media
  detail?: {
    target: '影片' | '单集' | '整剧'
    scope: string
    compact?: boolean
    manualMatchLabel?: string
    segmentsDisabled?: boolean
    pending?: string
  }
  busy: boolean
  onSmartScrape: (media: Media) => void
  onManualScrape: (media: Media) => void
  onMetadataEdit: (media: Media) => void
  onProbe: (media: Media) => void
  onNFO: (media: Media) => void
  onQuerySegments: (media: Media) => void
  onDelete: (media: Media) => void
}

export function MediaActionMenu({
  media,
  detail,
  busy,
  onSmartScrape,
  onManualScrape,
  onMetadataEdit,
  onProbe,
  onNFO,
  onQuerySegments,
  onDelete,
}: MediaActionMenuProps) {
  const [position, setPosition] = useState<{ top: number; left: number } | null>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)
  const initialFocus = useRef<'first' | 'last'>('first')
  const menuID = useId()
  const isOpen = position !== null
  const showPinned = detail && !detail.compact
  const actions = showPinned ? moreActions : MEDIA_MANAGEMENT_ACTIONS
  const pendingMore = moreActions.find(action => action.key === detail?.pending)

  useEffect(() => {
    if (!isOpen) return
    const items = menuRef.current?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)')
    const item = initialFocus.current === 'last' ? items?.[items.length - 1] : items?.[0]
    item?.focus()

    const closeOutside = (event: Event) => {
      if (!menuRef.current?.contains(event.target as Node) && !triggerRef.current?.contains(event.target as Node)) {
        setPosition(null)
      }
    }
    const close = () => setPosition(null)
    const closeOnScroll = (event: Event) => {
      if (!menuRef.current?.contains(event.target as Node)) close()
    }
    document.addEventListener('pointerdown', closeOutside)
    document.addEventListener('focusin', closeOutside)
    window.addEventListener('scroll', closeOnScroll, true)
    window.addEventListener('resize', close)
    return () => {
      document.removeEventListener('pointerdown', closeOutside)
      document.removeEventListener('focusin', closeOutside)
      window.removeEventListener('scroll', closeOnScroll, true)
      window.removeEventListener('resize', close)
    }
  }, [isOpen])

  const openMenu = (focus: 'first' | 'last' = 'first') => {
    if (busy || !triggerRef.current) return
    const rect = triggerRef.current.getBoundingClientRect()
    const width = 184
    const height = Math.min(actions.length * 44 + 14, window.innerHeight - 16)
    const spaceBelow = window.innerHeight - rect.bottom
    const top = spaceBelow < height + 8 && rect.top > spaceBelow ? rect.top - height - 6 : rect.bottom + 6
    initialFocus.current = focus
    setPosition({
      top: Math.max(8, Math.min(top, window.innerHeight - height - 8)),
      left: Math.max(8, Math.min(rect.right - width, window.innerWidth - width - 8)),
    })
  }

  const closeAndFocusTrigger = () => {
    setPosition(null)
    triggerRef.current?.focus()
  }

  const handleMenuKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key === 'Escape') {
      event.preventDefault()
      event.stopPropagation()
      closeAndFocusTrigger()
      return
    }
    if (event.key === 'Tab') {
      closeAndFocusTrigger()
      return
    }
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return
    event.preventDefault()
    const items = Array.from(menuRef.current?.querySelectorAll<HTMLButtonElement>('button:not(:disabled)') ?? [])
    const current = items.indexOf(document.activeElement as HTMLButtonElement)
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? items.length - 1 :
      (current + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length
    items[next]?.focus()
  }

  const handlers: Record<MediaManagementActionKey, (media: Media) => void> = {
    scrape: onSmartScrape, match: onManualScrape, metadata: onMetadataEdit,
    probe: onProbe, nfo: onNFO, segments: onQuerySegments, delete: onDelete,
  }

  return <>
    {showPinned && pinnedActions.map(action => {
      const label = action.key === 'match' && detail.manualMatchLabel ? detail.manualMatchLabel : action.label
      const pending = detail.pending === action.key
      return (
        <button key={action.key} type="button" disabled={busy} title={`${label} · ${detail.scope}`} onClick={() => handlers[action.key](media)}>
          {pending ? <Loader2 size={16} className="animate-spin" aria-hidden="true" /> : <action.icon size={16} aria-hidden="true" />}
          <span>{pending && 'pending' in action ? action.pending : label}</span>
        </button>
      )
    })}
    <button
      ref={triggerRef}
      type="button"
      title={showPinned ? '更多操作' : '媒体管理'}
      aria-label={showPinned ? '更多操作' : `媒体管理：${media.title}`}
      aria-haspopup="menu"
      aria-expanded={isOpen}
      aria-controls={isOpen ? menuID : undefined}
      disabled={busy}
      className={detail?.compact ? 'btn-outline min-h-11 rounded-xl px-3 text-sm' : detail ? 'ml-auto' : 'nook-poster-action'}
      onClick={(event) => {
        event.preventDefault()
        event.stopPropagation()
        if (isOpen) closeAndFocusTrigger()
        else openMenu()
      }}
      onKeyDown={(event) => {
        if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
          event.preventDefault()
          openMenu(event.key === 'ArrowUp' ? 'last' : 'first')
        }
      }}
    >
      {detail?.compact ? <>
        <SlidersHorizontal size={16} aria-hidden="true" />媒体管理<ChevronDown size={14} aria-hidden="true" />
      </> : <>
        {pendingMore ? <Loader2 size={16} className="animate-spin" aria-hidden="true" /> : <MoreHorizontal size={16} aria-hidden="true" />}
        {detail && <span>{pendingMore && 'pending' in pendingMore ? pendingMore.pending : '更多'}</span>}
      </>}
    </button>
    {position && createPortal(
      <div
        ref={menuRef}
        id={menuID}
        role="menu"
        aria-label={`媒体管理：${media.title}`}
        className="nook-media-actions-menu"
        style={position}
        onKeyDown={handleMenuKeyDown}
      >
        {actions.map(action => (
          <button
            key={action.key}
            type="button"
            role="menuitem"
            tabIndex={-1}
            disabled={busy || (action.key === 'segments' && detail?.segmentsDisabled)}
            className={`nook-media-actions-menu-item${'danger' in action ? ' is-danger' : ''}`}
            onClick={(event) => {
              event.preventDefault()
              event.stopPropagation()
              closeAndFocusTrigger()
              handlers[action.key](media)
            }}
          >
            <action.icon size={16} aria-hidden="true" />
            <span>{detail && action.key === 'delete' ? `删除${detail.target}` :
              detail?.target === '整剧' && action.key === 'segments' ? '查询整剧片头片尾' : action.label}</span>
          </button>
        ))}
      </div>, document.body,
    )}
  </>
}
