import { mediaTechnicalSummary } from './mediaTechnicalSummary'
import type { Media } from '../types/media'
import { externalSubtitleLabel, movieVersionInfo, movieVersions } from './movieVersionInfo'

function check(name: string, actual: string[], expected: string[]) {
  if (JSON.stringify(actual) !== JSON.stringify(expected)) {
    throw new Error(`${name}: ${JSON.stringify(actual)} != ${JSON.stringify(expected)}`)
  }
}

const media = { duration_sec: 5760, width: 3840, height: 1600, size_bytes: Math.round(10.35 * 1024 ** 3) }
check('cropped 4K and official DV profile', mediaTechnicalSummary({
  ...media, video_metadata: { frame_rate: 23.976, extended_video_type: 'DolbyVision', extended_video_sub_type: 'DoviProfile50' },
}), ['1h36m', '4K', 'DV(P5.0)', '23.976FPS', '10.35GB'])
check('HDR10+ and whole hours', mediaTechnicalSummary({
  ...media, duration_sec: 7200, video_metadata: { frame_rate: 60, extended_video_type: 'Hdr10Plus' },
}), ['2h', '4K', 'HDR10+', '60FPS', '10.35GB'])
check('missing metadata is hidden', mediaTechnicalSummary({ duration_sec: 0, width: 0, height: 0, size_bytes: 0 }), [])
check('legacy probe does not become SDR or HDR', mediaTechnicalSummary(media), ['1h36m', '4K', '10.35GB'])
check('unknown DV subtype retains DV without inventing a profile', mediaTechnicalSummary({
  ...media, video_metadata: { extended_video_type: 'DolbyVision', extended_video_sub_type: 'None' },
}), ['1h36m', '4K', 'DV', '10.35GB'])
check('invalid frame rates are hidden', mediaTechnicalSummary({
  duration_sec: -1, width: NaN, height: 1080, size_bytes: Infinity, video_metadata: { frame_rate: NaN },
}), [])
check('cropped full HD with HLG', mediaTechnicalSummary({
  ...media, width: 1920, height: 800, video_metadata: { extended_video_type: 'HyperLogGamma' },
}), ['1h36m', '1080p', 'HLG', '10.35GB'])

const cloud = {
  id: 'cloud', path: '/films/Film.2160p.NF.WEB-DL.AV1.10bit.HDR10+.DDP5.1.Atmos-Group.mp4.strm',
  size_bytes: 148, strm_url: 'https://example.com/video.mp4?signature=private', duration_sec: 6000,
} as Media
const fromName = movieVersionInfo(cloud)
check('filename specs for an unprobed movie', [
  fromName.quality, fromName.range, fromName.codec, fromName.depth ?? '', fromName.audio,
  fromName.audioBadge, fromName.container, fromName.source, fromName.group ?? '',
], ['4K', 'HDR10+', 'AV1', '10', 'DD+ 5.1', 'Atmos', 'MP4', 'Netflix · WEB-DL · STRM', 'Group'])
check('a pointer is not the actual video', [fromName.size, fromName.bitrate, fromName.frameRate], ['', '', ''])
const local = { ...cloud, id: 'local', strm_url: '', path: '/films/Film.1080p.WEB-DL.mkv' }
const selected = {
  ...cloud, versions: [local, cloud, local], size_bytes: 12 * 1024 ** 3, width: 1920, height: 800,
  video_codec: 'hevc', video_metadata: { frame_rate: 23.976, extended_video_type: 'None' },
}
const versions = movieVersions(selected)
check('retain version order and deduplicate IDs', versions.map(item => item.id), ['local', 'cloud'])
const probed = movieVersionInfo(versions[1])
check('selected file probe wins over filenames and pointer data', [
  probed.quality, probed.range, probed.codec, probed.frameRate, probed.size, probed.bitrate,
], ['1080p', 'SDR', 'HEVC', '23.976 fps', '12.00 GiB', '平均 17.2 Mbps'])
check('no invented release group or HDR', [movieVersionInfo(local).group ?? '', movieVersionInfo(local).range], ['', ''])
check('distinguish split files without full paths', ['Film.part2.strm', 'Film-1.strm'].map(path =>
  movieVersionInfo({ ...cloud, path }).part ?? ''), ['part2', '分片 1'])
const remote = movieVersionInfo({ ...cloud, path: 'https://example.com/Film.DV.mp4?signature=private' })
check('never display or parse signed URL text', [remote.localPath, remote.container, remote.range], ['', '', ''])
check('normalize subtitle languages without leaking filenames', [
  externalSubtitleLabel([{ lang: 'zh_CN' }, { lang: 'chs' }, { lang: 'eng' }]),
  externalSubtitleLabel([{ lang: 'und' }, { lang: '/secret/file.srt' }]),
], ['简中、英语', '2 条'])
