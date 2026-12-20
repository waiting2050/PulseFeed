// Run from apps/web after npm run build, with playwright-core and Chrome available.
// The only media requests are for repository-owned demo clips. No account or API needed.
const { chromium } = require('playwright-core')
const assert = require('node:assert/strict')
const { mkdirSync } = require('node:fs')
const { resolve } = require('node:path')

const films = [
  ['moon', '月光下的星湖', '夜色漫过远山，月亮落进湖心。', '林舟'],
  ['dawn', '晨光穿过山谷', '太阳升起，云层逐渐散开。', '阿禾'],
  ['dusk', '暮色与远山', '日落以前，追着光走。', '小满'],
]
const items = films.map(([key, title, description, nickname], i) => ({
  clip_id: 31 - i, title, description, creator_id: 10 + i,
  creator: { user_id: 10 + i, nickname },
  cover_url: '/demo/' + key + '.jpg', video_url: '/demo/' + key + '.mp4',
  published_at: new Date(Date.now() - (16 + 44 * i) * 60000).toISOString(),
  like_count: 27 + i, save_count: 8 + i, play_count: 501 + i, comment_count: 0,
}))

async function check(browser, width) {
  const page = await browser.newPage({ viewport: { width, height: width > 900 ? 900 : 844 }, hasTouch: width < 600, locale: 'zh-CN' })
  page.setDefaultTimeout(6500)
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  await page.addInitScript(() => localStorage.setItem('pulsefeed.token', 'test.eyJzdWIiOiI5MDAifQ.test'))
  await page.route('**/demo/*', route => {
    const name = new URL(route.request().url()).pathname.split('/').pop()
    assert.match(name, /^(dawn|moon|dusk)\.(mp4|jpg)$/)
    return route.fulfill({ path: resolve('../../scripts/demo', name) })
  })
  const writes = []
  await page.route('**/api/**', async route => {
    const path = new URL(route.request().url()).pathname
    let data = { items: [] }
    if (path.endsWith('/users/me')) data = { user_id: 900, nickname: '小林' }
    if (path.endsWith('/unread')) data = { unread: 3 }
    if (path.endsWith('/feed')) data = { items, has_more: false }
    if (/\/(like|save)$/.test(path)) {
      const kind = path.split('/').pop()
      const active = route.request().method() === 'PUT'
      writes.push([kind, active])
      if (active) await new Promise(resolve => setTimeout(resolve, 400))
      data = { active, [kind + '_count']: (kind === 'like' ? 27 : 8) + Number(active) }
    }
    await route.fulfill({ json: { code: 0, data } })
  })
  await page.goto('http://127.0.0.1:15173/feed')
  const lead = page.locator('[data-spotlight]').first()
  await lead.waitFor()
  await page.waitForFunction(() => [...document.querySelectorAll('.pf-card img')].every(i => i.complete && i.naturalWidth))
  await page.evaluate(() => document.fonts.ready)
  assert.equal(await page.locator('.pf-card').count(), items.length)
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth), width)
  const play = lead.locator('.pf-player-center')
  await play.click({ trial: true })
  const like = lead.locator('[data-kind=like]')
  await like.click({ trial: true })
  await page.mouse.move(0, 0)
  await page.waitForTimeout(250) // Let hover overlays fade before taking the preview.
  const shot = await page.screenshot({ path: 'previews/feed-' + width + '.jpg', type: 'jpeg', quality: 89 })
  if (process.argv.includes('--print-preview') && [1440, 390].includes(width)) {
    // Only the built-in public fixture is rendered here.
    for (const part of shot.toString('base64').match(/.{1,4096}/g)) console.log('Preview-' + width + ' ' + part)
  }
  const layout = page.getByRole('button', { name: '首条大图' })
  await layout.click()
  await lead.waitFor({ state: 'hidden' })
  await page.reload()
  await page.waitForSelector('.pf-card')
  assert.equal(await layout.getAttribute('aria-pressed'), 'false')
  await layout.click()
  await like.click()
  const settled = page.waitForResponse(r => r.url().endsWith('/like') && r.request().method() === 'DELETE')
  await like.click()
  await settled
  await page.waitForFunction(() => sessionStorage.getItem('pulsefeed.feed.v2.900.latest') !== null)
  assert.equal(await like.getAttribute('aria-pressed'), 'false')
  assert.deepEqual(writes, [['like', true], ['like', false]])
  await play.click()
  await page.waitForFunction(() => document.querySelector('.pf-card video').currentTime > 0)
  await page.locator('.pf-card-title-btn').first().click()
  await page.locator('.pf-sheet video').waitFor()
  await page.getByRole('button', { name: '下一条', exact: true }).first().click()
  await page.waitForURL('**/clip/30?**')
  await page.keyboard.press('Escape')
  await page.locator('.pf-sheet').waitFor({ state: 'hidden' })
  assert.deepEqual(errors, [])
  await page.close()
  console.log('PASS discovery, layout persistence, like, play, next and close at', width)
}

async function run() {
  mkdirSync('previews', { recursive: true })
  const { preview } = await import('vite')
  const server = await preview({ preview: { host: '127.0.0.1', port: 15173, strictPort: true } })
  let browser
  try {
    browser = await chromium.launch({ channel: 'chrome' })
    for (const width of [1440, 390, 320, 768]) await check(browser, width)
    const cover = await browser.newPage({ viewport: { width: 1680, height: 658 } })
    await cover.goto(require('node:url').pathToFileURL(resolve('e2e/cover.html')).href)
    assert.ok(await cover.evaluate(() => [...document.images].every(i => i.naturalWidth)))
    const banner = await cover.screenshot({ path: 'previews/cover.jpg', type: 'jpeg', quality: 93 })
    if (process.argv.includes('--print-preview')) {
      for (const part of banner.toString('base64').match(/.{1,4096}/g)) console.log('Preview-1680 ' + part)
    }
  } finally {
    await browser?.close()
    server.httpServer.close()
  }
}
run().catch(error => { console.error(error); process.exitCode = 1 })
