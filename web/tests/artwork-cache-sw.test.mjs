import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { runInNewContext } from 'node:vm'

const { Headers, Request, Response, URL, ReadableStream } = globalThis
const worker = readFileSync(new URL('../public/artwork-cache-sw.js', import.meta.url), 'utf8')
const origin = 'https://nook.test'
const imageURL = origin + '/api/img?url=poster&maxWidth=400&v=2'
const image = (body = new Uint8Array(256)) => new Response(body, { headers: { 'Content-Type': 'image/jpeg' } })

function fetchArtwork(cache, fetch) {
  let onFetch
  runInNewContext(worker, {
    self: {
      location: { origin },
      addEventListener(name, handler) { if (name === 'fetch') onFetch = handler },
    },
    caches: { open: async () => cache },
    URL, Request, Response, Headers, fetch,
  })
  let response, work
  onFetch({
    request: new Request(imageURL + '&token=test'),
    respondWith(promise) { response = promise },
    waitUntil(promise) { work = promise },
  })
  assert.ok(response && work, 'register both promises during fetch dispatch')
  return { response, work }
}

test('stream artwork immediately and keep the worker alive through writes and cleanup', async () => {
  let source
  const network = image(new ReadableStream({ start(controller) { source = controller } }))
  const writing = Promise.withResolvers()
  const release = Promise.withResolvers()
  const deleted = []
  const cache = {
    match: async () => undefined,
    async put(key, value) {
      writing.resolve({ url: key.url, value })
      await release.promise
    },
    keys: async () => [new Request(imageURL.replace('v=2', 'v=1')), new Request(imageURL.replace('400', '800'))],
    delete: async key => deleted.push(key.url),
  }
  const { response, work } = fetchArtwork(cache, async () => network)
  let finished = false
  work.then(() => { finished = true })
  const received = await response
  assert.equal(received, network)
  const reader = received.body.getReader()
  source.enqueue(new Uint8Array(256))
  assert.equal((await reader.read()).value.length, 256)
  source.close()
  const stored = await writing.promise
  assert.equal(stored.url, imageURL)
  assert.equal((await stored.value.arrayBuffer()).byteLength, 256)
  assert.equal(finished, false)
  release.resolve()
  await work
  assert.deepEqual(deleted, [imageURL.replace('v=2', 'v=1')])
})

test('a cache hit skips the network and writes', async () => {
  const hit = image()
  const { response, work } = fetchArtwork({ match: async () => hit }, () => assert.fail('unexpected fetch'))
  assert.equal(await response, hit)
  await work
})

test('cache read, write and cleanup errors do not break successful network responses', async () => {
  for (const stage of ['match', 'put', 'keys']) {
    let requests = 0
    let failed = false
    const cache = {
      match: async () => undefined,
      put: async () => {},
      async [stage]() { failed = true; throw new Error(stage) },
    }
    const network = image()
    const { response, work } = fetchArtwork(cache, async () => {
      requests++
      return network
    })
    assert.equal(await response, network)
    await work
    assert.equal(failed, true)
    assert.equal(requests, 1)
  }
})

test('tiny images, non-image streams and no-store responses stay out of the cache', async () => {
  const blocked = image()
  blocked.headers.set('Cache-Control', 'no-store')
  let writes = 0
  const cache = { match: async () => undefined, put: async () => { writes++ } }
  for (const network of [image(new Uint8Array(64)), new Response('not an image'), blocked]) {
    const { response, work } = fetchArtwork(cache, async () => network)
    assert.equal(await response, network)
    await work
  }
  assert.equal(writes, 0)
})
