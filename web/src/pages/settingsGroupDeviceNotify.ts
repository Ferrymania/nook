import type { SettingGroup } from './settingsGroupTypes'
import type { SettingDef } from './SettingsRow'

export const antiShareToggle: SettingDef = {
  key: 'device.antishare_enabled',
  label: '启用防共享',
  type: 'toggle',
  defaultValue: 'false',
  hint: '限制同时播放数和登录设备数。',
}

export const antiShareFields: SettingDef[] = [
  {
    key: 'device.max_concurrent_play',
    label: '单账号同时播放上限',
    type: 'number',
    defaultValue: '1',
    min: 0,
    hint: '网页和 Emby 合计，管理员也受限。超限仅拒绝新播放。填 0 表示不限。',
  },
  {
    key: 'playback.limit.global',
    label: '全站同时播放上限',
    type: 'number',
    defaultValue: '0',
    min: 0,
    hint: '包含公开 STRM 播放。填 0 表示不限。',
  },
  {
    key: 'device.play_window_seconds',
    label: '异常断开释放时间（秒）',
    type: 'number',
    defaultValue: '90',
    min: 15,
    max: 86400,
    hint: '正常停止立即释放名额，异常断开后按此时间释放。',
  },
  {
    key: 'device.max_logged_clients',
    label: '单账号登录设备上限',
    type: 'number',
    defaultValue: '3',
    min: 1,
    hint: '网页和 Emby 共用名额。达到上限后仅拒绝新设备登录，已有设备可重新登录。管理员和受保护账号不受登录设备数限制。',
  },
  {
    key: 'device.client_active_days',
    label: '登录设备统计窗口（天）',
    hint: '退出登录或踢下线立即释放名额。连续未活跃达到设定天数后，名额可供新设备使用。',
    type: 'number',
    defaultValue: '30',
    min: 1,
  },
]

// 设备管控与通知设置。
export const deviceNotifySettingsGroup: SettingGroup = {
  key: 'device-notify',
  label: '设备与通知',
  items: [
    {
      key: 'telegram.enabled',
      label: 'Telegram 通知与同步控制',
      type: 'toggle',
      defaultValue: 'false',
    },
    {
      key: 'telegram.bot_token',
      label: 'Bot Token',
      type: 'text',
      placeholder: '123456:AA...',
    },
    {
      key: 'telegram.admin_chat_id',
      label: '管理员 Chat ID',
      type: 'text',
      placeholder: '例如 123456789',
      hint: '私聊发送 /help 获取 Chat ID。群组用于接收通知。',
    },
    antiShareToggle,
    ...antiShareFields,
  ],
}
