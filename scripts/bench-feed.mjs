import http from 'node:http'
import { performance } from 'node:perf_hooks'
import { setTimeout as sleep } from 'node:timers/promises'

const usage = `Usage: node scripts/bench-feed.mjs [--port=18090] [--stages=30:5,60:10]
Use --expect-ids=3,2,1 to require an exact ordered page on a fixed dataset.
Read-only Latest Feed load test on 127.0.0.1. Each stage is QPS:seconds.
Use --concurrency=100:10,500:10,1000:10 instead of --stages for clients:seconds.`
if (process.argv.length === 3 && process.argv[2] === '--help') {
  console.log(usage)
  process.exit(0)
}

const options = { port: process.env.API_PORT ?? '8090', stages: '30:5,60:10' }
const seen = new Set()
for (const arg of process.argv.slice(2)) {
  const match = /^--(port|stages|concurrency|expect-ids)=(.+)$/.exec(arg)
  if (!match || seen.has(match[1])) {
    console.error(usage)
    process.exit(2)
  }
  seen.add(match[1])
  options[match[1]] = match[2]
}

const expected = options['expect-ids']?.split(',')
if (expected && (expected.length > 20 || new Set(expected).size !== expected.length ||
    expected.some(id => !/^[1-9]\d*$/.test(id) || !Number.isSafeInteger(Number(id))))) {
  console.error('Expected 1–20 unique positive clip IDs in display order.')
  process.exit(2)
}

const port = Number(options.port)
const closed = seen.has('concurrency')
const stages = (options.concurrency ?? options.stages).split(',').map(stage => {
  const m = /^(\d+):(\d+)$/.exec(stage)
  return { [closed ? 'clients' : 'qps']: Number(m?.[1]), seconds: Number(m?.[2]) }
})
function validStage({ clients, qps, seconds }) {
  const load = closed ? clients : qps
  return load >= 1 && load <= (closed ? 1000 : 250) && seconds >= 1 && seconds <= 60
}
if (!/^\d+$/.test(options.port) || port < 1 || port > 65535 ||
    (closed && seen.has('stages')) || stages.length > 6 || !stages.every(validStage)) {
  console.error('Use port 1–65535 and at most six stages of 1–250 QPS or 1–1000 clients for 1–60 seconds.')
  process.exit(2)
}

const path = '/api/feed?scene=latest&limit=20'
const hostname = '127.0.0.1'
const origin = `http://${hostname}:${port}`
const maxInflight = closed ? Math.max(...stages.map(s => s.clients)) : 16
const agent = new http.Agent({ keepAlive: true, maxSockets: maxInflight })
const round = n => Math.round(n * 100) / 100

function request(pathname) {
  return new Promise(resolve => {
    const started = performance.now()
    let timeout
    const done = result => {
      clearTimeout(timeout)
      resolve({ ...result, ms: performance.now() - started })
    }
    const req = http.get({ hostname, port, path: pathname, agent }, res => {
      let body = ''
      res.setEncoding('utf8')
      res.on('data', chunk => {
        body += chunk
        if (body.length > 1024 * 1024) req.destroy(new Error('response too large'))
      })
      res.on('end', () => done({ status: res.statusCode, body }))
      res.on('error', error => done({ status: error.code ?? error.message }))
    })
    timeout = setTimeout(() => req.destroy(new Error('timeout')), 2500)
    req.on('error', error => done({ status: error.code ?? error.message }))
  })
}

async function latest() {
  const result = await request(path)
  let ok = false
  if (result.status === 200) {
    try {
      const { code, data } = JSON.parse(result.body)
      const items = data?.items
      ok = code === 0 && Array.isArray(items) && items.length > 0 &&
        items.every(item => item?.clip_id) &&
        new Set(items.map(item => item.clip_id)).size === items.length &&
        (!expected || (items.length === expected.length && items.every((item, i) => String(item.clip_id) === expected[i])))
    } catch {
      // Treat malformed JSON as a failed request even if HTTP returned 200.
    }
  }
  return { ...result, ok, status: !ok && result.status === 200 ? 'invalid_page' : result.status }
}

async function metrics() {
  const { status, body } = await request('/metrics')
  if (status !== 200) return null
  const values = {}
  for (const line of body.split('\n')) {
    const cache = /^pulsefeed_feed_cache_events_total\{result="(hit|miss)"\}\s+(\S+)/.exec(line)
    if (cache) values[cache[1]] = Number(cache[2])
    if (line.startsWith('pulsefeed_feed_requests_total{') &&
        line.includes('scene="latest"') && line.includes('result="ok"')) {
      values.latestOK = Number(line.trim().split(/\s+/)[1])
    }
  }
  return Object.keys(values).length ? values : null
}

async function stage({ qps, clients, seconds }) {
  const before = await metrics()
  const startedAt = new Date().toISOString()
  const start = performance.now()
  const pending = new Set()
  const outcomes = Object.create(null)
  const samples = []
  const planned = closed ? null : qps * seconds
  const failuresLimit = 10
  let sent = 0, failed = 0, skipped = 0, peakInflight = 0
  function issue() {
    sent++
    const task = latest().then(result => {
      outcomes[result.status] = (outcomes[result.status] ?? 0) + 1
      if (result.ok) samples.push(result.ms)
      else failed++
    }).finally(() => pending.delete(task))
    pending.add(task)
    peakInflight = Math.max(peakInflight, pending.size)
    return task
  }
  if (closed) {
    const end = start + seconds * 1000
    await Promise.all(Array.from({ length: clients }, async () => {
      while (performance.now() < end && failed < failuresLimit) await issue()
    }))
  } else {
    for (let i = 0; i < planned && failed < failuresLimit; i++) {
      const due = start + i * 1000 / qps
      const wait = due - performance.now()
      if (wait > 1) await sleep(wait)
      if (pending.size >= maxInflight || performance.now() - due > 100) {
        skipped++
        continue
      }
      issue()
    }
  }
  await Promise.all(pending)
  const elapsed = (performance.now() - start) / 1000
  const endedAt = new Date().toISOString()
  const after = await metrics()
  const metricsDelta = {}
  if (before && after) {
    for (const [key, value] of Object.entries(after)) {
      if (Number.isFinite(value) && Number.isFinite(before[key]) && value >= before[key]) {
        metricsDelta[key] = value - before[key]
      }
    }
  }
  samples.sort((a, b) => a - b)
  const percentile = p => samples.length ? round(samples[Math.ceil(samples.length * p) - 1]) : null
  const actualSeconds = failed >= failuresLimit ? elapsed : Math.max(elapsed, seconds)
  return {
    startedAt, endedAt, targetQps: qps, clients, requestedSeconds: seconds, elapsedSeconds: round(actualSeconds),
    sent, successful: samples.length, failed, skipped, stoppedEarly: closed ? failed >= failuresLimit : planned - sent - skipped,
    peakInflight, actualQps: round(sent / actualSeconds),
    errorRatePercent: sent ? round(100 * failed / sent) : null, outcomes,
    p50ms: percentile(0.50), p95ms: percentile(0.95), p99ms: percentile(0.99),
    metricsDelta: Object.keys(metricsDelta).length ? metricsDelta : null,
  }
}

try {
  for (let i = 0; i < 10; i++) {
    const result = await latest()
    if (!result.ok) throw new Error(`Warm-up failed (${result.status}). Start the local API and, if the feed is empty, publish a test clip.`)
  }
  const runs = []
  for (const item of stages) {
    const result = await stage(item)
    runs.push(result)
    if (result.failed || result.skipped || result.stoppedEarly) break
    if (runs.length < stages.length) await sleep(2000)
  }
  console.log(JSON.stringify({
    origin, path, expectedIds: expected, node: process.version, platform: process.platform, warmupRequests: 10,
    notes: 'Repeated first-page reads; percentiles include successful HTTP requests only. Prometheus counters can include other traffic.',
    runs,
  }, null, 2))
  if (runs.some(row => row.failed || row.skipped || row.stoppedEarly)) process.exitCode = 1
} catch (error) {
  console.error(error.message)
  process.exitCode = 1
} finally {
  agent.destroy()
}
