// Only run inside the CI rehearsal against its newly seeded, disposable Compose project.
const { chromium } = require('playwright-core')
const assert = require('node:assert/strict')
const { readFileSync } = require('node:fs')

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
  // Fetch fresh server state, bypassing browser timeline restoration.
  const fresh = page.waitForResponse(r => r.url().includes('/api/feed?') && r.url().includes('scene=following'))
  await page.locator('.pf-feed-refresh').click()
  const { data } = await (await fresh).json()
  const savedClip = data.items.find(row => row.clip_id === done.moon)
  assert.equal(savedClip.saved, false)
  assert.equal(savedClip.save_count, 0)
  assert.equal(await save.getAttribute('aria-pressed'), 'false')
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
