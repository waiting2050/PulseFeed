import { test } from 'node:test'
import assert from 'node:assert/strict'
import { inventory } from './audit-media.mjs'

test('preserve referenced files and recent unsubmitted drafts', () => {
  const now = 8 * 86400
  const listing = [
    '1 100 /app/uploads/video/one.mp4',
    '2 200 /app/uploads/cover/two.jpg',
    '3 300 /app/uploads/avatar/me.png',
    '4 400 /app/uploads/video/session.mp4',
    '86401 500 /app/uploads/video/draft.mp4',
    '86400 600 /app/uploads/cover/unused.jpg',
  ].join('\n')
  const urls = ['/uploads/video/one.mp4', 'https://example.org/uploads/cover/two.jpg?q=1',
    '/uploads/avatar/me.png', '/uploads/video/session.mp4', 'NULL'].join('\n')
  assert.deepEqual(inventory(listing, urls, now), {
    referenced: 4, recent: 1, candidates: 1, bytes: 600, sample: ['/uploads/cover/unused.jpg'],
  })
})

test('metadata errors stop the report and candidate samples stay bounded', () => {
  assert.throws(() => inventory('unexpected', '', 900000))
  const lines = Array.from({ length: 25 }, (_, i) => '1 9 /app/uploads/video/' + i + '.mp4')
  const result = inventory(lines.join('\n'), '', 900000)
  assert.equal(result.candidates, 25)
  assert.equal(result.sample.length, 20)
  assert.equal(result.bytes, 225)
})
