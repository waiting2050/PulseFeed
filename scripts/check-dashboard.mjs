// Node 20+. Read-only local smoke test. Expand the Grafana range before sending PromQL.
import { readFileSync } from 'node:fs'

const port = process.argv[2] ?? '19090'
if (!/^\d{1,5}$/.test(port) || +port < 1 || +port > 65535) throw Error('Invalid Prometheus port')
const file = new URL('../apps/monitoring/grafana/dashboards/pulsefeed-overview.json', import.meta.url)
const { panels } = JSON.parse(readFileSync(file, 'utf8'))
const now = Math.floor(Date.now() / 1000)
let checks = 0
for (const panel of panels) {
  for (const target of panel.targets) {
    const query = target.expr.replaceAll('$__range', '1h')
    const url = new URL('http://127.0.0.1:' + port + '/api/v1/query')
    url.searchParams.set('query', query)
    url.searchParams.set('time', String(now))
    const response = await fetch(url, { redirect: 'error', signal: AbortSignal.timeout(5000) })
    const result = await response.json()
    const label = panel.id + target.refId + ' ' + panel.title
    if (!response.ok || result.status !== 'success') throw Error(label + ' ' + result.error)
    const samples = result.data.result.map(row => Number(row.value[1])).filter(Number.isFinite)
    console.log(label, samples.length ? samples.length + ' finite series' : 'no samples')
    checks++
  }
}
if (!checks) throw Error('No dashboard targets')
console.log(checks + ' queries accepted')
