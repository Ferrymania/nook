import { useState } from 'react'

import type { Media } from '../types'
import { isEpisodeLike } from '../utils/groupSeries'
import { EpisodeArtworkToggle } from './EpisodeArtworkToggle'
import { MediaActionMenu } from './MediaActionMenu'
import { MediaSegmentQueryDialog } from './MediaSegmentQueryDialog'

type MediaManagementPanelProps = {
  media: Media
  compact?: boolean
  series?: { mediaCount: number; queryEpisodes: Media[]; hasTheatrical: boolean }
  episodeArtwork?: { checked: boolean; onChange: (checked: boolean) => void }
  busy?: string
  onSmartScrape: () => void
  onManualScrape: () => void
  onMetadataEdit: () => void
  onProbe: () => void
  onExportNFO: () => void
  onDelete: () => void
}

export function MediaManagementPanel({
  media, series, episodeArtwork, busy, onExportNFO, compact, ...actions
}: MediaManagementPanelProps) {
  const [segmentsOpen, setSegmentsOpen] = useState(false)
  const target = series ? '整剧' : isEpisodeLike(media) ? '单集' : '影片'
  const scope = series ? `整剧 · ${series.mediaCount} 个媒体` : `当前${target}`

  return (
    <section aria-label={`媒体管理 · ${scope}`} className={compact ? 'shrink-0' : 'space-y-2 border-t border-(--app-border) pt-2.5'}>
      {target !== '影片' && (
        <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-(--app-muted)">
          <span>{scope}</span>
          {episodeArtwork && (
            <EpisodeArtworkToggle
              {...episodeArtwork}
              title="关闭后仍会获取每集简介、评分和时长，只跳过单集图片"
              className="h-9 text-xs"
            />
          )}
        </div>
      )}
      <div className={compact ? undefined : 'nook-media-tools'}>
        <MediaActionMenu
          {...actions}
          media={media}
          busy={!!busy}
          detail={{
            target, scope, compact, pending: busy,
            manualMatchLabel: series?.hasTheatrical ? '手动匹配 TV 版' : undefined,
            segmentsDisabled: series?.queryEpisodes.length === 0,
          }}
          onNFO={onExportNFO}
          onQuerySegments={() => setSegmentsOpen(true)}
        />
      </div>
      {segmentsOpen && <MediaSegmentQueryDialog media={media} episodes={series?.queryEpisodes} onClose={() => setSegmentsOpen(false)} />}
    </section>
  )
}
