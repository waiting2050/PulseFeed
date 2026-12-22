import assert from 'node:assert/strict'
import { execFile } from 'node:child_process'
import { createServer } from 'node:http'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { promisify } from 'node:util'

const run = (...args) => promisify(execFile)(process.execPath,
  [fileURLToPath(new URL('./bench-feed.mjs', import.meta.url)), ...args], { timeout: 10000 })

test('rejects mixed modes and out-of-range concurrency before connecting', async () => {
  for (const args of [['--concurrency=1:1', '--stages=1:1'], ['--concurrency=1001:1'], ['--concurrency=0:1']]) {
    await assert.rejects(run(...args), { code: 2 })
  }
})

test('fixed clients wait for responses, count failures and stop issuing requests', async t => {
  let issued = 0, active = 0, peak = 0
  const server = createServer((req, res) => {
    if (req.url === '/metrics') return res.end()
    const ok = ++issued <= 10 // warm-up
    peak = Math.max(peak, ++active)
    setTimeout(() => {
      active--
      res.writeHead(ok ? 200 : 503)
      res.end(JSON.stringify({ code: 0, data: { items: [{ clip_id: 1 }] } }))
    }, 10)
  })
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  t.after(() => server.close())
  await assert.rejects(run('--port=' + server.address().port, '--concurrency=3:5,4:5'), err => {
    assert.equal(err.code, 1)
    const { runs } = JSON.parse(err.stdout)
    assert.equal(runs.length, 1)
    assert.equal(peak, 3)
    assert.equal(runs[0].peakInflight, 3)
    assert.equal(runs[0].failed, issued - 10)
    assert.ok(runs[0].failed >= 10 && runs[0].failed <= 12)
    assert.equal(runs[0].errorRatePercent, 100)
    assert.equal(runs[0].stoppedEarly, true)
    return true
  })
})

test('fixed dataset rejects partial or reordered pages even on HTTP 200', async t => {
  let issued = 0
  const server = createServer((req, res) => {
    if (req.url === '/metrics') return res.end()
    const ids = ++issued <= 10 ? [3, 2] : issued % 2 ? [3] : [2, 3]
    res.end(JSON.stringify({ code: 0, data: { items: ids.map(clip_id => ({ clip_id })) } }))
  })
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  t.after(() => server.close())
  await assert.rejects(run('--port=' + server.address().port, '--expect-ids=3,2', '--concurrency=1:3'), err => {
    const [row] = JSON.parse(err.stdout).runs
    assert.equal(row.successful, 0)
    assert.equal(row.outcomes.invalid_page, 10)
    return true
  })
})
