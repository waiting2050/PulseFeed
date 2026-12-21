// Run the bounded localhost benchmark in one-minute windows and emit JSON Lines.
import { execFile } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import { promisify } from 'node:util'

const [web, api, minutes = '60'] = process.argv.slice(2)
const valid = (value, max) => /^\d+$/.test(value) && +value >= 1 && +value <= max
if (process.argv.length > 5 || !valid(web, 65535) || !valid(api, 65535) || !valid(minutes, 120)) {
  console.error('Usage: node scripts/soak-feed.mjs WEB_PORT API_PORT [minutes=60]')
  process.exit(2)
}

const run = promisify(execFile)
const benchmark = fileURLToPath(new URL('./bench-feed.mjs', import.meta.url))
async function snapshot() {
  const response = await fetch('http://127.0.0.1:' + api + '/metrics', {
    redirect: 'error', signal: AbortSignal.timeout(5000),
  })
  if (!response.ok) throw new Error('Metrics HTTP ' + response.status)
  const body = await response.text()
  const labels = ['pulsefeed_started_timestamp_seconds', 'process_resident_memory_bytes',
    'process_cpu_seconds_total', 'process_open_fds', 'go_goroutines', 'go_memstats_heap_alloc_bytes',
    'go_sql_open_connections', 'go_sql_wait_count_total']
  return Object.fromEntries(labels.map(key => {
    const sample = body.match(new RegExp('^' + key + '(?:[{][^}]*[}])? +(\\S+)$', 'm'))
    const value = Number(sample?.[1])
    if (!Number.isFinite(value)) throw new Error('Missing metric ' + key)
    return [key, value]
  }))
}

const baseline = await snapshot()
let previous = baseline
console.log(JSON.stringify({ minute: 0, metrics: baseline }))
for (let minute = 1; minute <= +minutes; minute++) {
  const args = [benchmark, '--port=' + web, '--stages=60:60']
  const result = await run(process.execPath, args, { timeout: 90000 }).catch(error => {
    if (error.code !== 1 || !error.stdout) throw error
    return error
  })
  const [sample] = JSON.parse(result.stdout).runs
  const metrics = await snapshot()
  console.log(JSON.stringify({ minute, ...sample, metrics }))
  // The OS boot-time estimate can drift in a VM. Use the application's fixed timestamp.
  if (sample.failed || sample.stoppedEarly ||
      metrics.pulsefeed_started_timestamp_seconds !== baseline.pulsefeed_started_timestamp_seconds ||
      metrics.process_cpu_seconds_total < previous.process_cpu_seconds_total) {
    process.exitCode = 1
    break
  }
  previous = metrics
  if (sample.skipped) process.exitCode = 1
}
