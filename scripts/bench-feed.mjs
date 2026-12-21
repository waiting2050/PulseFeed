// Node 20+ · local Docker only. Emits JSON to stdout. No credentials required.
import { performance } from 'node:perf_hooks'
import { cpus, totalmem, release, platform } from 'node:os'

const port = Number(process.env.API_PORT || 8090)
if (!Number.isInteger(port) || port < 1 || port > 65535) throw Error('Invalid API_PORT')
const origin = 'http://127.0.0.1:' + port
const path = '/api/feed?scene=latest&limit=10'
const request = route => fetch(origin + route, { signal: AbortSignal.timeout(4000), redirect: 'error' })
const round = value => Number(value.toFixed(2))

async function counters() {
  const response = await request('/metrics')
  if (!response.ok) throw Error('Cannot read /metrics')
  const result = { hit: 0, miss: 0, disabled: 0, latestOK: 0 }
  for (const line of (await response.text()).split('\n')) {
    const value = Number(line.split(' ')[1])
    const cache = line.match(/^pulsefeed_feed_cache_events_total\{result="(hit|miss|disabled)"\}/)
    if (cache) result[cache[1]] = value
    if (line.startsWith('pulsefeed_feed_requests_total{') && line.includes('scene="latest"') &&
        line.includes('result="ok"')) result.latestOK = value
  }
  return result
}

async function readPage() {
  const response = await request(path)
  if (response.status !== 200) throw Error('HTTP ' + response.status)
  const body = await response.json()
  if (body.code !== 0 || !Array.isArray(body.data?.items) || body.data.items.length !== 10 ||
    new Set(body.data.items.map(item => item.clip_id)).size !== 10 ||
    body.data.items.some(item => !item.clip_id)) throw Error('Expected 10 distinct clips')
}

async function run(concurrency, duration) {
  const before = await counters()
  const samples = []
  const errors = {}
  let failures = 0
  const start = performance.now()
  async function client() {
    while (performance.now() - start < duration && failures < 10) {
      const t = performance.now()
      try {
        await readPage()
        samples.push(performance.now() - t)
      } catch (error) {
        failures++
        errors[error.message] = (errors[error.message] || 0) + 1
      }
    }
  }
  await Promise.all(Array.from({ length: concurrency }, client))
  const elapsed = performance.now() - start
  const after = await counters()
  const delta = Object.fromEntries(Object.keys(after).map(k => [k, after[k] - before[k]]))
  samples.sort((a, b) => a - b)
  const percentile = p => samples.length ? round(samples[Math.ceil(samples.length * p) - 1]) : null
  return { concurrency, elapsedMs: round(elapsed), success: samples.length, failures, errors,
    qps: round(1000 * samples.length / elapsed), p50ms: percentile(.50), p95ms: percentile(.95),
    p99ms: percentile(.99), delta }
}

const report = {
  startedAt: new Date().toISOString(), origin, path, node: process.version,
  os: platform() + ' ' + release(), cpu: cpus()[0].model, threads: cpus().length,
  memoryGiB: round(totalmem() / 2 ** 30), warmupRequests: 30, durationMs: 10000, runs: [],
}
for (let i = 0; i < report.warmupRequests; i++) await readPage()
for (const clients of [1, 4, 12, 12, 4, 1]) {
  const row = await run(clients, report.durationMs)
  report.runs.push(row)
  console.error(JSON.stringify(row))
  if (row.failures >= 10) break
}
console.log(JSON.stringify(report, null, 2))
if (report.runs.some(row => row.failures)) process.exitCode = 1
