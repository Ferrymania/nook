import type { Media } from '../types'
import { formatKnownVideoSize } from './mediaStatistics'
import { resolutionLabel, videoRangeLabel } from './mediaTechnicalSummary'
import { extractQualityKeywords, isStrmMedia, mediaVersionContainer, mediaVersionFileName } from './mediaVersion'

function codecName(codec: string) {
  switch (codec.toLowerCase()) {
    case 'h265': case 'h.265': case 'x265': return 'HEVC'
    case 'avc': case 'h264': case 'x264': return 'H.264'
    case 'eac3': case 'ddp': return 'DD+'
    case 'ac3': return 'Dolby Digital'
    default: return codec.toUpperCase()
  }
}

// Only parse known tags in a local filename. STRM targets can carry signed URLs.
export function movieVersionInfo(media: Media) {
  const cloud = isStrmMedia(media)
  const path = media.path?.trim() || ''
  const localPath = path.includes('://') || /[?#]/.test(path) ? '' : path
  const file = localPath ? mediaVersionFileName(media).replace(/_/g, '.') : ''
  const tags = extractQualityKeywords(file)
  const quality = resolutionLabel(media.width, media.height) ||
    (media.height > 0 ? (media.height >= 2160 ? '4K' : media.height + 'p') : tags.find(tag => /^(4K|1080p|720p)$/.test(tag))) || ''
  const range = media.video_metadata?.extended_video_type === 'None' ? 'SDR'
    : videoRangeLabel(media.video_metadata) || tags.find(tag => /^(DV|HDR.*)$/.test(tag)) || ''
  const container = mediaVersionContainer(media)
  const video = media.video_codec?.trim() || file.match(/\b(?:av1|hevc|avc|[hx]\.?26[45])\b/i)?.[0] || ''
  const audio = media.audio_codec?.trim() || file.match(/\b(?:ddp|eac3|ac3|aac|dts|truehd)(?=\b|[257]\.1)/i)?.[0] || ''
  const channels = file.match(/\b(?:ddp|eac3|ac3|aac|dts|truehd)[. -]?([257]\.[01])\b/i)?.[1]
  const stem = container && file.toLowerCase().endsWith('.' + container) ? file.slice(0, -container.length - 1) : file
  const part = stem.match(/\b(?:part|cd|disc|disk)[. -]?\d+\b/i)?.[0] || stem.match(/-(\d{1,2})$/)?.[1]
  const group = tags.length && !/(?:WEB-DL|Blu-Ray|-\d+)$/i.test(stem)
    ? stem.match(/-([a-z0-9]{2,24})$/i)?.[1] : ''
  const source = tags.find(tag => ['REMUX', 'BluRay', 'WEB-DL', 'WEBRip'].includes(tag))
  const fps = media.video_metadata?.frame_rate
  const bytes = media.size_bytes
  const knownSize = Number.isFinite(bytes) && bytes > 0 && !(cloud && bytes < 1024 ** 2)
  const mbps = knownSize && media.duration_sec > 0 ? bytes * 8 / media.duration_sec / 1e6 : 0
  const subtitles = [/(简中|简体中文)/.test(file) && '简中', /(繁中|繁体中文)/.test(file) && '繁中'].filter(Boolean)
  return {
    quality,
    range: range.replace(/^DV/, '杜比视界'),
    codec: codecName(video),
    audioBadge: /\bAtmos\b/i.test(file) ? 'Atmos' : '',
    audio: [codecName(audio), channels].filter(Boolean).join(' '),
    frameRate: fps && Number.isFinite(fps) && fps > 0 ? Number(fps.toFixed(3)) + ' fps' : '',
    bitrate: mbps >= 0.05 ? '平均 ' + mbps.toFixed(1) + ' Mbps' : '',
    depth: file.match(/\b(8|10|12)[ -]?bit\b/i)?.[1],
    container: container === 'strm' ? '' : container.toUpperCase(),
    size: knownSize ? formatKnownVideoSize(bytes, 1, 1) : '',
    source: [/\b(?:NF|Netflix)\b/i.test(file) && 'Netflix', source, cloud && 'STRM'].filter(Boolean).join(' · '),
    group,
    part: part && /^\d+$/.test(part) ? '分片 ' + part : part,
    subtitles: subtitles.join('、') || (file.includes('中文字幕') ? '中文' : ''),
    localPath,
  }
}

export function externalSubtitleLabel(tracks: { lang: string }[]): string {
  if (!tracks.length) return ''
  const labels: Record<string, string> = {
    chs: '简中', 'zh-cn': '简中', 'zh-hans': '简中', cht: '繁中', 'zh-tw': '繁中', 'zh-hant': '繁中',
    chi: '中文', zho: '中文', zh: '中文', en: '英语', eng: '英语', ko: '韩语', kor: '韩语', ja: '日语', jpn: '日语',
  }
  const names = tracks.map(track => (track.lang || '').trim().toLowerCase().replace('_', '-'))
    // The service can return the entire filename suffix when the language is unknown.
    .filter(lang => lang !== 'und' && /^(?:[a-z]{2,3}(?:-[a-z]{2,4})?|简中|繁中|中文|中英|[\u4e00-\u9fa5]{1,5}语)$/.test(lang))
    .map(lang => labels[lang] || lang)
  return [...new Set(names)].join('、') || `${tracks.length} 条`
}

export function movieVersions(media: Media) {
  // The selected row carries extra probe data (HDR, frame rate and real STRM size).
  const byID = new Map(media.versions?.filter(item => item.id).map(item => [item.id, item]))
  byID.set(media.id, media)
  return Array.from(byID.values())
}
