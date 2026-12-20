import test from 'node:test'
import assert from 'node:assert/strict'
import { createActionQueue } from './actionQueue.js'

function setup() {
  const calls = [], errors = []
  const item = { clip_id: 7, liked: false, like_count: 9, saved: true, save_count: 1 }
  const queue = createActionQueue(
    (kind, id, active) => new Promise((resolve, reject) => calls.push({ kind, id, active, resolve, reject })),
    (_, patch) => Object.assign(item, patch),
    message => errors.push(message),
  )
  return { queue, item, calls, errors }
}

for (const kind of ['like', 'save']) {
  test(kind + ' serializes a double click and rolls back to the last server count', async () => {
    const { item, calls, queue, errors } = setup()
    const field = kind === 'like' ? 'liked' : 'saved'
    const count = kind + '_count'
    const initial = item[field]
    const done = queue.toggle(item, kind)
    queue.toggle(item, kind)
    assert.equal(calls.length, 1)
    assert.equal(item[field], initial)
    calls[0].resolve({ active: !initial, [count]: 12 })
    await Promise.resolve()
    assert.equal(item[field], initial)
    assert.equal(calls[1].active, initial)
    calls[1].reject(new Error('offline'))
    await done
    assert.equal(item[field], !initial)
    assert.equal(item[count], 12)
    assert.deepEqual(errors, ['offline'])
    assert.equal(queue.busy(), false)
  })
}

test('timeout still sends latest intent, independent save remains responsive', async () => {
  const { item, calls, queue, errors } = setup()
  const done = queue.toggle(item, 'like')
  queue.toggle(item, 'like')
  const save = queue.toggle(item, 'save')
  assert.equal(calls[1].kind, 'save')
  calls[0].reject(new Error('timeout'))
  calls[1].resolve({ active: false, save_count: 0 })
  await save
  assert.equal(calls[2].active, false)
  calls[2].resolve({ active: false, like_count: 10 })
  await done
  assert.deepEqual(errors, [])
  assert.equal(item.like_count, 10)
  assert.equal(item.save_count, 0)
})

test('discard queued writes when the owner changes', async () => {
  const { item, calls, queue } = setup()
  const done = queue.toggle(item, 'like')
  queue.toggle(item, 'like')
  queue.clear()
  calls[0].resolve({ active: true, like_count: 10 })
  await done
  assert.equal(calls.length, 1)
  assert.equal(item.liked, false)
})
