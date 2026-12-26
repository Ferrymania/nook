import type { SettingGroup } from './settingsGroupTypes'

type Settings = Record<string, string>

function enabled(value: string) {
  return ['true', '1', 'on'].includes(value)
}

export function directOnlyMode(values: Settings) {
  return enabled(values['playback.direct_only'] ?? 'false') || !enabled(values['transcode.enabled'] ?? 'true')
}

// 旧配置可能只设置过一个键。切回原来的播放方式时，不额外修改另一个键。
export function playbackModeValues(directOnly: boolean, saved: Settings) {
  if (directOnly === directOnlyMode(saved)) {
    return {
      'playback.direct_only': saved['playback.direct_only'] ?? 'false',
      'transcode.enabled': saved['transcode.enabled'] ?? 'true',
    }
  }
  return { 'playback.direct_only': String(directOnly), 'transcode.enabled': String(!directOnly) }
}

/** 以页面实际显示的默认值为准，未存储的默认项也可以改回原值。 */
export function settingsChanges(group: SettingGroup, values: Settings, saved: Settings) {
  const keys = new Set<string>()
  for (const { key, type, defaultValue = '' } of group.items) {
    const current = values[key] ?? defaultValue
    const original = saved[key] ?? defaultValue
    if (type === 'toggle' ? enabled(current) !== enabled(original) : current !== original) keys.add(key)
  }
  // 「播放方式」同时控制旧版转码开关，保存时包含两个键，计数只算一项。
  if (group.key === 'general' && enabled(values['transcode.enabled'] ?? 'true') !== enabled(saved['transcode.enabled'] ?? 'true')) {
    keys.add('transcode.enabled')
  }
  const count = keys.size - Number(keys.has('playback.direct_only') && keys.has('transcode.enabled'))
  return { keys, count }
}
