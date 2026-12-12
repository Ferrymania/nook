import assert from 'node:assert/strict'
import { afterEach, beforeEach, test, type TestContext } from 'node:test'
import { setImmediate } from 'node:timers/promises'
import { queueDisconnected, receiveQueueVersions, watchQueue, type QueuePage } from './queueRefresh.ts'

const doc = Object.assign(new EventTarget(), { hidden: false })
Object.assign(globalThis, { window: globalThis, document: doc })
const initial = { scraper: 0, segment: 0, download: 0, upload: 0 }
const empty = { version: 0, counts: {}, tasks: [], total: 0, page_size: 50 }

beforeEach(t => {
  doc.hidden = false
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'], now: 1_000_000 })
})
afterEach(queueDisconnected)

async function advance(t: TestContext, ms: number) {
  t.mock.timers.tick(ms)
  await setImmediate()
}

test('one hour idle, queue isolation, coalesced updates and trailing refresh', async t => {
  const versions = { ...initial }
  const calls = { ...initial }
  for (const kind of Object.keys(initial) as (keyof typeof initial)[]) {
    const watcher = watchQueue(kind, async () => {
      calls[kind]++
      return { ...empty, version: versions[kind] }
    }, () => {})
    t.after(watcher.stop)
  }
  await setImmediate()
  for (let i = 0; i <= 120; i++) {
    receiveQueueVersions({ ...versions })
    await advance(t, 30_000)
  }
  assert.deepEqual(calls, { scraper: 1, segment: 1, download: 1, upload: 1 })
  versions.upload++
  receiveQueueVersions({ ...versions })
  await advance(t, 0)
  assert.equal(calls.upload, 2)
  for (let i = 0; i < 20; i++) {
    versions.upload++
    receiveQueueVersions({ ...versions })
    await advance(t, 100)
  }
  assert.deepEqual(calls, { scraper: 1, segment: 1, download: 1, upload: 3 })
  await advance(t, 5_000)
  assert.equal(calls.upload, 3)
})

test('in-flight changes are reconciled without canceling a slow request', async t => {
  receiveQueueVersions(initial)
  const slow = Promise.withResolvers<QueuePage>()
  let calls = 0
  const watcher = watchQueue('download', async () => ++calls === 1 ? slow.promise : { ...empty, version: 3 }, () => {})
  t.after(watcher.stop)
  await setImmediate()
  receiveQueueVersions({ ...initial, download: 2 })
  await advance(t, 10_000)
  assert.equal(calls, 1)
  slow.resolve(empty)
  await setImmediate()
  await advance(t, 0)
  assert.equal(calls, 2)
  // HTTP snapshot already included this change.
  receiveQueueVersions({ ...initial, download: 3 })
  await advance(t, 3_000)
  assert.equal(calls, 2)
})

test('hidden tabs pause, reconnect refreshes even after server restart, failures retry', async t => {
  receiveQueueVersions({ ...initial, scraper: 10 })
  let calls = 0
  let busy = false
  const watcher = watchQueue('scraper', async () => {
    calls++
    if (calls === 4) return null
    return { ...empty, version: calls < 4 ? 10 : 0, counts: { pending: busy ? 1 : 0 } }
  }, () => {})
  t.after(watcher.stop)
  await setImmediate()
  queueDisconnected()
  await advance(t, 59_999)
  assert.equal(calls, 1)
  busy = true
  await advance(t, 1)
  await advance(t, 5_000)
  assert.equal(calls, 3)
  receiveQueueVersions(initial)
  await setImmediate()
  assert.equal(calls, 4)
  await advance(t, 5_000)
  assert.equal(calls, 5)
  await advance(t, 10_000)
  assert.equal(calls, 5)
  doc.hidden = true
  doc.dispatchEvent(new Event('visibilitychange'))
  receiveQueueVersions({ ...initial, scraper: 1 })
  await advance(t, 120_000)
  assert.equal(calls, 5)
  doc.hidden = false
  doc.dispatchEvent(new Event('visibilitychange'))
  await setImmediate()
  assert.equal(calls, 6)
  watcher.stop()
  await advance(t, 60_000)
  assert.equal(calls, 6)
})

test('silent socket falls back and running segment tasks trigger stale recovery', async t => {
  receiveQueueVersions(initial)
  let calls = 0
  const started_at = new Date(Date.now() - 100_000).toISOString()
  const watcher = watchQueue('segment', async () => {
    calls++
    return calls === 1 ? { ...empty, counts: { running: 1 }, tasks: [{ status: 'running', started_at }] } : empty
  }, () => {})
  t.after(watcher.stop)
  await setImmediate()
  await advance(t, 20_500)
  assert.equal(calls, 2)
  await advance(t, 44_500)
  await advance(t, 60_000)
  assert.equal(calls, 3)
})
