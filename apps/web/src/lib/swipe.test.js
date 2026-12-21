import test from 'node:test'
import assert from 'node:assert/strict'
import { swipeStep } from './swipe.js'

test('上滑下一条，下滑上一条', () => {
  assert.equal(swipeStep(15, -100, 240), 1)
  assert.equal(swipeStep(-20, 65, 550), -1)
})

test('忽略轻触、水平拖动、斜向和慢速手势', () => {
  for (const args of [[0, 0, 10], [0, 64, 200], [90, 12, 220], [70, 75, 300], [0, 130, 551]]) {
    assert.equal(swipeStep(...args), 0)
  }
})
