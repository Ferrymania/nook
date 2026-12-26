import assert from 'node:assert/strict'
import test from 'node:test'
import { playbackModeValues, settingsChanges } from './settingsChanges.ts'
import { generalSettingsGroup as general } from './settingsGroupGeneral.ts'
import { deviceNotifySettingsGroup as devices } from './settingsGroupDeviceNotify.ts'

test('saving one tab leaves the other draft untouched, including shared prefixes', () => {
  const draft = { 'cache.memory_max_size_mb': '130', 'playback.limit.global': '2' }
  assert.deepEqual([...settingsChanges(general, draft, {}).keys], ['cache.memory_max_size_mb'])
  assert.deepEqual([...settingsChanges(devices, draft, {}).keys], ['playback.limit.global'])
  const saved = { 'playback.limit.global': '2' }
  assert.equal(settingsChanges(devices, draft, saved).count, 0)
  assert.equal(settingsChanges(general, draft, saved).count, 1)
})

test('reverting explicit and default values clears unsaved changes', () => {
  const saved = { 'cache.memory_max_size_mb': '96', 'https.enabled': 'on' }
  const reverted = { ...saved, 'https.enabled': 'true', 'ffprobe.max_concurrent': '1', 'ffmpeg.path': '' }
  assert.equal(settingsChanges(general, reverted, saved).count, 0)
  assert.equal(settingsChanges(general, { 'cache.memory_max_size_mb': '128' }, {}).count, 0)
  assert.equal(settingsChanges(devices, { 'telegram.enabled': 'false' }, {}).count, 0)
})

test('playback mode saves both fields on the general tab but counts as one change', () => {
  const draft = { 'playback.direct_only': 'true', 'transcode.enabled': 'false' }
  const changed = settingsChanges(general, draft, {})
  assert.equal(changed.count, 1)
  assert.deepEqual([...changed.keys], ['playback.direct_only', 'transcode.enabled'])
  assert.equal(settingsChanges(devices, draft, {}).count, 0)
  assert.equal(settingsChanges(general, { 'playback.direct_only': 'false', 'transcode.enabled': 'true' }, {}).count, 0)
  assert.deepEqual([...settingsChanges(general, draft, { 'playback.direct_only': 'true' }).keys], ['transcode.enabled'])
})

test('restoring direct play preserves legacy configurations with a single key', () => {
  for (const saved of [{ 'transcode.enabled': 'false' }, { 'playback.direct_only': 'true' }] as Record<string, string>[]) {
    assert.equal(settingsChanges(general, playbackModeValues(false, saved), saved).count, 1)
    assert.equal(settingsChanges(general, playbackModeValues(true, saved), saved).count, 0)
  }
})
