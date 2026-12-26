import { useEffect, useState } from 'react'
import { ArrowLeft, ChevronRight, Heart, Play } from 'lucide-react'
import { Link } from 'react-router-dom'

import { playbackAPI } from '../api/playback'
import { AddToPlaylistButton } from '../components/AddToPlaylistButton'
import { PageBackButton } from '../components/PageBackButton'
import { ManualScrapeDialog } from '../components/ManualScrapeDialog'
import { MediaManagementPanel } from '../components/MediaManagementPanel'
import { MediaVersionSwitcher } from '../components/MediaVersionSwitcher'
import { MetadataEditDialog } from '../components/MetadataEditDialog'
import type { Media } from '../types'
import { MediaDetailPoster } from './MediaDetailArtwork'
import { MediaDetailMetadata } from './MediaDetailMetadata'
import { MovieDetailMetadata } from './MovieDetailMetadata'
import { MovieVersions } from './MovieVersions'
import { MediaMovieCollections } from './MediaMovieCollections'
import { mediaDetailScrapeMediaType } from './MediaDetailPageModel'

interface MediaDetailPlaybackActionsProps {
  media: Media
  movie: boolean
  isAdmin: boolean
  favourite: boolean
  onToggleFavourite: () => void
  playlistEpisodes?: Media[]
  playlistLoading?: boolean
  playTargetId?: string
}

interface MediaDetailMainContentProps extends MediaDetailPlaybackActionsProps {
  onBack: () => void
  scrapeEpisodeArtwork: boolean
  onScrapeEpisodeArtworkChange: (checked: boolean) => void
  onSmartScrape: () => void
  onManualScrape: () => void
  onMetadataEdit: () => void
  onProbe: () => void
  onExportNFO: () => void
  onDelete: () => void
}

interface MediaDetailDialogsProps {
  media: Media
  manualScrapeOpen: boolean
  metadataEditOpen: boolean
  scrapeEpisodeArtwork: boolean
  onManualScrapeClose: () => void
  onMetadataEditClose: () => void
  onManualScrapeApplied: () => void
  onMetadataSaved: (media: Media) => void | Promise<void>
}

interface MediaDetailManualScrapeDialogProps {
  open: boolean
  media: Media
  episodeArtwork: boolean
  onClose: () => void
  onApplied: () => void
}

export function MediaDetailLoading() {
  return (
    <div className="flex items-center justify-center py-48">
      <div className="h-8 w-8 animate-spin rounded-full border-4 border-gray-100 border-t-gray-900" />
    </div>
  )
}

export function MediaDetailMissing() {
  return (
    <div className="space-y-4 py-12 text-center">
      <PageBackButton label="返回上一页" className="mx-auto" />
      <div className="rounded-2xl border border-gray-200 bg-white py-16">
        <p className="text-gray-500">媒体资源已被移除或不存在</p>
      </div>
    </div>
  )
}

function MediaDetailBackButton({ onBack }: { onBack: () => void }) {
  return (
    <button
      type="button"
      onClick={onBack}
      className="btn-ghost gap-2 min-h-11"
    >
      <ArrowLeft size={16} />
      <span>返回</span>
    </button>
  )
}

function MoviePlayLabel({ id }: { id: string }) {
  const [time, setTime] = useState('')
  useEffect(() => {
    let ignore = false
    playbackAPI.getResume(id).then(progress => {
      // Match the player's threshold for resuming a saved position.
      if (ignore || progress.completed || !(progress.position_ms > 2000)) return
      const seconds = Math.floor(progress.position_ms / 1000)
      const parts = [Math.floor(seconds / 60) % 60, seconds % 60]
      if (seconds >= 3600) parts.unshift(Math.floor(seconds / 3600))
      setTime(parts.map(value => String(value).padStart(2, '0')).join(':'))
    }).catch(() => undefined)
    return () => { ignore = true }
  }, [id])

  return time ? <>继续播放<span className="@max-xs:hidden"> · {time}</span></> : '立即播放'
}

function MediaDetailPlaybackActions({
  media,
  movie,
  isAdmin,
  favourite,
  onToggleFavourite,
  playTargetId,
  playlistEpisodes,
  playlistLoading,
}: MediaDetailPlaybackActionsProps) {
  const targetId = media.id || playTargetId || ''
  return (
    <div className="nook-detail-actions flex flex-wrap items-center gap-2.5">
      <Link
        to={`/play/${encodeURIComponent(targetId)}`}
        state={{ from: `/media/${media.id}` }}
        className="btn-primary h-11 px-6 shadow-xs"
      >
        <Play size={16} fill="currentColor" />
        <span>{movie ? <MoviePlayLabel key={targetId} id={targetId} /> : '立即播放'}</span>
      </Link>
      <button
        type="button"
        aria-pressed={favourite}
        aria-label={favourite ? '取消收藏' : '加入收藏'}
        title={favourite ? '取消收藏' : '加入收藏'}
        onClick={onToggleFavourite}
        className={
          'btn-outline h-11 gap-2 ' +
          (favourite
            ? 'border-(--app-danger-text)! bg-(--app-danger-soft)! text-(--app-danger-text)! hover:opacity-80'
            : 'hover:border-red-200 hover:text-red-600 hover:bg-red-50/50')
        }
      >
        <Heart size={14} fill={favourite ? 'currentColor' : 'none'} />
        <span>{favourite ? '已收藏' : '收藏'}</span>
      </button>
      <AddToPlaylistButton media={media} episodes={playlistEpisodes} disabled={playlistLoading} />
      <MediaMovieCollections key={media.id} media={media} isAdmin={isAdmin} />
    </div>
  )
}

export function MediaDetailMainContent({
  movie,
  onBack,
  media,
  isAdmin,
  favourite,
  playTargetId,
  playlistEpisodes,
  playlistLoading,
  scrapeEpisodeArtwork,
  onToggleFavourite,
  onScrapeEpisodeArtworkChange,
  onSmartScrape,
  onManualScrape,
  onMetadataEdit,
  onProbe,
  onExportNFO,
  onDelete,
}: MediaDetailMainContentProps) {
  const actions = (
    <MediaDetailPlaybackActions
      movie={movie}
      media={media}
      isAdmin={isAdmin}
      favourite={favourite}
      onToggleFavourite={onToggleFavourite}
      playTargetId={playTargetId}
      playlistEpisodes={playlistEpisodes}
      playlistLoading={playlistLoading}
    />
  )
  const management = isAdmin && (
    <MediaManagementPanel
      key={media.id}
      media={media}
      compact={movie}
      episodeArtwork={{ checked: scrapeEpisodeArtwork, onChange: onScrapeEpisodeArtworkChange }}
      onSmartScrape={onSmartScrape}
      onManualScrape={onManualScrape}
      onMetadataEdit={onMetadataEdit}
      onProbe={onProbe}
      onExportNFO={onExportNFO}
      onDelete={onDelete}
    />
  )
  if (movie) {
    const libraryName = media.display_library_name || media.library_name
    return (
      <article className="nook-movie @container">
        <header className="flex items-center justify-between gap-3 border-b border-(--app-border) pb-3">
          <div className="flex min-w-0 items-center gap-3 text-sm text-(--app-muted)">
            <MediaDetailBackButton onBack={onBack} />
            {libraryName && (
              <span className="hidden min-w-0 items-center gap-3 border-l border-(--app-border) pl-4 @md:flex">
                <span className="truncate">{libraryName}</span>
                <ChevronRight size={14} className="shrink-0" aria-hidden="true" />
                <span className="shrink-0">影片详情</span>
              </span>
            )}
          </div>
          {management}
        </header>
        <div className="nook-movie-hero">
          <MediaDetailPoster media={media} />
          <MovieDetailMetadata media={media} />
          {actions}
        </div>
        <MovieVersions media={media} isAdmin={isAdmin} />
      </article>
    )
  }
  return (
    <>
      <div className="relative z-20 px-6 pt-6 sm:px-10 sm:pt-8">
        <MediaDetailBackButton onBack={onBack} />
      </div>
      <div className="nook-media-detail-content relative z-10 p-6 sm:p-10 flex flex-col md:flex-row gap-8 lg:gap-12">
        <MediaDetailPoster media={media} />

        <div className="nook-detail-body min-w-0 flex-1">
          <MediaDetailMetadata media={media} />
          <div className="divider" />
          <div className="nook-detail-playback space-y-4">
            {actions}
            <MediaVersionSwitcher media={media} />
          </div>
          {management}
        </div>
      </div>
    </>
  )
}

export function MediaDetailDialogs({
  media,
  manualScrapeOpen,
  metadataEditOpen,
  scrapeEpisodeArtwork,
  onManualScrapeClose,
  onMetadataEditClose,
  onManualScrapeApplied,
  onMetadataSaved,
}: MediaDetailDialogsProps) {
  return (
    <>
      <MediaDetailManualScrapeDialog
        open={manualScrapeOpen}
        media={media}
        onClose={onManualScrapeClose}
        onApplied={onManualScrapeApplied}
        episodeArtwork={scrapeEpisodeArtwork}
      />
      <MetadataEditDialog
        open={metadataEditOpen}
        media={media}
        onClose={onMetadataEditClose}
        onSaved={onMetadataSaved}
      />
    </>
  )
}

function MediaDetailManualScrapeDialog({
  open,
  media,
  episodeArtwork,
  onClose,
  onApplied,
}: MediaDetailManualScrapeDialogProps) {
  return (
    <ManualScrapeDialog
      open={open}
      media={media}
      defaultQuery={media.title}
      mediaType={mediaDetailScrapeMediaType(media)}
      scopeLabel={media.title}
      episodeArtwork={episodeArtwork}
      onClose={onClose}
      onApplied={onApplied}
    />
  )
}
