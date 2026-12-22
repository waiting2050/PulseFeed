// Only run inside the CI rehearsal against its newly seeded, disposable Compose project.
const { chromium } = require('playwright-core')
const assert = require('node:assert/strict')
const { readFileSync } = require('node:fs')

async function checkDiscussion(page, clipId, width) {
  const rootText = '这段星空是在哪里拍的？' + width
  const replyText = '在湖边拍摄。' + width
  const sheet = page.locator('.pf-sheet')
  const root = sheet.locator('.pf-comment-scroll > ul > li').filter({ hasText: rootText })
  const reply = root.locator('.pf-comment-thread').getByText(replyText, { exact: true })
  async function send(content) {
    await sheet.locator('#pf-comment-input').fill(content)
    const pending = page.waitForResponse(r =>
      r.url().endsWith('/api/clips/' + clipId + '/comments') && r.request().method() === 'POST')
    await sheet.locator('.pf-comment-form button').click()
    const result = await pending
    assert.equal(result.status(), 201)
    const { data } = await result.json()
    assert.equal(data.content, content)
    return data
  }
  const created = await send(rootText)
  assert.ok(created.id)
  await root.getByRole('button', { name: '回复', exact: true }).click()
  const response = await send(replyText)
  assert.equal(response.root_comment_id, created.id)
  assert.equal(response.reply_to_comment_id, created.id)
  await reply.waitFor()
  // Reload to verify the stored relationship, independent of local additions.
  await page.reload()
  await root.getByRole('button', { name: '展开回复' }).click()
  await reply.waitFor()
  assert.equal(await root.count(), 1)
  assert.equal(await reply.count(), 1)
  await sheet.getByRole('button', { name: '关闭详情' }).click()
  console.log('PASS real comment, reply and reload at', width)
}

async function exercise(browser, width) {
  const { id, password, done } = JSON.parse(readFileSync('.pulsefeed-demo-8090.json', 'utf8'))
  const page = await browser.newPage({ viewport: { width, height: 844 }, hasTouch: width < 600 })
  page.setDefaultTimeout(12000)
  const failures = []
  page.on('pageerror', err => failures.push(err.message))
  await page.goto('http://127.0.0.1:8088/login')
  await page.locator('[autocomplete=username]').fill('pfr' + id)
  await page.locator('[autocomplete=current-password]').fill(password)
  await page.locator('.pf-login-submit').click()
  const cards = page.locator('.pf-card')
  await cards.nth(2).waitFor()
  assert.equal(await cards.count(), 3)
  await page.getByRole('tab', { name: '关注', exact: true }).click()
  await page.waitForURL('**/feed?scene=following')
  await cards.filter({ hasText: '月光下的星湖' }).waitFor()
  const first = cards.first()
  await first.locator('.pf-player-center').click()
  await page.waitForFunction(() => document.querySelector('.pf-card video')?.currentTime > 0)
  const clip = cards.filter({ hasText: '月光下的星湖' })
  const save = clip.locator('[data-kind=save]')
  const path = '/api/clips/' + done.moon + '/save'
  const response = method => page.waitForResponse(r => r.url().endsWith(path) && r.request().method() === method)
  assert.equal(await save.getAttribute('aria-pressed'), 'false')
  const put = response('PUT')
  const del = response('DELETE')
  await save.click()
  await save.click()
  for (const [pending, active] of [[put, true], [del, false]]) {
    const result = await pending
    assert.ok(result.ok(), 'save endpoint returned ' + result.status())
    const { data } = await result.json()
    assert.equal(data.active, active)
    assert.equal(data.save_count, Number(active))
  }
  // Replay the original request after cancellation. Its receipt is historical;
  // the authoritative state on the next read must still be unsaved.
  const original = (await put).request()
  assert.ok(original.headers()['idempotency-key'])
  const replay = await page.request.fetch(original)
  assert.equal(replay.status(), 200)
  assert.equal((await replay.json()).data.active, true)
  // Fetch fresh server state, bypassing browser timeline restoration.
  const fresh = page.waitForResponse(r => r.url().includes('/api/feed?') && r.url().includes('scene=following'))
  await page.locator('.pf-feed-refresh').click()
  const { data } = await (await fresh).json()
  const savedClip = data.items.find(row => row.clip_id === done.moon)
  assert.equal(savedClip.saved, false)
  assert.equal(savedClip.save_count, 0)
  assert.equal(await save.getAttribute('aria-pressed'), 'false')
  await clip.locator('.pf-card-title-btn').click()
  await checkDiscussion(page, done.moon, width)
  await page.getByRole('button', { name: '搜索作品', exact: true }).click()
  await page.fill('.pf-find input', '星湖')
  await page.click('.pf-find button')
  await page.locator('.pf-profile-clip').getByText('月光下的星湖').waitFor()
  const filtered = page.waitForResponse(r => r.url().includes('/users/me/collection?') && new URL(r.url()).searchParams.get('days') === '7')
  await page.getByRole('button', { name: '近 7 天' }).click()
  assert.equal((await filtered).status(), 200)
  await page.click('.pf-avatar-btn')
  for (const name of ['点赞', '收藏', '观看历史']) {
    const response = page.waitForResponse(r => r.url().includes('/users/me/collection?'))
    await page.locator('.pf-library').getByText(name, { exact: true }).click()
    const result = await response
    assert.equal(result.status(), 200)
    const { data } = await result.json()
    if (name === '收藏') assert.ok(!data.items.some(row => row.clip_id === done.moon))
    if (name === '观看历史') assert.ok(data.items.length > 0)
    if (name === '点赞') assert.ok(data.items.some(row => row.clip_id === done.moon && row.liked))
  }
  // Publish last, after both widths have verified the same three seeded clips.
  if (width === 390) {
    await page.goto('http://127.0.0.1:8088/publish')
    await page.locator('#pf-publish-file').setInputFiles('scripts/demo/dawn.mp4')
    await page.locator('#pf-publish-title-input').fill('移动端发布验收')
    const created = page.waitForResponse(r => r.url().endsWith('/api/clips') && r.request().method() === 'POST')
    await page.locator('.pf-form-actions button[type=submit]').click()
    const result = await created
    assert.ok(result.ok(), 'publish returned ' + result.status())
    const { data } = await result.json()
    assert.ok(data.clip_id)
    await page.getByText('作品发布成功').waitFor()
    await page.goto('http://127.0.0.1:8088/clip/' + data.clip_id)
    await page.locator('.pf-sheet').getByText('移动端发布验收', { exact: true }).first().waitFor()
    await page.waitForFunction(() => document.querySelector('.pf-sheet video')?.readyState >= 1)
    console.log('PASS real mobile upload, publish and deep link')
  }
  assert.deepEqual(failures, [])
  console.log('PASS real Web login, Latest, Following, playback, save/unsave and fresh read at', width)
  await page.close()
}

async function run() {
  if (process.env.GITHUB_ACTIONS !== 'true' || process.env.COMPOSE_PROJECT_NAME !== 'pulsefeed-rehearsal') {
    throw new Error('Requires an isolated CI rehearsal')
  }
  const browser = await chromium.launch({ channel: 'chrome' })
  try {
    for (const width of [1440, 390]) await exercise(browser, width)
  } finally {
    await browser.close()
  }
}

run().catch(error => { console.error(error); process.exitCode = 1 })
