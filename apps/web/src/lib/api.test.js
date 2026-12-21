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

test('multipart init and complete bind the same full-file digest', async t => {
  const { api } = await import('./api.js?multipart')
  const { createHash } = await import('node:crypto')
  const bytes = new Uint8Array(16 * 1024 * 1024 + 1)
  bytes[bytes.length - 1] = 42
  const file = new File([bytes], 'clip.mp4')
  const digest = createHash('sha256').update(bytes).digest('hex')
  const calls = []
  t.mock.method(globalThis, 'fetch', async (path, opts) => {
    calls.push(JSON.parse(opts.body).sha256)
    const data = path.endsWith('complete') ? { url: '/uploads/clip.mp4' } :
      { status: 'pending', upload_id: 'one', uploaded_parts: [1, 2, 3],
        chunk_size: 8 * 1024 * 1024, total_parts: 3 }
    return Response.json({ code: 0, data })
  })
  assert.equal((await api.uploadVideo(file)).url, '/uploads/clip.mp4')
  assert.deepEqual(calls, [digest, digest])
})
