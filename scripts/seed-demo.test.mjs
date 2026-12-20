import assert from 'node:assert/strict'
import { test } from 'node:test'
import { mkdtemp, mkdir, copyFile, readFile, writeFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { execFile } from 'node:child_process'
import { promisify } from 'node:util'
import { createServer } from 'node:http'

test('demo check is read-only and catches replaced clips or missing uploads', async t => {
  const dir = await mkdtemp(join(tmpdir(), 'pf-demo-'))
  t.after(() => rm(dir, { recursive: true, force: true }))
  await mkdir(join(dir, 'scripts'))
  const script = join(dir, 'scripts', 'seed-demo.mjs')
  await copyFile(new URL('./seed-demo.mjs', import.meta.url), script)
  const titles = ['晨光穿过山谷', '月光下的星湖', '暮色与远山']
  const calls = []
  let fault = ''
  const server = createServer((req, res) => {
    calls.push(req.method)
    if (req.url.startsWith('/uploads/')) {
      res.writeHead(fault === 'missing' ? 404 : 206, {
        'content-type': req.url.endsWith('video') ? 'video/mp4' : 'image/jpeg',
      })
      return res.end('x')
    }
    const id = Number(req.url.split('/').at(-1))
    const data = req.url === '/health' ? { status: 'ok' } : {
      clip_id: id, title: fault === 'stale' ? 'other' : titles[id - 1],
      video_url: '/uploads/' + id + 'video', cover_url: '/uploads/' + id + 'cover',
    }
    res.end(JSON.stringify({ code: 0, data }))
  })
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  t.after(() => server.close())
  const port = String(server.address().port)
  const run = () => promisify(execFile)(process.execPath, [script, port, '--check'])
  await assert.rejects(run, /没有完整的导入记录/)
  const done = {}
  for (const [i, name] of ['dawn', 'moon', 'dusk'].entries()) {
    done[name] = i + 1
    for (const kind of ['video', 'cover']) done[name + kind] = '/uploads/' + (i + 1) + kind
  }
  const receipt = join(dir, '.pulsefeed-demo-' + port + '.json')
  const original = JSON.stringify({ complete: true, done })
  await writeFile(receipt, original)
  assert.match((await run()).stdout, /暮色与远山/)
  fault = 'stale'
  await assert.rejects(run, /不符/)
  fault = 'missing'
  await assert.rejects(run, /HTTP 404/)
  assert.equal(await readFile(receipt, 'utf8'), original)
  assert.ok(calls.every(method => method === 'GET'))
})
