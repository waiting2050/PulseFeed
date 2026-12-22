// Run after npm run build in apps/web. No production API or external media.
const { chromium } = require('playwright-core')
const assert = require('node:assert/strict')
const { resolve } = require('node:path')

const clips = ['moon', 'dawn', 'dusk'].map((name, index) => ({
  clip_id: index + 1, creator_id: 20, title: name,
  cover_url: '/demo/' + name + '.jpg', video_url: '/demo/' + name + '.mp4',
}))

async function sample(browser, saveData, effectiveType) {
  const page = await browser.newPage({ viewport: { width: 390, height: 844 }, hasTouch: true })
  try {
    page.setDefaultTimeout(6000)
    await page.addInitScript(connection => {
      Object.defineProperty(navigator, 'connection', { value: connection })
      localStorage.setItem('pulsefeed.token', 'test.eyJzdWIiOiI5MDAifQ.test')
      new PerformanceObserver(list => {
        window.lcp = list.getEntries().at(-1).startTime
      }).observe({ type: 'largest-contentful-paint', buffered: true })
    }, { saveData, effectiveType })
    let videos = 0
    let preloads = 0
    await page.route('**/demo/*', route => {
      const name = new URL(route.request().url()).pathname.split('/').pop()
      assert.match(name, /^(moon|dawn|dusk)\.(mp4|jpg)$/)
      if (name.endsWith('.mp4')) videos++
      return route.fulfill({ path: resolve('../../scripts/demo', name) })
    })
    await page.route('**/api/**', route => {
      const path = new URL(route.request().url()).pathname
      if (path.endsWith('/preload-clips')) preloads++
      const data = path.endsWith('/feed') ? { items: clips } : { items: [] }
      return route.fulfill({ json: { code: 0, data } })
    })
    await page.goto('http://127.0.0.1:15174/feed')
    await page.locator('.pf-card video').first().waitFor()
    await page.waitForFunction(() => window.lcp > 0 && document.querySelector('.pf-cover img')?.naturalWidth)
    await page.waitForTimeout(800)
    const before = { videos, preloads }
    await page.evaluate(() => {
      const video = document.querySelector('.pf-card video')
      const button = document.querySelector('.pf-card .pf-player-center')
      button.addEventListener('click', () => {
        const start = performance.now()
        video.requestVideoFrameCallback(() => { window.firstFrame = performance.now() - start })
      }, { once: true })
    })
    await page.locator('.pf-card .pf-player-center').first().click()
    await page.waitForFunction(() => window.firstFrame > 0)
    return { ...before, ...await page.evaluate(() => ({ lcp: window.lcp, frame: Math.round(window.firstFrame) })) }
  } finally {
    await page.close()
  }
}

async function run() {
  const { preview } = await import('vite')
  const server = await preview({ preview: { host: '127.0.0.1', port: 15174, strictPort: true } })
  let browser
  try {
    browser = await chromium.launch({ channel: 'chrome' })
    for (const [saveData, type] of [[false, '4g'], [true, '4g'], [false, '2g']]) {
      const rows = []
      for (let i = 0; i < 3; i++) rows.push(await sample(browser, saveData, type))
      console.log({ saveData, type, rows })
      for (const row of rows) {
        if (saveData || type === '2g') {
          assert.equal(row.preloads, 0)
          assert.equal(row.videos, 0)
        } else {
          assert.ok(row.videos > 0)
          assert.equal(row.preloads, 1)
        }
      }
    }
  } finally {
    await browser?.close()
    server.httpServer.close()
  }
}
run().catch(error => { console.error(error); process.exitCode = 1 })
