import test from 'node:test'
import assert from 'node:assert/strict'
import { nextFeedPage } from './nextFeedPage.js'

const clips = (...ids) => ids.map(clip_id => ({ clip_id }))
const request = (fetchPage, overrides = {}) => nextFeedPage({
  scene: 'for-you', cursor: 'a', items: clips(1, 2), limit: 3,
  fetchPage, current: () => true, ...overrides,
})
const page = (next_cursor, ...ids) => ({ items: clips(...ids), next_cursor, has_more: true })

test('keep partial pages and deduplicate both across and within pages', async () => {
  const result = await request(() => page('b', 2, 3, 3))
  assert.deepEqual(result.items, clips(3))
  assert.equal(result.next_cursor, 'b')
})

test('use the advanced cursor once when a whole recommendation page overlaps', async () => {
  const calls = []
  const result = await request(({ cursor }) => {
    calls.push(cursor)
    return cursor === 'a' ? page('b', 1, 2) : page('c', 2, 3, 4)
  })
  assert.deepEqual(calls, ['a', 'b'])
  assert.deepEqual(result.items, clips(3, 4))
})

test('cap at two, preserve a new cursor and stop on a cycle', async () => {
  for (const next of ['c', 'a']) {
    let calls = 0
    const result = await request(() => page(++calls === 1 ? 'b' : next, 1))
    assert.equal(calls, 2)
    assert.equal(result.has_more, next === 'c')
    assert.equal(result.next_cursor, next)
  }
})

test('no speculative request on other scenes or stale responses', async () => {
  let calls = 0
  const fetchPage = () => { calls++; return page('b', 1) }
  await request(fetchPage, { scene: 'latest' })
  assert.equal(await request(fetchPage, { current: () => false }), null)
  assert.equal(calls, 2)
})
