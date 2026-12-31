import assert from 'node:assert/strict'
import { test } from 'node:test'

import type { Library, User } from '../types'
import type { SeriesCard } from './groupSeries'
import type { LibraryWithPreview } from '../api/library'
import { createLibraryCache, libraryAccessScope } from './libraryCacheState.ts'

const library = (id: string, name = id) => ({ id, name } as Library)
const api = {
  list: async () => [library('a'), library('b')],
  get: async (id: string) => library(id),
  listPreviews: async (ids: string[], limit = 10) => ids.map(id => ({ ...library(id), total: limit })),
}

test('library scope follows the account and permissions, not token rotation', () => {
  const user = { id: 'a', role: 'user', allowed_library_ids: ['a'] } as User
  const scope = (overrides: Partial<User>, token = 'original') => libraryAccessScope({ user: { ...user, ...overrides }, token })
  assert.equal(scope({}), scope({ nickname: 'renamed' }, 'refreshed'))
  assert.notEqual(scope({}), scope({ id: 'b' }))
  assert.notEqual(scope({}), scope({ role: 'admin' }))
  assert.notEqual(scope({}), scope({ allowed_library_ids: ['b'] }))
  assert.notEqual(scope({}), libraryAccessScope({ user: null, token: null }))
})

test('logout discards old list, detail and previews, including late writes and request cleanup', async () => {
  const lists = [Promise.withResolvers<Library[]>(), Promise.withResolvers<Library[]>()]
  const details = [Promise.withResolvers<Library>(), Promise.withResolvers<Library>()]
  const previews = [Promise.withResolvers<LibraryWithPreview[]>(), Promise.withResolvers<LibraryWithPreview[]>()]
  let account = 0
  let previewCalls = 0
  const cache = createLibraryCache({
    list: () => lists[account].promise,
    get: () => details[account].promise,
    listPreviews: () => { previewCalls++; return previews[account].promise },
  })
  const load = () => [cache.fetchLibraries(), cache.resolveLibrary('a'), cache.fetchPreviews(['a'])] as const
  const [oldList, oldDetail, oldPreview] = load()
  cache.invalidateLibraries()
  account++
  const [newList, newDetail, newPreview] = load()
  lists[0].resolve([library('a', 'private')])
  details[0].resolve(library('a', 'private'))
  previews[0].resolve([{ ...library('a'), total: 500 }])
  await Promise.all([
    assert.rejects(oldList, { name: 'AbortError' }),
    assert.rejects(oldDetail, { name: 'AbortError' }),
    oldPreview,
  ])
  assert.equal(cache.peekLibraries(), null)
  assert.equal(cache.peekLibrary('a'), null)
  assert.deepEqual(cache.peekPreviews(), {})
  assert.equal(cache.fetchLibraries(), newList)
  assert.equal(cache.resolveLibrary('a'), newDetail)
  const shared = cache.fetchPreviews(['a'], 2)
  assert.equal(previewCalls, 2)
  lists[1].resolve([library('a', 'public')])
  details[1].resolve(library('a', 'public'))
  previews[1].resolve([{ ...library('a'), total: 1 }])
  await Promise.all([newList, newDetail, newPreview, shared])
  assert.equal(cache.peekLibrary('a')?.name, 'public')
  assert.equal(cache.peekPreviews().a.total, 1)
  cache.invalidateLibraries()
  assert.equal(cache.peekLibraries(), null)
  assert.equal(cache.peekLibrary('a'), null)
  assert.deepEqual(cache.peekPreviews(), {})
})

test('preview batches reuse larger requests, refresh after TTL and invalidate only edited libraries', async t => {
  t.mock.timers.enable({ apis: ['Date'], now: 1_000_000 })
  const calls: [string[], number][] = []
  const cache = createLibraryCache({
    ...api,
    listPreviews: (ids, limit = 10) => {
      calls.push([ids, limit])
      return api.listPreviews(ids, limit)
    },
  })
  let notifications = 0
  const unsubscribe = cache.subscribePreviews(() => notifications++)
  await cache.fetchLibraries()
  await Promise.all([cache.fetchPreviews(['a', 'a'], 10), cache.fetchPreviews(['a', 'b'], 2)])
  await cache.fetchPreviews(['a', 'b'], 2)
  assert.deepEqual(calls, [[['a'], 10], [['b'], 2]])
  assert.equal(notifications, 2)
  await cache.fetchPreviews(['a', 'b'], 10)
  assert.deepEqual(calls[2], [['b'], 10])
  cache.invalidateLibraries('a')
  assert.equal(cache.peekLibraries(), null)
  assert.equal(cache.peekLibrary('a'), null)
  assert.equal(cache.peekLibrary('b')?.name, 'b')
  await cache.fetchPreviews(['a', 'b'], 2)
  assert.deepEqual(calls[3], [['a'], 2])
  unsubscribe()
  t.mock.timers.tick(30_000)
  await cache.fetchPreviews(['a', 'b'], 2)
  assert.deepEqual(calls[4], [['a', 'b'], 2])
  assert.equal(notifications, 5)
})

test('late smaller preview cannot replace a larger one, failed requests can retry', async () => {
  const small = Promise.withResolvers<LibraryWithPreview[]>()
  let failed = false
  const cache = createLibraryCache({
    ...api,
    listPreviews: async (ids, limit) => {
      if (limit === 2) return small.promise
      if (!failed) {
        failed = true
        throw new Error('offline')
      }
      return api.listPreviews(ids, limit)
    },
  })
  await assert.rejects(cache.fetchPreviews(['a']), /offline/)
  const first = cache.fetchPreviews(['a'], 2)
  await cache.fetchPreviews(['a'], 10)
  small.resolve([{ ...library('a'), total: 2 }])
  await first
  assert.equal(cache.peekPreviews().a.total, 10)
})

test('an authorized empty list removes previous data and cancels hidden library previews', async t => {
  t.mock.timers.enable({ apis: ['Date'], now: 1_000_000 })
  let empty = false
  const late = Promise.withResolvers<LibraryWithPreview[]>()
  const cache = createLibraryCache({
    ...api,
    list: async () => empty ? [] : api.list(),
    listPreviews: ids => empty ? late.promise : api.listPreviews(ids),
  })
  await cache.fetchLibraries()
  await cache.fetchPreviews(['a'])
  empty = true
  t.mock.timers.tick(30_000)
  const pending = cache.fetchPreviews(['b'])
  assert.deepEqual(await cache.fetchLibraries(), [])
  late.resolve([library('b')])
  await pending
  assert.deepEqual(cache.peekLibraries(), [])
  assert.equal(cache.peekLibrary('a'), null)
  assert.deepEqual(cache.peekPreviews(), {})
})

test('a successful preview refresh that omits a hidden library clears its previous artwork', async () => {
  const cache = createLibraryCache({
    ...api,
    listPreviews: async (_ids, limit) => limit === 2 ? [{ ...library('a'), cards: [{ key: 'hidden' } as SeriesCard] }] : [],
  })
  await cache.fetchPreviews(['a'], 2)
  assert.equal(cache.peekPreviews().a.cards[0].key, 'hidden')
  await cache.fetchPreviews(['a'], 10)
  assert.deepEqual(cache.peekPreviews().a.cards, [])
  assert.equal(cache.peekPreviews().a.total, 0)
})
