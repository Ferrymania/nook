import assert from 'node:assert/strict'
import { beforeEach, test } from 'node:test'
import { subscribeWebSocket } from './sharedWebSocket.ts'

const sockets: FakeSocket[] = []
class FakeSocket {
  onopen?: () => void
  onmessage?: (event: { data: string }) => void
  onclose?: (event: { code: number }) => void
  closed = false

  constructor() { sockets.push(this) }
  sendEvent(topic: string) { this.onmessage?.({ data: JSON.stringify({ topic, payload: 42 }) }) }
  close(code = 1000) {
    this.closed = true
    this.onclose?.({ code })
  }
}

beforeEach(t => {
  sockets.length = 0
  t.mock.timers.enable({ apis: ['setTimeout'] })
  Object.assign(globalThis, {
    WebSocket: FakeSocket,
    window: { location: { protocol: 'https:', host: 'localhost' }, setTimeout, clearTimeout },
  })
})

const noRefresh = () => assert.fail('unexpected token refresh')

test('library navigation shares the global socket and removes only the page listener', t => {
  const global: string[] = []
  const library: string[] = []
  const stop = subscribeWebSocket('user', { onEvent: topic => global.push(topic) }, noRefresh)
  t.after(stop)
  sockets[0].onopen?.()
  for (let i = 0; i < 2; i++) {
    const leave = subscribeWebSocket('user', { onEvent: topic => library.push(topic) }, noRefresh)
    sockets[0].sendEvent('task')
    leave()
    assert.equal(sockets[0].closed, false)
    sockets[0].sendEvent('queue_versions')
  }
  assert.equal(sockets.length, 1)
  assert.deepEqual(library, ['task', 'task'])
  assert.deepEqual(global, ['task', 'queue_versions', 'task', 'queue_versions'])
  stop()
  assert.equal(sockets[0].closed, true)
  t.mock.timers.tick(60_000)
  assert.equal(sockets.length, 1)
})

test('one reconnect restores both listeners and logout cancels pending retries', t => {
  let snapshots = 0
  let disconnects = 0
  const events: string[] = []
  const stop = subscribeWebSocket('user', {
    onEvent: topic => events.push(topic), onDisconnected: () => disconnects++,
  }, noRefresh)
  const leave = subscribeWebSocket('user', {
    onEvent: topic => events.push(topic), onConnected: () => snapshots++,
  }, noRefresh)
  t.after(stop)
  t.after(leave)
  sockets[0].onopen?.()
  sockets[0].close(1006)
  assert.equal(disconnects, 1)
  t.mock.timers.tick(3000)
  assert.equal(sockets.length, 2)
  sockets[1].onopen?.()
  sockets[1].sendEvent('scan')
  assert.equal(snapshots, 2)
  assert.deepEqual(events, ['scan', 'scan'])
  sockets[1].close(1006)
  leave()
  stop()
  t.mock.timers.tick(60_000)
  assert.equal(sockets.length, 2)
})

test('session revocation refreshes once and late messages cannot reach a new session', async t => {
  let refreshes = 0
  const refresh = async () => { refreshes++; return 'refreshed' as const }
  const events: string[] = []
  const stop = subscribeWebSocket('old', { onEvent: topic => events.push(topic) }, refresh)
  const leave = subscribeWebSocket('old', { onEvent: topic => events.push(topic) }, refresh)
  sockets[0].close(4001)
  await Promise.resolve()
  assert.equal(refreshes, 1)
  stop()
  leave()
  t.after(subscribeWebSocket('new', { onEvent: topic => events.push(topic) }, noRefresh))
  sockets[0].sendEvent('old')
  sockets[1].sendEvent('new')
  t.mock.timers.tick(60_000)
  assert.equal(sockets.length, 2)
  assert.deepEqual(events, ['new'])
})
