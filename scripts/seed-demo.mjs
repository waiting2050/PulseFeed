// Node 20+. Explicit local demo import, using the same HTTP endpoints as the Web app.
import { fileURLToPath } from 'node:url'
import { randomBytes } from 'node:crypto'
import { existsSync, readFileSync, writeFileSync } from 'node:fs'

const port = process.argv[2] ?? '8090'
if (!/^\d{1,5}$/.test(port) || Number(port) < 1 || Number(port) > 65535 || process.argv.length > 3) {
  throw new Error('Usage: node scripts/seed-demo.mjs [port]')
}
const base = 'http://127.0.0.1:' + Number(port)
const file = new URL('../.pulsefeed-demo-' + Number(port) + '.json', import.meta.url)
const clips = [
  ['dawn', '晨光穿过山谷', '清晨的第一束光'],
  ['moon', '月光下的星湖', '等一颗星落在水里'],
  ['dusk', '暮色与远山', '日落前的四秒钟'],
]
const assets = clips.map(([name]) => ['mp4','jpg'].map(ext =>
  readFileSync(new URL('./demo/' + name + '.' + ext, import.meta.url))))
const state = existsSync(file) ? JSON.parse(readFileSync(file)) : {
  id: randomBytes(5).toString('hex'),
  password: 'Pf9!' + randomBytes(10).toString('hex'),
  done: {},
}
function save() {
  writeFileSync(file, JSON.stringify(state, null, 2), { mode: 0o600 })
}

async function call(path, token, method = 'GET', body, key) {
  const form = body instanceof FormData
  const headers = {}
  if (token) headers.Authorization = 'Bearer ' + token
  if (key) headers['Idempotency-Key'] = 'demo-' + state.id + '-' + key
  if (body && !form) headers['Content-Type'] = 'application/json'
  const response = await fetch(base + path, {
    method, headers, redirect: 'error', signal: AbortSignal.timeout(20000),
    body: form ? body : JSON.stringify(body),
  })
  if (response.status === 204) return true
  const result = await response.json()
  if (!response.ok || result.code !== 0) throw new Error(path + ' ' + response.status + ' ' + result.message)
  return result.data
}

async function once(key, run) {
  if (!(key in state.done)) {
    state.done[key] = (await run()) ?? true
    save()
  }
  return state.done[key]
}
async function login(role, nickname) {
  const account = 'pf' + role + state.id
  const credentials = { account, password: state.password }
  await once(role, async () => {
    await call('/api/users', null, 'POST', { ...credentials, nickname }, role)
    return true
  })
  const { access_token: token } = await call('/api/sessions', null, 'POST', credentials)
  if (!token) throw new Error('Missing access token')
  const { user_id: id } = await call('/api/users/me', token)
  if (!id) throw new Error('Missing user ID')
  return { token, id, account }
}

async function upload(token, name, kind, bytes) {
  return once(name + kind, async () => {
    const video = kind === 'video'
    const data = new FormData()
    data.append('kind', kind)
    data.append('file', new Blob([bytes], { type: video ? 'video/mp4' : 'image/jpeg' }), name + (video ? '.mp4' : '.jpg'))
    const { url } = await call('/api/uploads', token, 'POST', data, name + kind)
    if (!url) throw new Error('Missing upload URL')
    return url
  })
}

async function main() {
  if ((await call('/health')).status !== 'ok') throw new Error('API not ready')
  if (state.complete) {
    const { id } = state
    console.log('此端口已导入。观众账号', 'pfr' + id, '作者账号', 'pfa' + id, 'pfb' + id)
    console.log('本地演示密码见', fileURLToPath(file), '中的 password 字段，请勿分享该文件。')
    return
  }
  save()
  const reader = await login('r', '沿岸旅人')
  const authors = [await login('a', '山谷放映室'), await login('b', '星夜观察员')]
  for (const author of authors) {
    const key = 'follow' + author.id
    await once(key, () => call('/api/users/me/following/' + author.id, reader.token, 'PUT', undefined, key))
  }
  for (const [i, [name, title, description]] of clips.entries()) {
    const { token } = authors[i % 2]
    const id = await once(name, async () => {
      const video_url = await upload(token, name, 'video', assets[i][0])
      const cover_url = await upload(token, name, 'cover', assets[i][1])
      const { clip_id } = await call('/api/clips', token, 'POST',
        { title, description, video_url, cover_url, duration_ms: 4000 }, name)
      if (!clip_id) throw new Error('Missing clip ID')
      return clip_id
    })
    const path = '/api/clips/' + id
    await once(name + 'like', () => call(path + '/like', reader.token, 'PUT', undefined, name + 'like'))
    if (i === 1) await once('comment', () => call(path + '/comments', reader.token, 'POST',
      { content: '水面上的星光真好看。' }, 'comment'))
    console.log(title, id)
  }
  state.complete = true
  save()
  console.log('观众账号', reader.account, '作者账号', ...authors.map(a => a.account))
  console.log('本地演示密码见', fileURLToPath(file), '中的 password 字段，请勿分享该文件。')
}
main().catch(error => { console.error(error.message); process.exitCode = 1 })
