import test from 'node:test'
import assert from 'node:assert/strict'

for (const fail of [false,true]) {
  test('request arriving during replay settles on ' + (fail ? 'auth failure' : 'success'), async t => {
    const win = globalThis.window
    delete globalThis.window
    t.after(() => { if (win) globalThis.window = win })
    const store = new Map([['pulsefeed.token','old'], ['pulsefeed.refresh','refresh']])
    const old = Object.getOwnPropertyDescriptor(globalThis, "localStorage")
    Object.defineProperty(globalThis,"localStorage",{configurable:true,value:{getItem:k=>store.get(k),setItem:(k,v)=>store.set(k,v),removeItem:k=>store.delete(k)}})
    t.after(()=>{ if (old) Object.defineProperty(globalThis,"localStorage",old); else delete globalThis.localStorage })
    const {api,hydrateToken} = await import('./api.js?test='+fail)
    hydrateToken()
    let late
    const calls = []
    const expired = () => Response.json({code:40102},{status:401})
    t.mock.method(globalThis,'fetch',async path=>{
      calls.push(path)
      if (calls.length === 1) return expired()
      if (path.endsWith('/sessions/refresh')) return Response.json({code:0,data:{access_token:'new'}})
      if (calls.length === 3) {
        late = api.getUser(123)
        late.catch(()=>{})
        if (fail) return expired()
      }
      return Response.json({code:0,data:'ok'})
    })
    const first = api.me()
    if (fail) {
      await assert.rejects(first,{code:40102})
      await assert.rejects(late,{code:40102})
    } else {
      assert.equal(await first,'ok')
      assert.equal(await late,'ok')
    }
    assert.equal(calls.length,fail ? 3 : 4)
  })
}

for (const scenario of ['logout', 'replacement', 'late rejection']) {
  test('in-flight refresh cannot overwrite a newer session: ' + scenario, async t => {
    const old = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')
    const win = globalThis.window
    delete globalThis.window
    const store = new Map([['pulsefeed.token', 'old'], ['pulsefeed.refresh', 'old-refresh']])
    Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
      getItem: key => store.get(key),
      setItem: (key, value) => store.set(key, value),
      removeItem: key => store.delete(key),
    } })
    t.after(() => {
      if (old) Object.defineProperty(globalThis, 'localStorage', old)
      else delete globalThis.localStorage
      if (win) globalThis.window = win
    })
    const client = await import('./api.js?scenario=' + encodeURIComponent(scenario))
    client.hydrateToken()
    let release, entered
    const started = new Promise(resolve => { entered = resolve })
    const delayed = new Promise(resolve => { release = resolve })
    let calls = 0
    t.mock.method(globalThis, 'fetch', async path => {
      if (path.endsWith('/sessions/refresh')) {
        entered()
        return delayed
      }
      if (path.endsWith('/sessions')) {
        return Response.json({ code: 0, data: { access_token: 'second', refresh_token: 'second-refresh' } })
      }
      calls++
      return calls === 1
        ? Response.json({ code: 40102 }, { status: 401 })
        : Response.json({ code: 0, data: 'unexpected replay' })
    })
    const original = client.api.me()
    original.catch(() => {})
    await started
    const upload = client.api.uploadFile(new Blob(['demo']), 'cover')
    upload.catch(() => {})
    if (scenario === 'logout') client.clearSession()
    else await client.api.login({ account: 'other', password: 'test' })
    release(scenario === 'late rejection'
      ? Response.json({ code: 40103 }, { status: 401 })
      : Response.json({ code: 0, data: { access_token: 'stale', refresh_token: 'stale-refresh' } }))
    await new Promise(resolve => setImmediate(resolve))
    assert.equal(client.getToken(), scenario === 'logout' ? '' : 'second')
    assert.equal(client.getRefreshToken(), scenario === 'logout' ? '' : 'second-refresh')
    assert.equal(calls, 1)
    await assert.rejects(original)
    await assert.rejects(upload, { code: 40103 })
  })
}

test('resume only the same bytes for the same owner, including after returning to the original account', async t => {
  const records = new Map()
  let owner = 17
  const storage = {
    getItem: key => records.get(key),
    setItem: (key, value) => records.set(key, value),
    removeItem: key => records.delete(key),
  }
  const local = {
    getItem: key => key === 'pulsefeed.token' ? 't.' + btoa(JSON.stringify({ sub: String(owner) })) + '.t' : null,
    removeItem() {},
  }
  for (const [name, value] of Object.entries({ localStorage: local, sessionStorage: storage })) {
    const old = Object.getOwnPropertyDescriptor(globalThis, name)
    Object.defineProperty(globalThis, name, { configurable: true, value })
    t.after(() => {
      if (old) Object.defineProperty(globalThis, name, old)
      else delete globalThis[name]
    })
  }
  const { api, hydrateToken, clearSession } = await import('./api.js?upload-resume')
  const size = 16 * 1024 * 1024 + 1
  const file = last => new File([new Uint8Array(size - 1), last], 'same.mp4', { lastModified: 7 })
  const calls = []
  let issued = 0
  t.mock.method(globalThis, 'fetch', async (path, options) => {
    calls.push([owner, options.method, path])
    if (path.endsWith('/multipart')) {
      const data = { status: 'pending', upload_id: 'id' + ++issued, total_parts: 1, chunk_size: size }
      return Response.json({ code: 0, data })
    }
    if (path.includes('/parts/')) return Response.json({ code: 422, message: 'interrupted' }, { status: 422 })
    return Response.json({ code: 0, data: { status: 'completed', url: '/done.mp4' } })
  })
  for (const [user, last] of [[17, 'a'], [23, 'a'], [17, 'b']]) {
    owner = user
    hydrateToken()
    await assert.rejects(api.uploadVideo(file(last)), /interrupted/)
    clearSession()
  }
  assert.equal(issued, 3)
  assert.equal(calls.filter(([, method]) => method === 'GET').length, 0)
  hydrateToken()
  assert.equal((await api.uploadVideo(file('a'))).url, '/done.mp4')
  assert.equal(calls.at(-1)[2], '/api/uploads/multipart/id1')
  const count = calls.length
  const controller = new AbortController()
  controller.abort()
  await assert.rejects(api.uploadVideo(file('a'), { signal: controller.signal }), /取消/)
  assert.equal(calls.length, count)
})
