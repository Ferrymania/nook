import { useState } from 'react'
import { EpisodeArtworkToggle } from '../components/EpisodeArtworkToggle'
import { MediaManagementPanel } from '../components/MediaManagementPanel'
import { MediaSegmentQueryButton, MediaSegmentQueryDialog } from '../components/MediaSegmentQueryButton'
import type { Media } from '../types'
import { LibraryMovieActions } from './LibraryMovieActions'

type MediaDetailAdminPanelProps = {
  media: Media
  scrapeEpisodeArtwork: boolean
  onScrapeEpisodeArtworkChange: (checked: boolean) => void
  onSmartScrape: () => void
  onManualScrape: () => void
  onMetadataEdit: () => void
  onProbe: () => void
  onExportNFO: () => void
  onDelete: () => void
}

export function MediaDetailAdminPanel({
  media,
  scrapeEpisodeArtwork,
  onScrapeEpisodeArtworkChange,
  onSmartScrape,
  onManualScrape,
  onMetadataEdit,
  onProbe,
  onExportNFO,
  onDelete,
}: MediaDetailAdminPanelProps) {
  const [segmentsOpen, setSegmentsOpen] = useState(false)
  if (!isEpisodeArtworkTarget(media) && !media.series_id) {
    return (
      <section className="nook-movie-tools" aria-label="媒体管理 · 当前影片">
        <LibraryMovieActions
          media={media} detail busy={false}
          onSmartScrape={onSmartScrape} onManualScrape={onManualScrape}
          onMetadataEdit={onMetadataEdit} onProbe={onProbe} onNFO={onExportNFO}
          onQuerySegments={() => setSegmentsOpen(true)} onDelete={onDelete}
        />
        {segmentsOpen && <MediaSegmentQueryDialog media={media} onClose={() => setSegmentsOpen(false)} />}
      </section>
    )
  }

  return (
    <MediaManagementPanel
      scope={isEpisodeArtworkTarget(media) ? '当前单集' : '当前影片'}
      headerActions={isEpisodeArtworkTarget(media) && (
        <EpisodeArtworkToggle
          checked={scrapeEpisodeArtwork}
          onChange={onScrapeEpisodeArtworkChange}
          title="关闭后仍会获取每集简介、评分和时长，只跳过单集图片"
          className="h-9 text-xs"
        />
      )}
      onSmartScrape={onSmartScrape}
      onManualScrape={onManualScrape}
      onMetadataEdit={onMetadataEdit}
      onProbe={onProbe}
      onExportNFO={onExportNFO}
      onDelete={onDelete}
      segmentAction={<MediaSegmentQueryButton key={media.id} media={media} />}
    />
  )
}

function isEpisodeArtworkTarget(media: Media): boolean {
  return media.season_num > 0 || media.episode_num > 0
}
